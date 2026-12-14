package printer

import (
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
)

var epoch = time.Unix(1797100000, 0).UTC()

func idleStatus() sdcp.Status {
	return sdcp.Status{MachineStates: []sdcp.MachineState{sdcp.MachineIdle}}
}

func printStatus(status sdcp.PrintStatus, taskID string) sdcp.Status {
	return sdcp.Status{
		MachineStates: []sdcp.MachineState{sdcp.MachinePrinting},
		Print:         sdcp.PrintInfo{Status: status, TaskID: taskID},
	}
}

func TestPhaseOf(t *testing.T) {
	cases := []struct {
		name   string
		status sdcp.Status
		want   Phase
	}{
		{"idle", idleStatus(), PhaseIdle},
		{"machine printing before the print reports", sdcp.Status{MachineStates: []sdcp.MachineState{sdcp.MachinePrinting}}, PhasePreparing},
		{"preheating", printStatus(sdcp.PrintPreheating, ""), PhasePreparing},
		{"printing", printStatus(sdcp.PrintPrinting, "a"), PhasePrinting},
		{"paused", printStatus(sdcp.PrintPaused, "a"), PhasePaused},
		{"complete", printStatus(sdcp.PrintComplete, "a"), PhaseComplete},
		{"a print error wins over the status", sdcp.Status{
			MachineStates: []sdcp.MachineState{sdcp.MachinePrinting},
			Print:         sdcp.PrintInfo{Status: sdcp.PrintPrinting, ErrorNumber: 2},
		}, PhaseFailed},
		{"file transfer", sdcp.Status{MachineStates: []sdcp.MachineState{sdcp.MachineFileTransfer}}, PhaseBusy},
		{"the machine stopped, as after a file transfer", sdcp.Status{MachineStates: []sdcp.MachineState{sdcp.MachineStopped}}, PhaseStopped},
		{"a print status no list has", printStatus(99, "a"), PhaseUnknown},
		{"a machine state no list has", sdcp.Status{MachineStates: []sdcp.MachineState{99}}, PhaseUnknown},
		{"no machine state", sdcp.Status{}, PhaseUnknown},
	}
	for _, test := range cases {
		if got := PhaseOf(test.status); got != test.want {
			t.Errorf("%s: got %s, want %s", test.name, got, test.want)
		}
	}
}

func TestPhaseOfTheRecordedStatus(t *testing.T) {
	frame, err := os.ReadFile("../sdcp/testdata/status_preparing.json")
	if err != nil {
		t.Fatal(err)
	}
	message, err := sdcp.Decode(frame)
	if err != nil {
		t.Fatal(err)
	}
	if got := PhaseOf(message.(sdcp.StatusReport).Status); got != PhasePreparing {
		t.Fatalf("got %s", got)
	}
}

func TestEveryPhaseHasItsExpectedTransitions(t *testing.T) {
	known := map[Phase]bool{}
	for _, phase := range Phases {
		known[phase] = true
	}
	for _, phase := range Phases {
		if _, ok := expectedNext[phase]; !ok && phase != PhaseUnknown {
			t.Errorf("%s has no row in expectedNext", phase)
		}
	}
	for from, targets := range expectedNext {
		for _, to := range targets {
			if !known[from] || !known[to] || from == to {
				t.Errorf("expectedNext has %s to %s", from, to)
			}
		}
	}
	for _, mapped := range phaseOfPrintStatus {
		if !known[mapped] {
			t.Errorf("phaseOfPrintStatus names %s", mapped)
		}
	}
}

type run struct {
	state  State
	events []Event
	now    time.Time
}

func (run *run) observe(status sdcp.Status) {
	run.now = run.now.Add(time.Second)
	var events []Event
	run.state, events = Observe(run.state, run.now, status)
	run.events = append(run.events, events...)
}

func (run *run) kinds() []EventKind {
	kinds := make([]EventKind, 0, len(run.events))
	for _, event := range run.events {
		if event.Kind != EventPhaseChanged && event.Kind != EventLayerChanged {
			kinds = append(kinds, event.Kind)
		}
	}
	return kinds
}

func (run *run) count(kind EventKind) int {
	count := 0
	for _, event := range run.events {
		if event.Kind == kind {
			count++
		}
	}
	return count
}

