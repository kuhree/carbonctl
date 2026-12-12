package session

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
)

var testLimits = Limits{
	DialTimeout:           time.Second,
	RequestTimeout:        200 * time.Millisecond,
	HeartbeatInterval:     20 * time.Millisecond,
	SilenceMaximum:        time.Second,
	ReconnectDelayMinimum: 5 * time.Millisecond,
	ReconnectDelayMaximum: 20 * time.Millisecond,
	MessageMaximumBytes:   1 << 20,
	PendingMaximum:        8,
}

// host puts the simulated printer behind a real websocket.
type host struct {
	server     *httptest.Server
	mutex      sync.Mutex
	printer    *simulation.Printer
	connection *websocket.Conn
	heartbeats atomic.Int64
}

func newHost(t *testing.T, printer *simulation.Printer) *host {
	t.Helper()
	host := &host{printer: printer}
	upgrader := websocket.Upgrader{}
	host.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		connection, err := upgrader.Upgrade(writer, request, nil)
		if err != nil {
			return
		}
		host.mutex.Lock()
		host.connection = connection
		host.mutex.Unlock()
		for {
			_, frame, err := connection.ReadMessage()
			if err != nil {
				return
			}
			if string(frame) == simulation.Heartbeat {
				host.heartbeats.Add(1)
			}
			host.mutex.Lock()
			for _, answer := range host.printer.Handle(frame) {
				_ = connection.WriteMessage(websocket.TextMessage, answer)
			}
			host.mutex.Unlock()
		}
	}))
	t.Cleanup(host.server.Close)
	return host
}

func (host *host) url() string { return "ws" + strings.TrimPrefix(host.server.URL, "http") }

func (host *host) with(change func(*simulation.Printer)) {
	host.mutex.Lock()
	defer host.mutex.Unlock()
	change(host.printer)
}

func (host *host) push(frame []byte) {
	host.mutex.Lock()
	defer host.mutex.Unlock()
	_ = host.connection.WriteMessage(websocket.TextMessage, frame)
}

func (host *host) drop() {
	host.mutex.Lock()
	defer host.mutex.Unlock()
	_ = host.connection.Close()
}

type received struct {
	mutex       sync.Mutex
	messages    []sdcp.Message
	disconnects int
}

func (received *received) statuses() []sdcp.Status {
	received.mutex.Lock()
	defer received.mutex.Unlock()
	var statuses []sdcp.Status
	for _, message := range received.messages {
		if report, ok := message.(sdcp.StatusReport); ok {
			statuses = append(statuses, report.Status)
		}
	}
	return statuses
}

type fixture struct {
	host     *host
	session  *Session
	received *received
	metrics  *sdkmetric.ManualReader
	spans    *tracetest.InMemoryExporter
}

