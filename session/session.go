package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

var (
	ErrNotConnected   = errors.New("session: the printer is not connected")
	ErrDisconnected   = errors.New("session: the connection closed before the printer answered")
	ErrTooManyPending = errors.New("session: too many requests are waiting for the printer")
)

const heartbeat = "ping"

type Config struct {
	// URL is the printer's websocket, such as ws://192.0.2.10:3030/websocket.
	URL string
	// MainboardID names the printer in every request. When empty, Discover
	// finds it before each connection.
	MainboardID string
	Discover    func(ctx context.Context) (string, error)
	// OnMessage gets every message the printer sends, in order, with the
	// time it arrived. OnDisconnect is told when the connection ends. Both
	// run on the session's reading goroutine and must not block.
	OnMessage    func(at time.Time, message sdcp.Message)
	OnDisconnect func(at time.Time)

	Limits         Limits
	Now            func() time.Time
	NewID          func() string
	Logger         *slog.Logger
	TracerProvider trace.TracerProvider
	MeterProvider  metric.MeterProvider
}

type Session struct {
	config      Config
	instruments instruments

	writing sync.Mutex

	mutex       sync.Mutex
	connection  *websocket.Conn
	mainboardID string
	pending     map[string]chan sdcp.Response
}

func New(config Config) (*Session, error) {
	if config.URL == "" {
		return nil, errors.New("session: no websocket URL")
	}
	if config.Limits == (Limits{}) {
		config.Limits = DefaultLimits
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.NewID == nil {
		config.NewID = randomID
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	if config.OnMessage == nil {
		config.OnMessage = func(time.Time, sdcp.Message) {}
	}
	if config.OnDisconnect == nil {
		config.OnDisconnect = func(time.Time) {}
	}
	instruments, err := newInstruments(config.TracerProvider, config.MeterProvider)
	if err != nil {
		return nil, err
	}
	return &Session{config: config, instruments: instruments, pending: map[string]chan sdcp.Response{}}, nil
}

// Run keeps the connection up until the context ends.
func (session *Session) Run(ctx context.Context) {
	var delay time.Duration
	for ctx.Err() == nil {
		wasConnected, err := session.serve(ctx)
		if ctx.Err() != nil {
			return
		}
		if wasConnected {
			delay = 0
		}
		delay = nextReconnectDelay(session.config.Limits, delay)
		session.config.Logger.WarnContext(ctx, "the printer connection ended",
			"error", err, "retry_in_seconds", delay.Seconds())
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (session *Session) Connected() bool {
	session.mutex.Lock()
	defer session.mutex.Unlock()
	return session.connection != nil
}

// Request sends one command and waits for the printer's reply to it. A reply
// that refuses the command is a Response, not an error: the caller reads its
// Acknowledgement.
func (session *Session) Request(ctx context.Context, command sdcp.Command, parameters any) (sdcp.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, session.config.Limits.RequestTimeout)
	defer cancel()
	ctx, span := session.instruments.tracer.Start(ctx, "sdcp "+command.Name(),
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("sdcp.command", command.Name()), attribute.Int("sdcp.command.code", int(command))))
	started := session.config.Now()
	finish := func(outcome string, err error) {
		session.instruments.recordRequest(ctx, span, command, outcome, session.config.Now().Sub(started), err)
	}

	requestID := session.config.NewID()
	reply, err := session.send(command, parameters, requestID)
	if err != nil {
		finish(outcomeNotSent, err)
		return sdcp.Response{}, err
	}
	select {
	case response, open := <-reply:
		if !open {
			finish(outcomeDisconnected, ErrDisconnected)
			return sdcp.Response{}, ErrDisconnected
		}
		span.SetAttributes(attribute.Int("sdcp.acknowledgement", int(response.Acknowledgement)))
		if response.Acknowledgement != sdcp.Accepted {
			finish(outcomeRefused, nil)
		} else {
			finish(outcomeAccepted, nil)
		}
		return response, nil
	case <-ctx.Done():
		session.forget(requestID)
		err := fmt.Errorf("session: no reply to %s: %w", command.Name(), ctx.Err())
		finish(outcomeTimedOut, err)
		return sdcp.Response{}, err
	}
}

func (session *Session) send(command sdcp.Command, parameters any, requestID string) (chan sdcp.Response, error) {
	session.mutex.Lock()
	connection, mainboardID := session.connection, session.mainboardID
	if connection == nil {
		session.mutex.Unlock()
		return nil, ErrNotConnected
	}
	if len(session.pending) >= session.config.Limits.PendingMaximum {
		session.mutex.Unlock()
		return nil, ErrTooManyPending
	}
	reply := make(chan sdcp.Response, 1)
	session.pending[requestID] = reply
	session.mutex.Unlock()

	frame, err := sdcp.Request{
		Command: command, Parameters: parameters, MessageID: session.config.NewID(),
		RequestID: requestID, MainboardID: mainboardID, SentAt: session.config.Now(),
	}.Encode()
	if err == nil {
		err = session.write(connection, frame)
	}
	if err != nil {
		session.forget(requestID)
		return nil, err
	}
	return reply, nil
}

func (session *Session) write(connection *websocket.Conn, frame []byte) error {
	session.writing.Lock()
	defer session.writing.Unlock()
	if err := connection.SetWriteDeadline(time.Now().Add(session.config.Limits.RequestTimeout)); err != nil {
		return err
	}
	return connection.WriteMessage(websocket.TextMessage, frame)
}

func (session *Session) forget(requestID string) {
	session.mutex.Lock()
	delete(session.pending, requestID)
	session.mutex.Unlock()
}

// serve is one connection, from dialing to its end.
func (session *Session) serve(ctx context.Context) (wasConnected bool, err error) {
	connection, mainboardID, err := session.dial(ctx)
	if err != nil {
		session.instruments.connections.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", "failed")))
		return false, err
	}
	session.instruments.connections.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", "opened")))
	session.instruments.connected.Add(ctx, 1)
	session.mutex.Lock()
	session.connection, session.mainboardID = connection, mainboardID
	session.mutex.Unlock()
	session.config.Logger.InfoContext(ctx, "connected to the printer", "mainboard_id", mainboardID)

	connectionContext, cancel := context.WithCancel(ctx)
	var helpers sync.WaitGroup
	helpers.Go(func() { <-connectionContext.Done(); _ = connection.Close() })
	helpers.Go(func() { session.keepAlive(connectionContext, connection) })
	helpers.Go(func() { session.refresh(connectionContext) })

	err = session.read(ctx, connection)

	cancel()
	session.mutex.Lock()
	session.connection = nil
	abandoned := session.pending
	session.pending = map[string]chan sdcp.Response{}
	session.mutex.Unlock()
	for _, reply := range abandoned {
		close(reply)
	}
	helpers.Wait()
	session.instruments.connected.Add(ctx, -1)
	session.config.OnDisconnect(session.config.Now())
	return true, err
}

func (session *Session) dial(ctx context.Context) (*websocket.Conn, string, error) {
	ctx, cancel := context.WithTimeout(ctx, session.config.Limits.DialTimeout)
	defer cancel()
	mainboardID := session.config.MainboardID
	if mainboardID == "" {
		if session.config.Discover == nil {
			return nil, "", errors.New("session: no mainboard identity and no way to discover it")
		}
		var err error
		if mainboardID, err = session.config.Discover(ctx); err != nil {
			return nil, "", fmt.Errorf("session: discovery: %w", err)
		}
	}
	dialer := websocket.Dialer{HandshakeTimeout: session.config.Limits.DialTimeout}
	connection, _, err := dialer.DialContext(ctx, session.config.URL, nil)
	if err != nil {
		return nil, "", err
	}
	connection.SetReadLimit(session.config.Limits.MessageMaximumBytes)
	return connection, mainboardID, nil
}

func (session *Session) read(ctx context.Context, connection *websocket.Conn) error {
	for {
		if err := connection.SetReadDeadline(time.Now().Add(session.config.Limits.SilenceMaximum)); err != nil {
			return err
		}
		kind, frame, err := connection.ReadMessage()
		if err != nil {
			return err
		}
		if kind != websocket.TextMessage || string(frame) == "pong" {
			continue
		}
		at := session.config.Now()
		message, err := sdcp.Decode(frame)
		session.instruments.messages.Add(ctx, 1, metric.WithAttributes(attribute.String("kind", messageKind(message))))
		if err != nil {
			session.config.Logger.WarnContext(ctx, "a message from the printer did not decode", "error", err, "bytes", len(frame))
			continue
		}
		if response, isResponse := message.(sdcp.Response); isResponse {
			session.deliver(response)
		}
		session.config.OnMessage(at, message)
	}
}

func (session *Session) deliver(response sdcp.Response) {
	session.mutex.Lock()
	reply, waiting := session.pending[response.RequestID]
	delete(session.pending, response.RequestID)
	session.mutex.Unlock()
	if waiting {
		reply <- response
	}
}

func (session *Session) keepAlive(ctx context.Context, connection *websocket.Conn) {
	ticker := time.NewTicker(session.config.Limits.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := session.write(connection, []byte(heartbeat)); err != nil {
				return
			}
		}
	}
}

// refresh asks for the status and the attributes once the connection is up,
// so the handler has both without waiting for the printer to push them.
func (session *Session) refresh(ctx context.Context) {
	for _, command := range []sdcp.Command{sdcp.CommandStatus, sdcp.CommandAttributes} {
		if _, err := session.Request(ctx, command, nil); err != nil && ctx.Err() == nil {
			session.config.Logger.WarnContext(ctx, "the first read after connecting failed", "command", command.Name(), "error", err)
		}
	}
}

func randomID() string {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		panic("session: the system has no randomness: " + err.Error())
	}
	return hex.EncodeToString(value)
}

// Discover asks the printer at the address for its mainboard identity over
// UDP, as the protocol's discovery does.
func Discover(ctx context.Context, address string) (sdcp.Discovery, error) {
	connection, err := (&net.Dialer{}).DialContext(ctx, "udp", net.JoinHostPort(address, strconv.Itoa(sdcp.DiscoveryPort)))
	if err != nil {
		return sdcp.Discovery{}, err
	}
	defer connection.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err := connection.SetDeadline(deadline); err != nil {
			return sdcp.Discovery{}, err
		}
	}
	if _, err := connection.Write([]byte(sdcp.DiscoveryProbe)); err != nil {
		return sdcp.Discovery{}, err
	}
	datagram := make([]byte, 2048)
	count, err := connection.Read(datagram)
	if err != nil {
		return sdcp.Discovery{}, err
	}
	return sdcp.DecodeDiscovery(datagram[:count])
}
