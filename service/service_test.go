package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

var (
	ctx   = context.Background()
	epoch = time.Unix(1797100000, 0).UTC()
	quiet = slog.New(slog.NewTextHandler(io.Discard, nil))
)

// direct is the simulated printer in place of the session, on a clock the
// test moves.
type direct struct {
	*simulation.Link
	clock *clock
}

func (direct *direct) tick() {
	direct.clock.now = direct.clock.now.Add(time.Second)
	direct.Link.Tick()
}

type clock struct{ now time.Time }

type fixture struct {
	*direct
	service *Service
	store   store.Store
	metrics *sdkmetric.ManualReader
}

func start(t *testing.T, events store.Store, model *simulation.Printer) *fixture {
	t.Helper()
	clock := &clock{now: epoch}
	reader := sdkmetric.NewManualReader()
	service, err := New(ctx, Config{
		StartResendDelay: time.Millisecond,
		Store:            events, Now: func() time.Time { return clock.now }, Logger: quiet,
		MeterProvider: sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
	})
	if err != nil {
		t.Fatal(err)
	}
	direct := &direct{clock: clock, Link: &simulation.Link{
		Printer: model, Now: func() time.Time { return clock.now }, Deliver: service.HandleMessage,
	}}
	service.SetRequester(direct)
	if _, err := service.Send(ctx, sdcp.CommandStatus, nil); err != nil {
		t.Fatal(err)
	}
	return &fixture{direct: direct, service: service, store: events, metrics: reader}
}

func (fixture *fixture) metric(t *testing.T, name string, labels map[string]string) float64 {
	t.Helper()
	var collected metricdata.ResourceMetrics
	if err := fixture.metrics.Collect(ctx, &collected); err != nil {
		t.Fatal(err)
	}
	matches := func(set interface {
		Value(key string) (string, bool)
	}) bool {
		for key, want := range labels {
			if got, _ := set.Value(key); got != want {
				return false
			}
		}
		return true
	}
	for _, scope := range collected.ScopeMetrics {
		for _, metric := range scope.Metrics {
			if metric.Name != name {
				continue
			}
			switch data := metric.Data.(type) {
			case metricdata.Sum[int64]:
				for _, point := range data.DataPoints {
					if matches(stringSet{point.Attributes.ToSlice()}) {
						return float64(point.Value)
					}
				}
			case metricdata.Gauge[float64]:
				for _, point := range data.DataPoints {
					if matches(stringSet{point.Attributes.ToSlice()}) {
						return point.Value
					}
				}
			}
		}
	}
	return -1
}

func TestAPrintIsFollowedStoredAndMeasured(t *testing.T) {
	fixture := start(t, store.NewMemory(), simulation.New(map[string]int{"part.gcode": 3}))
	response, err := fixture.service.Send(ctx, sdcp.CommandStartPrint, map[string]any{"Filename": "/local/part.gcode"})
	if err != nil || response.Acknowledgement != sdcp.Accepted {
		t.Fatalf("start: %+v, %v", response, err)
	}
	for range 5 {
		fixture.tick()
	}
	if state := fixture.service.State(); state.Phase != printer.PhasePrinting || state.Job.CurrentLayer != 1 {
		t.Fatalf("got %s, %+v", state.Phase, state.Job)
	}
	if got := fixture.metric(t, "carbonctl.printer.phase", map[string]string{"phase": "printing"}); got != 1 {
		t.Fatalf("phase gauge for printing is %v", got)
	}
	if got := fixture.metric(t, "carbonctl.printer.job.layer", map[string]string{"kind": "total"}); got != 3 {
		t.Fatalf("total layers gauge is %v", got)
	}
	for range 3 {
		fixture.tick()
	}
	jobs, err := fixture.service.Jobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].Outcome != printer.OutcomeComplete || jobs[0].Filename != "part.gcode" {
		t.Fatalf("got %+v, %v", jobs, err)
	}
	if got := fixture.metric(t, "carbonctl.printer.jobs", map[string]string{"outcome": "complete"}); got != 1 {
		t.Fatalf("jobs counter is %v", got)
	}
	if got := fixture.metric(t, "carbonctl.printer.unexpected_transitions", nil); got != -1 {
		t.Fatalf("%v unexpected transitions", got)
	}
}

func TestAGuardedCommandIsRefusedAndNeverSent(t *testing.T) {
	fixture := start(t, store.NewMemory(), simulation.New(map[string]int{"part.gcode": 30}))
	_, _ = fixture.service.Send(ctx, sdcp.CommandStartPrint, map[string]any{"Filename": "/local/part.gcode"})
	fixture.tick()
	sentBefore := len(fixture.Sent)
	_, err := fixture.service.Send(ctx, sdcp.CommandMoveAxis, map[string]any{"Axis": "X"})
	var refusal printer.Refusal
	if !errors.As(err, &refusal) || refusal.Reason != "the printer is preparing" || len(fixture.Sent) != sentBefore {
		t.Fatalf("got %v, sent %v", err, fixture.Sent)
	}
	if got := fixture.metric(t, "carbonctl.commands.guarded", map[string]string{"command": "move-axis"}); got != 1 {
		t.Fatalf("guarded counter is %v", got)
	}
}

