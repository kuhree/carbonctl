// Package printer is what carbonctl knows about the printer: its phase, its
// job and the events between two observations, all derived from the
// printer's own messages. It does no input or output and reads no clock.
package printer

import "git.kuhree.com/kuhree.com/carbonctl/sdcp"

// Phase is the one thing the printer is doing, named for a person.
type Phase string

const (
	PhaseUnknown   Phase = "unknown"
	PhaseIdle      Phase = "idle"
	PhaseBusy      Phase = "busy"
	PhasePreparing Phase = "preparing"
	PhasePrinting  Phase = "printing"
	PhaseFeeding   Phase = "feeding"
	PhasePausing   Phase = "pausing"
	PhasePaused    Phase = "paused"
	PhaseResuming  Phase = "resuming"
	PhaseStopping  Phase = "stopping"
	PhaseStopped   Phase = "stopped"
	PhaseComplete  Phase = "complete"
	PhaseFailed    Phase = "failed"
)

var Phases = []Phase{
	PhaseUnknown, PhaseIdle, PhaseBusy, PhasePreparing, PhasePrinting, PhaseFeeding, PhasePausing,
	PhasePaused, PhaseResuming, PhaseStopping, PhaseStopped, PhaseComplete, PhaseFailed,
}

var phaseOfPrintStatus = map[sdcp.PrintStatus]Phase{
	sdcp.PrintHoming:           PhasePreparing,
	sdcp.PrintFileChecking:     PhasePreparing,
	sdcp.PrintChecking:         PhasePreparing,
	sdcp.PrintLeveling:         PhasePreparing,
	sdcp.PrintPreheating:       PhasePreparing,
	sdcp.PrintResonanceTesting: PhasePreparing,
	sdcp.PrintStarted:          PhasePreparing,
	sdcp.PrintLeveled:          PhasePreparing,
	sdcp.PrintPreheated:        PhasePreparing,
	sdcp.PrintHomed:            PhasePreparing,
	sdcp.PrintResonanceTested:  PhasePreparing,
	sdcp.PrintPrinting:         PhasePrinting,
	sdcp.PrintFeeding:          PhaseFeeding,
	sdcp.PrintUnloading:        PhaseFeeding,
	sdcp.PrintUnloadPaused:     PhaseFeeding,
	sdcp.PrintPausing:          PhasePausing,
	sdcp.PrintPaused:           PhasePaused,
	sdcp.PrintResuming:         PhaseResuming,
	sdcp.PrintStopping:         PhaseStopping,
	sdcp.PrintStopped:          PhaseStopped,
	sdcp.PrintComplete:         PhaseComplete,
	sdcp.PrintError:            PhaseFailed,
	sdcp.PrintUnloadFailed:     PhaseFailed,
}

// PhaseOf reads one status. A print error wins over everything; then the
// print's own status; and when the print is idle, the machine's state.
//
// After its last layer the printer reports "preheated" until it reports
// "complete" (seen for 96 seconds on 2026-12-14): with every layer done that
// status is the end of the print, not preparation.
func PhaseOf(status sdcp.Status) Phase {
	if status.Print.ErrorNumber != 0 {
		return PhaseFailed
	}
	if status.Print.Status == sdcp.PrintPreheated && hasPrintedEveryLayer(status.Print) {
		return PhasePrinting
	}
	if status.Print.Status != sdcp.PrintIdle {
		if phase, ok := phaseOfPrintStatus[status.Print.Status]; ok {
			return phase
		}
		return PhaseUnknown
	}
	if len(status.MachineStates) == 0 {
		return PhaseUnknown
	}
	switch status.MachineStates[0] {
	case sdcp.MachineIdle:
		return PhaseIdle
	case sdcp.MachinePrinting:
		return PhasePreparing
	case sdcp.MachineStopping:
		return PhaseStopping
	case sdcp.MachineStopped:
		return PhaseStopped
	case sdcp.MachineFeeding:
		return PhaseFeeding
	case sdcp.MachineFileTransfer, sdcp.MachineCalibrating, sdcp.MachineTesting, sdcp.MachineLeveling,
		sdcp.MachineInputShaping, sdcp.MachineHoming, sdcp.MachineTuning, sdcp.MachineRecovering:
		return PhaseBusy
	default:
		return PhaseUnknown
	}
}

// expectedNext is the phases each phase is expected to lead to. The printer
// is the truth: a change outside this table is followed and reported as
// unexpected, never refused. The unknown phase is expected from and to all.
//
// Busy leads to stopped because the printer reports its machine as stopped
// for under a second after a file transfer (seen on 2026-12-14).
//
// Complete leads to stopping and stopped because the printer reports a stop
// when a finished print is dismissed on its screen (seen on 2026-12-14, six
// minutes after the print ended).
var expectedNext = map[Phase][]Phase{
	PhaseIdle:      {PhaseBusy, PhasePreparing, PhasePrinting, PhaseFeeding},
	PhaseBusy:      {PhaseIdle, PhasePreparing, PhaseFeeding, PhaseStopped, PhaseFailed},
	PhasePreparing: {PhaseIdle, PhasePrinting, PhaseFeeding, PhasePausing, PhasePaused, PhaseStopping, PhaseStopped, PhaseFailed},
	PhasePrinting:  {PhaseFeeding, PhasePausing, PhasePaused, PhaseStopping, PhaseStopped, PhaseComplete, PhaseFailed},
	PhaseFeeding:   {PhaseIdle, PhasePreparing, PhasePrinting, PhasePaused, PhaseStopping, PhaseFailed},
	PhasePausing:   {PhasePaused, PhaseStopping, PhaseFailed},
	PhasePaused:    {PhaseResuming, PhasePreparing, PhasePrinting, PhaseFeeding, PhaseStopping, PhaseStopped, PhaseFailed},
	PhaseResuming:  {PhasePreparing, PhasePrinting, PhasePaused, PhaseStopping, PhaseFailed},
	PhaseStopping:  {PhaseStopped, PhaseIdle, PhaseFailed},
	PhaseStopped:   {PhaseIdle, PhaseBusy, PhasePreparing, PhaseFeeding},
	PhaseComplete:  {PhaseIdle, PhaseBusy, PhasePreparing, PhaseFeeding, PhaseStopping, PhaseStopped},
	PhaseFailed:    {PhaseIdle, PhaseBusy, PhasePreparing, PhasePaused, PhaseStopping, PhaseStopped},
}

func hasPrintedEveryLayer(print sdcp.PrintInfo) bool {
	return print.TotalLayers > 0 && print.CurrentLayer >= print.TotalLayers
}

func Expected(from, to Phase) bool {
	if from == to || from == PhaseUnknown || to == PhaseUnknown {
		return true
	}
	for _, phase := range expectedNext[from] {
		if phase == to {
			return true
		}
	}
	return false
}

// Underway says the phase is one of a job that has not ended.
func (phase Phase) Underway() bool {
	for _, underway := range jobUnderway {
		if phase == underway {
			return true
		}
	}
	return phase == PhaseStopping
}

// Ended says the phase is one a job does not leave: its print is over.
func (phase Phase) Ended() bool {
	return phase == PhaseStopped || phase == PhaseComplete || phase == PhaseFailed
}