func TestAPrintFromStartToComplete(t *testing.T) {
	model := simulation.New(map[string]int{"part.gcode": 3})
	run := &run{now: epoch}
	run.observe(model.Status())
	if ack := model.Send(sdcp.CommandStartPrint, "part.gcode"); ack != sdcp.Accepted {
		t.Fatalf("start answered %d", ack)
	}
	for step := 0; step < 10; step++ {
		run.observe(model.Status())
		model.Tick()
	}
	want := []EventKind{EventConnected, EventJobStarted, EventJobEnded}
	if !reflect.DeepEqual(run.kinds(), want) {
		t.Fatalf("got %v", run.kinds())
	}
	job := run.state.Job
	if job.TaskID != "task-1" || job.Filename != "part.gcode" || job.Outcome != OutcomeComplete ||
		job.CurrentLayer != 3 || job.Active() || run.state.Phase != PhaseComplete {
		t.Fatalf("got %+v in %s", job, run.state.Phase)
	}
	if run.count(EventLayerChanged) != 3 {
		t.Fatalf("got %d layer events", run.count(EventLayerChanged))
	}
}

func TestPauseResumeAndStop(t *testing.T) {
	model := simulation.New(map[string]int{"part.gcode": 50})
	run := &run{now: epoch}
	step := func() { model.Tick(); run.observe(model.Status()) }
	model.Send(sdcp.CommandStartPrint, "part.gcode")
	for range 6 {
		step()
	}
	model.Send(sdcp.CommandPausePrint, "")
	step()
	if run.state.Phase != PhasePaused {
		t.Fatalf("after pause: %s", run.state.Phase)
	}
	model.Send(sdcp.CommandResumePrint, "")
	run.observe(model.Status())
	step()
	if run.state.Phase != PhasePrinting || !run.state.Job.Active() {
		t.Fatalf("after resume: %s", run.state.Phase)
	}
	model.Send(sdcp.CommandStopPrint, "")
	run.observe(model.Status())
	step()
	if run.state.Phase != PhaseStopped || run.state.Job.Outcome != OutcomeStopped {
		t.Fatalf("after stop: %s, %+v", run.state.Phase, run.state.Job)
	}
	if run.count(EventUnexpectedTransition) != 0 {
		t.Fatalf("unexpected transitions: %+v", run.events)
	}
}

func TestAStartThatNeverLoadsHasNoJob(t *testing.T) {
	model := simulation.New(map[string]int{"part.gcode": 3})
	model.Inject(simulation.FaultHangAfterStart)
	run := &run{now: epoch}
	run.observe(model.Status())
	if ack := model.Send(sdcp.CommandStartPrint, "part.gcode"); ack != sdcp.Accepted {
		t.Fatalf("start answered %d", ack)
	}
	for range 20 {
		model.Tick()
		run.observe(model.Status())
	}
	if run.state.Phase != PhasePreparing || run.state.Job.Exists() || run.count(EventJobStarted) != 0 {
		t.Fatalf("got %s with job %+v", run.state.Phase, run.state.Job)
	}
}

func TestTheRefusedFirstStartIsAcceptedTheSecondTime(t *testing.T) {
	model := simulation.New(map[string]int{"part.gcode": 3})
	model.Inject(simulation.FaultRefuseNextStart)
	if ack := model.Send(sdcp.CommandStartPrint, "part.gcode"); ack != 2 {
		t.Fatalf("first start answered %d", ack)
	}
	if ack := model.Send(sdcp.CommandStartPrint, "part.gcode"); ack != sdcp.Accepted {
		t.Fatalf("second start answered %d", ack)
	}
}

func TestAJobWhoseEndWasNotSeenIsLost(t *testing.T) {
	run := &run{now: epoch}
	run.observe(printStatus(sdcp.PrintPrinting, "a"))
	run.observe(printStatus(sdcp.PrintPrinting, "b"))
	run.observe(idleStatus())
	ended := []Event{}
	for _, event := range run.events {
		if event.Kind == EventJobEnded {
			ended = append(ended, event)
		}
	}
	if len(ended) != 2 || ended[0].Job.TaskID != "a" || ended[0].Job.Outcome != OutcomeLost ||
		ended[1].Job.TaskID != "b" || ended[1].Job.Outcome != OutcomeLost {
		t.Fatalf("got %+v", ended)
	}
}