func start(t *testing.T, printer *simulation.Printer) *fixture {
	t.Helper()
	fixture := &fixture{
		host: newHost(t, printer), received: &received{},
		metrics: sdkmetric.NewManualReader(), spans: tracetest.NewInMemoryExporter(),
	}
	session, err := New(Config{
		URL:         fixture.host.url(),
		MainboardID: simulation.MainboardID,
		OnMessage: func(_ time.Time, message sdcp.Message) {
			fixture.received.mutex.Lock()
			fixture.received.messages = append(fixture.received.messages, message)
			fixture.received.mutex.Unlock()
		},
		OnDisconnect: func(time.Time) {
			fixture.received.mutex.Lock()
			fixture.received.disconnects++
			fixture.received.mutex.Unlock()
		},
		Limits:         testLimits,
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		MeterProvider:  sdkmetric.NewMeterProvider(sdkmetric.WithReader(fixture.metrics)),
		TracerProvider: sdktrace.NewTracerProvider(sdktrace.WithSyncer(fixture.spans)),
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.session = session
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { session.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	eventually(t, "the session connects", session.Connected)
	return fixture
}

func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRequestGetsItsOwnReply(t *testing.T) {
	fixture := start(t, simulation.New(map[string]int{"part.gcode": 3}))
	response, err := fixture.session.Request(context.Background(), sdcp.CommandListFiles, map[string]string{"Url": "/local"})
	if err != nil {
		t.Fatal(err)
	}
	files, err := response.Files()
	if err != nil || len(files) != 1 || files[0].Path != "/local/part.gcode" {
		t.Fatalf("got %+v, %v", files, err)
	}
}

func TestTheStatusArrivesOnConnectingAndWhenPushed(t *testing.T) {
	fixture := start(t, simulation.New(map[string]int{"part.gcode": 3}))
	eventually(t, "the first status arrives", func() bool { return len(fixture.received.statuses()) >= 1 })
	response, err := fixture.session.Request(context.Background(), sdcp.CommandStartPrint, map[string]any{"Filename": "/local/part.gcode"})
	if err != nil || response.Acknowledgement != sdcp.Accepted {
		t.Fatalf("start: %+v, %v", response, err)
	}
	var frame []byte
	fixture.host.with(func(printer *simulation.Printer) { printer.Tick(); frame = printer.StatusFrame() })
	fixture.host.push(frame)
	eventually(t, "the pushed status arrives", func() bool {
		statuses := fixture.received.statuses()
		return statuses[len(statuses)-1].Print.Status == sdcp.PrintHoming
	})
}

func TestARefusalIsAResponseNotAnError(t *testing.T) {
	fixture := start(t, simulation.New(nil))
	response, err := fixture.session.Request(context.Background(), sdcp.CommandStartPrint, map[string]any{"Filename": "/local/missing.gcode"})
	if err != nil || response.Acknowledgement != 2 {
		t.Fatalf("got %+v, %v", response, err)
	}
}

func TestAReplyWithAStrayByteStillMatches(t *testing.T) {
	printer := simulation.New(nil)
	printer.Inject(simulation.FaultStrayByte)
	fixture := start(t, printer)
	if _, err := fixture.session.Request(context.Background(), sdcp.CommandListFiles, nil); err != nil {
		t.Fatal(err)
	}
}

func TestNoReplyTimesOutAndLeavesNothingPending(t *testing.T) {
	fixture := start(t, simulation.New(nil))
	fixture.host.with(func(printer *simulation.Printer) { printer.Inject(simulation.FaultNoReply) })
	_, err := fixture.session.Request(context.Background(), sdcp.CommandListFiles, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
	eventually(t, "nothing is pending", func() bool {
		fixture.session.mutex.Lock()
		defer fixture.session.mutex.Unlock()
		return len(fixture.session.pending) == 0
	})
}

func TestTooManyPendingRequestsAreRefusedAtOnce(t *testing.T) {
	fixture := start(t, simulation.New(nil))
	eventually(t, "the first reads finish", func() bool { return len(fixture.received.statuses()) >= 1 })
	fixture.host.with(func(printer *simulation.Printer) { printer.Inject(simulation.FaultNoReply) })
	var waiting sync.WaitGroup
	for range testLimits.PendingMaximum {
		waiting.Go(func() { _, _ = fixture.session.Request(context.Background(), sdcp.CommandListFiles, nil) })
	}
	eventually(t, "the pending requests are registered", func() bool {
		fixture.session.mutex.Lock()
		defer fixture.session.mutex.Unlock()
		return len(fixture.session.pending) == testLimits.PendingMaximum
	})
	if _, err := fixture.session.Request(context.Background(), sdcp.CommandListFiles, nil); !errors.Is(err, ErrTooManyPending) {
		t.Fatalf("got %v", err)
	}
	waiting.Wait()
}

func TestADroppedConnectionFailsItsRequestsAndComesBack(t *testing.T) {
	fixture := start(t, simulation.New(map[string]int{"part.gcode": 3}))
	eventually(t, "the first reads finish", func() bool { return len(fixture.received.statuses()) >= 1 })
	fixture.host.with(func(printer *simulation.Printer) { printer.Inject(simulation.FaultNoReply) })
	failed := make(chan error, 1)
	go func() {
		_, err := fixture.session.Request(context.Background(), sdcp.CommandListFiles, nil)
		failed <- err
	}()
	eventually(t, "the request is pending", func() bool {
		fixture.session.mutex.Lock()
		defer fixture.session.mutex.Unlock()
		return len(fixture.session.pending) == 1
	})
	fixture.host.drop()
	if err := <-failed; !errors.Is(err, ErrDisconnected) {
		t.Fatalf("got %v", err)
	}
	eventually(t, "the disconnect is reported", func() bool {
		fixture.received.mutex.Lock()
		defer fixture.received.mutex.Unlock()
		return fixture.received.disconnects == 1
	})
	fixture.host.with(func(printer *simulation.Printer) { *printer = *simulation.New(map[string]int{"part.gcode": 3}) })
	eventually(t, "a request works again", func() bool {
		_, err := fixture.session.Request(context.Background(), sdcp.CommandListFiles, nil)
		return err == nil
	})
}

func TestRequestWithoutAConnectionFailsAtOnce(t *testing.T) {
	session, err := New(Config{URL: "ws://127.0.0.1:1/websocket", MainboardID: "m", Limits: testLimits})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Request(context.Background(), sdcp.CommandStatus, nil); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("got %v", err)
	}
}

func TestManyRequestsAtOnceEachGetTheirOwnReply(t *testing.T) {
	fixture := start(t, simulation.New(map[string]int{"part.gcode": 3}))
	var failures atomic.Int64
	var waiting sync.WaitGroup
	for worker := range 6 {
		waiting.Go(func() {
			for range 50 {
				command := []sdcp.Command{sdcp.CommandListFiles, sdcp.CommandStatus, sdcp.CommandAttributes}[worker%3]
				response, err := fixture.session.Request(context.Background(), command, nil)
				if err != nil || response.Command != command {
					failures.Add(1)
				}
			}
		})
	}
	waiting.Wait()
	if failures.Load() != 0 {
		t.Fatalf("%d requests got an error or another request's reply", failures.Load())
	}
}

func TestTheHeartbeatIsSent(t *testing.T) {
	fixture := start(t, simulation.New(nil))
	eventually(t, "heartbeats arrive", func() bool { return fixture.host.heartbeats.Load() >= 2 })
}

func TestRequestsAreMeasuredAndTraced(t *testing.T) {
	fixture := start(t, simulation.New(nil))
	if _, err := fixture.session.Request(context.Background(), sdcp.CommandListFiles, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.session.Request(context.Background(), sdcp.CommandStartPrint, map[string]any{"Filename": "/local/missing.gcode"}); err != nil {
		t.Fatal(err)
	}
	var collected metricdata.ResourceMetrics
	if err := fixture.metrics.Collect(context.Background(), &collected); err != nil {
		t.Fatal(err)
	}
	counted := map[string]int64{}
	names := map[string]bool{}
	for _, scope := range collected.ScopeMetrics {
		for _, metric := range scope.Metrics {
			names[metric.Name] = true
			if sum, ok := metric.Data.(metricdata.Sum[int64]); ok && metric.Name == "carbonctl.sdcp.requests" {
				for _, point := range sum.DataPoints {
					command, _ := point.Attributes.Value("command")
					outcome, _ := point.Attributes.Value("outcome")
					counted[command.AsString()+" "+outcome.AsString()] = point.Value
				}
			}
		}
	}
	if counted["list-files accepted"] != 1 || counted["start-print refused"] != 1 {
		t.Fatalf("got %v", counted)
	}
	for _, name := range []string{"carbonctl.sdcp.request.duration", "carbonctl.sdcp.messages", "carbonctl.sdcp.connections", "carbonctl.sdcp.connected"} {
		if !names[name] {
			t.Errorf("no metric %s", name)
		}
	}
	traced := map[string]bool{}
	for _, span := range fixture.spans.GetSpans() {
		traced[span.Name] = true
	}
	if !traced["sdcp list-files"] || !traced["sdcp start-print"] {
		t.Fatalf("got spans %v", traced)
	}
}

func TestReconnectDelayDoublesToItsMaximum(t *testing.T) {
	limits := Limits{ReconnectDelayMinimum: time.Second, ReconnectDelayMaximum: 5 * time.Second}
	var delays []time.Duration
	delay := time.Duration(0)
	for range 5 {
		delay = nextReconnectDelay(limits, delay)
		delays = append(delays, delay)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second}
	for index := range want {
		if delays[index] != want[index] {
			t.Fatalf("got %v", delays)
		}
	}
}

// With CARBONCTL_PRINTER_ADDRESS set, this reads the real printer with
// commands that change nothing.
func TestLiveReadOnly(t *testing.T) {
	address := os.Getenv("CARBONCTL_PRINTER_ADDRESS")
	if address == "" {
		t.Skip("CARBONCTL_PRINTER_ADDRESS is not set")
	}
	received := &received{}
	session, err := New(Config{
		URL: "ws://" + address + ":3030/websocket",
		Discover: func(ctx context.Context) (string, error) {
			discovery, err := Discover(ctx, address)
			return discovery.MainboardID, err
		},
		OnMessage: func(_ time.Time, message sdcp.Message) {
			received.mutex.Lock()
			received.messages = append(received.messages, message)
			received.mutex.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { session.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(10 * time.Second)
	for !session.Connected() || len(received.statuses()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no connection or no status from the printer in 10 s")
		}
		time.Sleep(10 * time.Millisecond)
	}
	response, err := session.Request(ctx, sdcp.CommandListFiles, map[string]string{"Url": "/local"})
	if err != nil {
		t.Fatal(err)
	}
	files, err := response.Files()
	if err != nil {
		t.Fatal(err)
	}
	status := received.statuses()[0]
	t.Logf("%d files; machine %v, print status %d, nozzle %.0f of %.0f", len(files), status.MachineStates,
		status.Print.Status, status.NozzleTemperature, status.NozzleTarget)
}