func TestARestartMidPrintDoesNotStartTheJobTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	model := simulation.New(map[string]int{"part.gcode": 30})
	events, err := store.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	before := start(t, events, model)
	_, _ = before.service.Send(ctx, sdcp.CommandStartPrint, map[string]any{"Filename": "/local/part.gcode"})
	for range 6 {
		before.tick()
	}
	_ = events.Close()

	reopened, err := store.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	after := start(t, reopened, model)
	after.clock.now = before.clock.now
	for range 40 {
		after.tick()
	}
	records, err := after.service.Records(ctx, store.Query{TaskID: "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	started, ended := 0, 0
	for _, record := range records {
		switch record.Event.Kind {
		case printer.EventJobStarted:
			started++
		case printer.EventJobEnded:
			ended++
		}
	}
	if started != 1 || ended != 1 {
		t.Fatalf("job started %d times and ended %d times", started, ended)
	}
}

func TestADisconnectIsStoredAndTheGaugeDrops(t *testing.T) {
	fixture := start(t, store.NewMemory(), simulation.New(nil))
	fixture.service.HandleDisconnect(epoch.Add(time.Second))
	if fixture.service.State().Connected {
		t.Fatal("still connected")
	}
	if got := fixture.metric(t, "carbonctl.printer.connected", nil); got != 0 {
		t.Fatalf("connected gauge is %v", got)
	}
	records, _ := fixture.service.Records(ctx, store.Query{})
	if last := records[len(records)-1]; last.Event.Kind != printer.EventDisconnected {
		t.Fatalf("last record is %+v", last)
	}
}

type failing struct{ store.Store }

func (failing) Append(context.Context, []printer.Event) ([]store.Record, error) {
	return nil, errors.New("disk full")
}

func TestAStoreThatFailsIsCountedAndTheStateStillFollows(t *testing.T) {
	fixture := start(t, failing{store.NewMemory()}, simulation.New(map[string]int{"part.gcode": 3}))
	_, _ = fixture.service.Send(ctx, sdcp.CommandStartPrint, map[string]any{"Filename": "/local/part.gcode"})
	fixture.tick()
	if fixture.service.State().Phase != printer.PhasePreparing {
		t.Fatalf("got %s", fixture.service.State().Phase)
	}
	if got := fixture.metric(t, "carbonctl.store.failures", nil); got < 1 {
		t.Fatalf("store failures counter is %v", got)
	}
}

func TestASubscriberGetsEveryUpdateAndASlowOneIsDropped(t *testing.T) {
	fixture := start(t, store.NewMemory(), simulation.New(map[string]int{"part.gcode": 2}))
	updates, cancel := fixture.service.Subscribe()
	defer cancel()
	slow, _ := fixture.service.Subscribe()

	if _, err := fixture.service.Send(ctx, sdcp.CommandStartPrint, map[string]any{"Filename": "/local/part.gcode"}); err != nil {
		t.Fatal(err)
	}
	update := <-updates
	if len(update.Records) == 0 || update.State.Job.Filename == "" {
		t.Fatalf("the first update carries no job: %+v", update)
	}

	for range SubscriberBufferUpdates + 1 {
		fixture.tick()
		for len(updates) > 0 {
			<-updates
		}
	}
	received := 0
	for range slow {
		received++
	}
	if received != SubscriberBufferUpdates {
		t.Fatalf("the slow subscriber got %d updates before it was dropped, want %d", received, SubscriberBufferUpdates)
	}
	if dropped := fixture.metric(t, "carbonctl.subscribers.dropped", nil); dropped != 1 {
		t.Fatalf("dropped subscribers counted %v, want 1", dropped)
	}
}

func TestStartPrintReturnsTheJobThePrinterShows(t *testing.T) {
	fixture := start(t, store.NewMemory(), simulation.New(map[string]int{"part.gcode": 3}))
	started, err := fixture.service.StartPrint(ctx, sdcp.StartPrint{Path: "/local/part.gcode"})
	if err != nil || started.Phase != printer.PhasePreparing || started.Job.TaskID != "task-1" || started.Job.Filename != "part.gcode" {
		t.Fatalf("got %+v %v", started, err)
	}
	if started := fixture.metric(t, "carbonctl.print.starts", map[string]string{"outcome": "started"}); started != 1 {
		t.Fatalf("starts counted %v", started)
	}
}

func TestStartPrintSendsAFileNotFoundStartThreeTimes(t *testing.T) {
	model := simulation.New(map[string]int{"part.gcode": 3})
	model.Inject(simulation.FaultRefuseEveryStart)
	fixture := start(t, store.NewMemory(), model)
	_, err := fixture.service.StartPrint(ctx, sdcp.StartPrint{Path: "/local/part.gcode"})
	var refused StartRefused
	if !errors.As(err, &refused) || refused.Sends != printer.StartSendsMaximum {
		t.Fatalf("got %v", err)
	}
}

func TestStartPrintDoesNotResendAFileThatIsNotListed(t *testing.T) {
	fixture := start(t, store.NewMemory(), simulation.New(nil))
	_, err := fixture.service.StartPrint(ctx, sdcp.StartPrint{Path: "/local/missing.gcode"})
	var refused StartRefused
	if !errors.As(err, &refused) || refused.Sends != 1 {
		t.Fatalf("got %v", err)
	}
}

func TestStartPrintDoesNotTakeAcceptanceForAStartedPrint(t *testing.T) {
	model := simulation.New(map[string]int{"part.gcode": 3})
	model.Inject(simulation.FaultHangAfterStart)
	clock := &clock{now: epoch}
	service, err := New(ctx, Config{Store: store.NewMemory(), Now: func() time.Time { return clock.now }, Logger: quiet, StartResendDelay: time.Millisecond, StartConfirmationTimeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	service.SetRequester(&simulation.Link{Printer: model, Now: func() time.Time { return clock.now }, Deliver: service.HandleMessage})
	if _, err := service.Send(ctx, sdcp.CommandStatus, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartPrint(ctx, sdcp.StartPrint{Path: "/local/part.gcode"}); !errors.Is(err, ErrStartNotConfirmed) {
		t.Fatalf("got %v", err)
	}
}

func TestStartPrintTakesAJobAtWorkWithoutItsTask(t *testing.T) {
	model := simulation.New(map[string]int{"part.gcode": 3})
	model.Inject(simulation.FaultLateTask)
	fixture := start(t, store.NewMemory(), model)
	started, err := fixture.service.StartPrint(ctx, sdcp.StartPrint{Path: "/local/part.gcode"})
	if err != nil || started.Phase != printer.PhasePreparing || started.Job.Exists() || started.StartingFilename != "part.gcode" {
		t.Fatalf("got %+v %v", started, err)
	}
	for range 6 {
		fixture.Tick()
	}
	if job := fixture.service.State().Job; job.Filename != "part.gcode" || !job.Active() || fixture.service.State().StartingFilename != "" {
		t.Fatalf("the job the printer named late is %+v", job)
	}
}

func TestStartPrintIsGuardedWhileAJobIsUnderway(t *testing.T) {
	fixture := start(t, store.NewMemory(), simulation.New(map[string]int{"part.gcode": 30, "other.gcode": 3}))
	if _, err := fixture.service.StartPrint(ctx, sdcp.StartPrint{Path: "/local/part.gcode"}); err != nil {
		t.Fatal(err)
	}
	sent := len(fixture.Sent)
	_, err := fixture.service.StartPrint(ctx, sdcp.StartPrint{Path: "/local/other.gcode"})
	var guarded printer.Refusal
	if !errors.As(err, &guarded) || len(fixture.Sent) != sent {
		t.Fatalf("got %v, sent %v", err, fixture.Sent[sent:])
	}
}

func TestTheJobUnderwayGaugeHoldsWhileThePrinterIsAway(t *testing.T) {
	fixture := start(t, store.NewMemory(), simulation.New(map[string]int{"part.gcode": 3}))
	if got := fixture.metric(t, "carbonctl.printer.job.underway", nil); got != 0 {
		t.Fatalf("before a job the gauge is %v", got)
	}
	if _, err := fixture.service.Send(ctx, sdcp.CommandStartPrint, map[string]any{"Filename": "/local/part.gcode"}); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		fixture.tick()
	}
	if !fixture.service.State().Job.Active() {
		t.Fatal("no job after the start")
	}
	fixture.service.HandleDisconnect(epoch.Add(time.Minute))
	if got := fixture.metric(t, "carbonctl.printer.job.underway", nil); got != 1 {
		t.Fatalf("disconnected mid-job, the gauge is %v", got)
	}
	if got := fixture.metric(t, "carbonctl.printer.job.progress", nil); got != -1 {
		t.Fatalf("disconnected, progress is still reported: %v", got)
	}
}

func TestAHeldNozzleRequestOutlastsCarbonctl(t *testing.T) {
	path := filepath.Join(t.TempDir(), "home.json")
	now := time.Date(2026, 12, 22, 20, 0, 31, 0, time.UTC)
	config := Config{Store: store.NewMemory(), Now: func() time.Time { return now }, HomePath: path}
	first, err := New(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	first.beginHome()
	off := 0.0
	if _, send := first.hold(sdcp.SetStatus{NozzleTarget: &off}); send {
		t.Fatal("not held")
	}
	second, err := New(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	if home := second.homing.Home; home == nil || home.Held == nil || *home.Held != 0 {
		t.Fatalf("lost: %+v", second.homing)
	}
}