func TestAnEndedTaskStillReportedDoesNotStartAgain(t *testing.T) {
	run := &run{now: epoch}
	run.observe(printStatus(sdcp.PrintPrinting, "a"))
	run.observe(printStatus(sdcp.PrintComplete, "a"))
	lingering := idleStatus()
	lingering.Print.TaskID = "a"
	run.observe(lingering)
	run.observe(lingering)
	if run.count(EventJobStarted) != 1 || run.count(EventJobEnded) != 1 || run.state.Job.Outcome != OutcomeComplete {
		t.Fatalf("got %+v", run.events)
	}
}

func TestAnUnexpectedTransitionIsFollowedAndReported(t *testing.T) {
	run := &run{now: epoch}
	run.observe(idleStatus())
	run.observe(printStatus(sdcp.PrintComplete, ""))
	if run.state.Phase != PhaseComplete || run.count(EventUnexpectedTransition) != 1 {
		t.Fatalf("got %s, %+v", run.state.Phase, run.events)
	}
}

func TestDisconnectKeepsTheLastStatusAndReconnectIsNotUnexpected(t *testing.T) {
	run := &run{now: epoch}
	run.observe(printStatus(sdcp.PrintPrinting, "a"))
	state, events := Disconnect(run.state, run.now)
	if state.Connected || state.Phase != PhasePrinting || len(events) != 1 || events[0].Kind != EventDisconnected {
		t.Fatalf("got %+v, %+v", state, events)
	}
	if again, events := Disconnect(state, run.now); again.Connected || events != nil {
		t.Fatalf("a second disconnect gave %+v", events)
	}
	run.state = state
	run.observe(idleStatus())
	if run.count(EventUnexpectedTransition) != 0 || run.state.Job.Outcome != OutcomeLost {
		t.Fatalf("got %+v", run.events)
	}
}

func TestARestartCarriesOnWithTheStoredJob(t *testing.T) {
	before := &run{now: epoch}
	before.observe(printStatus(sdcp.PrintPrinting, "a"))
	after := &run{now: before.now, state: State{Job: JobFrom(before.events)}}
	after.observe(printStatus(sdcp.PrintPrinting, "a"))
	after.observe(printStatus(sdcp.PrintComplete, "a"))
	if after.count(EventJobStarted) != 0 || after.count(EventJobEnded) != 1 || after.state.Job.StartedAt != before.state.Job.StartedAt {
		t.Fatalf("got %+v", after.events)
	}
	if (JobFrom(nil) != Job{}) {
		t.Fatal("an empty history has a job")
	}
}

func TestPermit(t *testing.T) {
	printing := State{Connected: true, ObservedAt: epoch, Phase: PhasePrinting}
	idle := State{Connected: true, ObservedAt: epoch, Phase: PhaseIdle}
	cases := []struct {
		name    string
		state   State
		now     time.Time
		command sdcp.Command
		reason  string
	}{
		{"move at rest", idle, epoch, sdcp.CommandMoveAxis, ""},
		{"start at rest", idle, epoch, sdcp.CommandStartPrint, ""},
		{"move under a print", printing, epoch, sdcp.CommandMoveAxis, "the printer is printing"},
		{"home under a print", printing, epoch, sdcp.CommandHomeAxis, "the printer is printing"},
		{"start over a print", printing, epoch, sdcp.CommandStartPrint, "the printer is printing"},
		{"move on an old status", idle, epoch.Add(time.Minute), sdcp.CommandMoveAxis, "the last status is 1m0s old"},
		{"move when not connected", State{}, epoch, sdcp.CommandMoveAxis, "the printer is not connected, so its phase is not known"},
		{"stop under a print", printing, epoch, sdcp.CommandStopPrint, ""},
		{"set fans under a print", printing, epoch, sdcp.CommandSetStatus, ""},
		{"stop when not connected", State{}, epoch, sdcp.CommandStopPrint, ""},
	}
	for _, test := range cases {
		err := Permit(test.state, test.now, test.command)
		switch {
		case test.reason == "" && err != nil:
			t.Errorf("%s: refused: %v", test.name, err)
		case test.reason != "" && (err == nil || err.(Refusal).Reason != test.reason):
			t.Errorf("%s: got %v, want %q", test.name, err, test.reason)
		}
	}
	if !Guarded(sdcp.CommandMoveAxis) || Guarded(sdcp.CommandStopPrint) {
		t.Fatal("Guarded is wrong")
	}
}

