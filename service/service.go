// Package service is the printer as carbonctl's clients see it: the current
// state, the stored events, and commands. It joins the session (the socket),
// the printer package (the rules) and the store (the record), and holds no
// rule of its own.
package service

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

// Requester is the part of the session the service sends commands through.
type Requester interface {
	Request(ctx context.Context, command sdcp.Command, parameters any) (sdcp.Response, error)
}

type Config struct {
	Store         store.Store
	Requester     Requester
	Now           func() time.Time
	Logger        *slog.Logger
	MeterProvider metric.MeterProvider
	// StartConfirmationTimeout is printer.StartConfirmationTimeout unless a
	// test sets a shorter one.
	StartConfirmationTimeout time.Duration
	// StartResendDelay is printer.StartResendDelay unless a test says otherwise.
	StartResendDelay time.Duration
	// HomePath keeps a running Home and its held request across restarts of
	// carbonctl; empty keeps them in memory.
	HomePath string
	// HomePollInterval is how often a request waiting for a Home looks again.
	HomePollInterval time.Duration
}

type Service struct {
	// interrupts counts pauses and stops sent: none is followed by a resent start.
	interrupts  atomic.Int64
	config      Config
	instruments instruments

	mutex       sync.Mutex
	state       printer.State
	attributes  sdcp.Attributes
	subscribers map[chan Update]struct{}

	homing       homing
	offlineSince time.Time
	// startedAt is when the last start was accepted; stopPending says a stop
	// was accepted since, while preparing.
	startedAt   time.Time
	stopPending bool
	// advancing holds one Home step or release at a time; starting one start.
	advancing sync.Mutex
	starting  sync.Mutex
	waiting   int
	restarts  int
}

// Update is what a subscriber gets after each status the printer sends: the
// state it led to and the records it added to the store.
type Update struct {
	State   printer.State
	Records []store.Record
}

const (
	// SubscriberBufferUpdates is how far a subscriber may fall behind before
	// it is dropped. A dropped subscriber's channel is closed; it subscribes
	// again and reads what it missed from the store.
	SubscriberBufferUpdates = 64
	// StatusRefreshInterval is how old the status may get before KeepFresh
	// asks the printer for it. It is under printer.StatusMaximumAge, so a
	// guarded command is not refused for a stale status on an idle printer.
	StatusRefreshInterval = 4 * time.Second
)

// New restores the last job from the store, so a restart in the middle of a
// print carries on with it.
func New(ctx context.Context, config Config) (*Service, error) {
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	if config.StartConfirmationTimeout == 0 {
		config.StartConfirmationTimeout = printer.StartConfirmationTimeout
	}
	if config.StartResendDelay == 0 {
		config.StartResendDelay = printer.StartResendDelay
	}
	if config.HomePollInterval == 0 {
		config.HomePollInterval = 500 * time.Millisecond
	}
	records, err := config.Store.Records(ctx, store.Query{Newest: true})
	if err != nil {
		return nil, err
	}
	events := make([]printer.Event, len(records))
	for index, record := range records {
		events[index] = record.Event
	}
	service := &Service{
		config: config, state: printer.State{Job: printer.JobFrom(events)},
		subscribers: map[chan Update]struct{}{},
	}
	if err := service.loadHoming(); err != nil {
		return nil, err
	}
	service.instruments, err = newInstruments(config.MeterProvider, service)
	return service, err
}

// SetRequester gives the service its session once both exist.
func (service *Service) SetRequester(requester Requester) {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	service.config.Requester = requester
}

func (service *Service) State() printer.State {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	return service.current()
}

func (service *Service) Attributes() sdcp.Attributes {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	return service.attributes
}

// HandleMessage is the session's OnMessage.
func (service *Service) HandleMessage(at time.Time, message sdcp.Message) {
	switch message := message.(type) {
	case sdcp.StatusReport:
		service.mutex.Lock()
		next, events := printer.Observe(service.state, at, message.Status)
		service.state = next
		service.observe(at)
		next = service.current()
		service.mutex.Unlock()
		service.publish(Update{State: next, Records: service.record(events)})
	case sdcp.AttributesReport:
		service.mutex.Lock()
		service.attributes = message.Attributes
		service.mutex.Unlock()
	case sdcp.ErrorReport:
		service.config.Logger.Warn("the printer reported an error", "code", message.Code)
	case sdcp.Notice:
		service.config.Logger.Info("the printer sent a notice", "kind", message.Kind, "text", message.Text)
	}
}

// HandleDisconnect is the session's OnDisconnect.
func (service *Service) HandleDisconnect(at time.Time) {
	service.mutex.Lock()
	next, events := printer.Disconnect(service.state, at)
	service.state = next
	if service.offlineSince.IsZero() {
		service.offlineSince = at
	}
	next = service.current()
	service.mutex.Unlock()
	service.publish(Update{State: next, Records: service.record(events)})
}