// checkInvariants holds what must be true after every observation, whatever
// the printer sent.
func checkInvariants(run *run, status sdcp.Status) error {
	if run.state.Phase != PhaseOf(status) {
		return fmt.Errorf("phase %s is not the status's %s", run.state.Phase, PhaseOf(status))
	}
	open := run.count(EventJobStarted) - run.count(EventJobEnded)
	if open != 0 && open != 1 {
		return fmt.Errorf("%d jobs are open", open)
	}
	if (open == 1) != run.state.Job.Active() {
		return fmt.Errorf("%d jobs open but the state's job active is %v", open, run.state.Job.Active())
	}
	if run.state.Job.Active() && run.state.Job.TaskID != status.Print.TaskID {
		return fmt.Errorf("active job %q is not the status's task %q", run.state.Job.TaskID, status.Print.TaskID)
	}
	if run.state.Job.Active() && run.state.Phase.Ended() {
		return fmt.Errorf("a job is active in %s", run.state.Phase)
	}
	return nil
}

func arbitraryStatus(random *rand.Rand) sdcp.Status {
	status := sdcp.Status{
		MachineStates: []sdcp.MachineState{sdcp.MachineState(random.Intn(14))},
		Print: sdcp.PrintInfo{
			Status:       sdcp.PrintStatus(random.Intn(28)),
			TaskID:       []string{"", "a", "b", "c"}[random.Intn(4)],
			CurrentLayer: random.Intn(5),
			ErrorNumber:  []int{0, 0, 0, 0, 0, 0, 0, 3}[random.Intn(8)],
		},
	}
	if random.Intn(20) == 0 {
		status.MachineStates = nil
	}
	return status
}

// One seed is one history: a simulated printer driven by random commands,
// with disconnects and statuses no printer should send mixed in. A failure
// prints its seed; `-run 'TestRandomHistories/seed-N'` replays it.
func TestRandomHistories(t *testing.T) {
	commands := []sdcp.Command{sdcp.CommandStartPrint, sdcp.CommandPausePrint, sdcp.CommandResumePrint, sdcp.CommandStopPrint}
	for seed := int64(0); seed < 300; seed++ {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			random := rand.New(rand.NewSource(seed))
			model := simulation.New(map[string]int{"small.gcode": 2, "large.gcode": 40})
			if seed%2 == 0 {
				model.Inject(simulation.FaultPreheatedAfterLastLayer)
			}
			if seed%7 == 0 {
				model.Inject(simulation.FaultHangAfterStart)
			}
			run := &run{now: epoch}
			for step := 0; step < 400; step++ {
				var status sdcp.Status
				switch choice := random.Intn(100); {
				case choice < 60:
					model.Tick()
					status = model.Status()
				case choice < 85:
					model.Send(commands[random.Intn(len(commands))], []string{"small.gcode", "large.gcode", "missing.gcode"}[random.Intn(3)])
					status = model.Status()
				case choice < 90:
					run.state, _ = Disconnect(run.state, run.now)
					continue
				default:
					status = arbitraryStatus(random)
				}
				run.observe(status)
				if err := checkInvariants(run, status); err != nil {
					t.Fatalf("step %d: %v", step, err)
				}
			}
		})
	}
}

func TestTheSimulatedPrinterAloneNeverSurprises(t *testing.T) {
	commands := []sdcp.Command{sdcp.CommandStartPrint, sdcp.CommandPausePrint, sdcp.CommandResumePrint, sdcp.CommandStopPrint}
	for seed := int64(0); seed < 100; seed++ {
		random := rand.New(rand.NewSource(seed))
		model := simulation.New(map[string]int{"small.gcode": 2, "large.gcode": 40})
		run := &run{now: epoch}
		for step := 0; step < 400; step++ {
			if random.Intn(4) == 0 {
				model.Send(commands[random.Intn(len(commands))], []string{"small.gcode", "large.gcode"}[random.Intn(2)])
			} else {
				model.Tick()
			}
			run.observe(model.Status())
		}
		if run.count(EventUnexpectedTransition) != 0 {
			for _, event := range run.events {
				if event.Kind == EventUnexpectedTransition {
					t.Fatalf("seed %d: %s to %s", seed, event.From, event.To)
				}
			}
		}
	}
}

func FuzzObserve(f *testing.F) {
	f.Add(int64(1), uint16(50))
	f.Fuzz(func(t *testing.T, seed int64, steps uint16) {
		random := rand.New(rand.NewSource(seed))
		run := &run{now: epoch}
		for step := 0; step < int(steps%500); step++ {
			status := arbitraryStatus(random)
			run.observe(status)
			if err := checkInvariants(run, status); err != nil {
				t.Fatalf("seed %d step %d: %v", seed, step, err)
			}
		}
	})
}

func TestAStartIsRetriedOnlyForFileNotFoundAndOnlyOnce(t *testing.T) {
	cases := []struct {
		acknowledgement sdcp.Acknowledgement
		attempt         int
		want            bool
	}{{2, 1, true}, {2, 2, false}, {1, 1, false}, {3, 1, false}, {0, 1, false}}
	for _, test := range cases {
		if got := ShouldRetryStart(test.acknowledgement, test.attempt); got != test.want {
			t.Errorf("acknowledgement %d on attempt %d: retry is %v", test.acknowledgement, test.attempt, got)
		}
	}
}

func TestAStartHasWorkedOnlyWhenTheJobIsSeenAtWork(t *testing.T) {
	state := func(phase Phase, printStatus sdcp.PrintStatus, nozzleTarget float64) State {
		state := State{Connected: true, Phase: phase}
		state.Status.Print.Status, state.Status.NozzleTarget = printStatus, nozzleTarget
		return state
	}
	idle := state(PhaseIdle, sdcp.PrintIdle, 0)
	disconnected := state(PhasePrinting, sdcp.PrintPrinting, 0)
	disconnected.Connected = false
	cases := []struct {
		name        string
		before, now State
		want        bool
	}{
		{"the job is checking its file", idle, state(PhasePreparing, sdcp.PrintFileChecking, 0), true},
		{"the job has heated and has no task yet, as on 2026-12-12", idle, state(PhasePreparing, sdcp.PrintPreheated, 140), true},
		{"the job is printing", idle, state(PhasePrinting, sdcp.PrintPrinting, 210), true},
		{"the job is loading filament", idle, state(PhaseFeeding, sdcp.PrintFeeding, 0), true},
		{"the machine reads printing with no job status and no heat, as on 2026-12-09", idle, state(PhasePreparing, sdcp.PrintIdle, 0), false},
		{"the machine reads printing and a heater came on", idle, state(PhasePreparing, sdcp.PrintIdle, 140), true},
		{"a heater that was on before the start proves nothing", state(PhaseIdle, sdcp.PrintIdle, 140), state(PhasePreparing, sdcp.PrintIdle, 140), false},
		{"the printer is still idle", idle, idle, false},
		{"the last print's end is still shown", state(PhaseComplete, sdcp.PrintComplete, 0), state(PhaseComplete, sdcp.PrintComplete, 0), false},
		{"the start failed", idle, state(PhaseFailed, sdcp.PrintError, 0), false},
		{"a state that is no longer current", idle, disconnected, false},
	}
	for _, test := range cases {
		if got := HasStarted(test.before, test.now); got != test.want {
			t.Errorf("%s: started is %v", test.name, got)
		}
	}
}