// Subscribe returns every update from now on, and the function that ends
// the subscription.
func (service *Service) Subscribe() (<-chan Update, func()) {
	updates := make(chan Update, SubscriberBufferUpdates)
	service.mutex.Lock()
	service.subscribers[updates] = struct{}{}
	service.mutex.Unlock()
	return updates, func() { service.drop(updates) }
}

func (service *Service) drop(updates chan Update) {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	if _, subscribed := service.subscribers[updates]; subscribed {
		delete(service.subscribers, updates)
		close(updates)
	}
}

func (service *Service) publish(update Update) {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	for updates := range service.subscribers {
		select {
		case updates <- update:
		default:
			delete(service.subscribers, updates)
			close(updates)
			service.instruments.countDroppedSubscriber(context.Background())
		}
	}
}

// KeepFresh asks the printer for its status whenever the last one is older
// than StatusRefreshInterval, until the context ends. The printer pushes its
// status while it works; this covers the times it does not.
func (service *Service) KeepFresh(ctx context.Context) {
	ticker := time.NewTicker(StatusRefreshInterval / 2)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		service.Advance(ctx)
		state := service.State()
		if !state.Connected || service.config.Now().Sub(state.ObservedAt) < StatusRefreshInterval {
			continue
		}
		if _, err := service.Send(ctx, sdcp.CommandStatus, nil); err != nil && ctx.Err() == nil {
			service.config.Logger.WarnContext(ctx, "the status could not be refreshed", "error", err)
		}
	}
}

// Send sends a command unless it is one of the few that would wreck a print
// now (printer.Permit). The printer's own refusal comes back as a Response.
func (service *Service) Send(ctx context.Context, command sdcp.Command, parameters any) (sdcp.Response, error) {
	if command == sdcp.CommandHomeAxis {
		if err := service.finishHome(ctx, command); err != nil {
			return sdcp.Response{}, err
		}
	}
	service.mutex.Lock()
	state, requester := service.current(), service.config.Requester
	service.mutex.Unlock()
	if err := printer.Permit(state, service.config.Now(), command); err != nil {
		service.instruments.countGuarded(ctx, command)
		service.config.Logger.WarnContext(ctx, "a command was refused by a guard", "command", command.Name(), "phase", state.Phase)
		return sdcp.Response{}, err
	}
	if command == sdcp.CommandStopPrint || command == sdcp.CommandPausePrint {
		service.interrupts.Add(1)
	}
	if command == sdcp.CommandSetStatus {
		left, send := service.hold(parameters)
		if !send {
			return sdcp.Response{Command: command, Acknowledgement: sdcp.Accepted}, nil
		}
		parameters = left
	}
	undo := func() {}
	if command == sdcp.CommandHomeAxis {
		undo = service.beginHome()
	}
	response, err := requester.Request(ctx, command, parameters)
	if err == nil && response.Acknowledgement != sdcp.Accepted {
		undo()
	}
	if command == sdcp.CommandStopPrint && err == nil && response.Acknowledgement == sdcp.Accepted && state.Phase == printer.PhasePreparing {
		service.mutex.Lock()
		service.stopPending = true
		service.mutex.Unlock()
	}
	return response, err
}

func (service *Service) Records(ctx context.Context, query store.Query) ([]store.Record, error) {
	return service.config.Store.Records(ctx, query)
}

func (service *Service) Jobs(ctx context.Context) ([]printer.Job, error) {
	records, err := service.config.Store.Records(ctx, store.Query{})
	if err != nil {
		return nil, err
	}
	return store.WithLiveJob(store.Jobs(records), service.State().Job), nil
}

func (service *Service) record(events []printer.Event) []store.Record {
	if len(events) == 0 {
		return nil
	}
	ctx := context.Background()
	for _, event := range events {
		service.instruments.countEvent(ctx, event)
		level := slog.LevelInfo
		if event.Kind == printer.EventUnexpectedTransition {
			level = slog.LevelWarn
		}
		if event.Kind == printer.EventLayerChanged {
			level = slog.LevelDebug
		}
		attributes := []any{"kind", event.Kind}
		if event.From != "" || event.To != "" {
			attributes = append(attributes, "from", event.From, "to", event.To)
		}
		if event.Job != nil {
			attributes = append(attributes, "task_id", event.Job.TaskID, "filename", event.Job.Filename,
				"layer", event.Job.CurrentLayer, "outcome", event.Job.Outcome)
		}
		service.config.Logger.Log(ctx, level, "printer event", attributes...)
	}
	records, err := service.config.Store.Append(ctx, events)
	if err != nil {
		service.instruments.countStoreFailure(ctx)
		service.config.Logger.ErrorContext(ctx, "events were not stored", "error", err, "events", len(events))
	}
	return records
}