func TestAJobWhoseTaskGoesWithItsLastStatusEndsAsThatStatusSays(t *testing.T) {
	printing := sdcp.Status{MachineStates: []sdcp.MachineState{sdcp.MachinePrinting}}
	printing.Print = sdcp.PrintInfo{Status: sdcp.PrintPrinting, TaskID: "task-1", Filename: "part.gcode", CurrentLayer: 125, TotalLayers: 227}
	stopped := sdcp.Status{MachineStates: []sdcp.MachineState{sdcp.MachineIdle}}
	stopped.Print = sdcp.PrintInfo{Status: sdcp.PrintStopped}
	gone := sdcp.Status{MachineStates: []sdcp.MachineState{sdcp.MachineIdle}}

	state, _ := Observe(State{}, epoch, printing)
	ended, events := Observe(state, epoch.Add(time.Second), stopped)
	if ended.Job.Outcome != OutcomeStopped || ended.Job.CurrentLayer != 125 || events[len(events)-1].Kind != EventJobEnded {
		t.Fatalf("a stop with no task gave %+v %+v", ended.Job, events)
	}
	lost, _ := Observe(state, epoch.Add(time.Second), gone)
	if lost.Job.Outcome != OutcomeLost {
		t.Fatalf("a job that vanished gave %+v", lost.Job)
	}
}

func TestPreheatedIsPreparationBeforeTheFirstLayerAndPrintingAfterTheLast(t *testing.T) {
	preheated := func(currentLayer, totalLayers int) sdcp.Status {
		status := printStatus(sdcp.PrintPreheated, "a")
		status.Print.CurrentLayer, status.Print.TotalLayers = currentLayer, totalLayers
		return status
	}
	cases := []struct {
		name   string
		status sdcp.Status
		want   Phase
	}{
		{"before the task is named", preheated(0, 0), PhasePreparing},
		{"before the first layer", preheated(0, 21), PhasePreparing},
		{"after the last layer, as on 2026-12-14", preheated(21, 21), PhasePrinting},
	}
	for _, test := range cases {
		if got := PhaseOf(test.status); got != test.want {
			t.Errorf("%s: got %s, want %s", test.name, got, test.want)
		}
	}
}

func TestAPrintThatReportsPreheatedAfterItsLastLayerEndsWithoutSurprise(t *testing.T) {
	model := simulation.New(map[string]int{"part.gcode": 3})
	model.Inject(simulation.FaultPreheatedAfterLastLayer)
	run := &run{now: epoch}
	run.observe(model.Status())
	model.Send(sdcp.CommandStartPrint, "part.gcode")
	sawPreheatedAsPrinting := false
	for step := 0; step < 20 && !run.state.Phase.Ended(); step++ {
		run.observe(model.Status())
		if model.Status().Print.Status == sdcp.PrintPreheated && run.state.Phase == PhasePrinting {
			sawPreheatedAsPrinting = true
		}
		model.Tick()
	}
	run.observe(model.Status())
	if !sawPreheatedAsPrinting || run.state.Job.Outcome != OutcomeComplete || run.count(EventUnexpectedTransition) != 0 {
		t.Fatalf("saw preheated as printing: %v, job %+v, events %+v", sawPreheatedAsPrinting, run.state.Job, run.events)
	}
}

func TestTheMachineStoppedAfterAFileTransferIsNotUnexpected(t *testing.T) {
	machine := func(state sdcp.MachineState) sdcp.Status {
		return sdcp.Status{MachineStates: []sdcp.MachineState{state}}
	}
	run := &run{now: epoch}
	for _, state := range []sdcp.MachineState{sdcp.MachineIdle, sdcp.MachineFileTransfer, sdcp.MachineStopped, sdcp.MachineIdle} {
		run.observe(machine(state))
	}
	if run.count(EventUnexpectedTransition) != 0 || run.state.Phase != PhaseIdle || run.state.Job.Exists() {
		t.Fatalf("got %s, %+v", run.state.Phase, run.events)
	}
}

func TestTransitionsSeenOnThePrinterAreExpected(t *testing.T) {
	cases := []struct {
		name     string
		from, to Phase
	}{
		{"the machine stopped after a file transfer", PhaseBusy, PhaseStopped},
		{"a finished print dismissed on the screen", PhaseComplete, PhaseStopping},
		{"the stop that follows the dismissal", PhaseStopping, PhaseStopped},
		{"the printer idle again", PhaseStopped, PhaseIdle},
	}
	for _, test := range cases {
		if !Expected(test.from, test.to) {
			t.Errorf("%s: %s to %s is not expected", test.name, test.from, test.to)
		}
	}
	if Expected(PhaseComplete, PhasePrinting) {
		t.Error("complete to printing is expected: a print begins by preparing")
	}
}
