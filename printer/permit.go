package printer

import (
	"fmt"
	"slices"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// StatusMaximumAge is how old the last status may be for a guarded command
// to be judged against it.
const StatusMaximumAge = 10 * time.Second

type Refusal struct {
	Command sdcp.Command
	Reason  string
}

func (refusal Refusal) Error() string {
	return fmt.Sprintf("%s refused: %s", refusal.Command.Name(), refusal.Reason)
}

var jobUnderway = []Phase{PhasePreparing, PhasePrinting, PhaseFeeding, PhasePausing, PhasePaused, PhaseResuming}

// Starting over an active job can wreck it. Resume only a paused job.
// Pause and stop must reach the machine even on stale or wedged status.
var allowed = map[sdcp.Command][]Phase{
	// A failed print may stay on the status; with no error number it is over.
	sdcp.CommandStartPrint:  {PhaseIdle, PhaseStopped, PhaseComplete, PhaseFailed},
	sdcp.CommandResumePrint: {PhasePaused},
}

var transitions = map[sdcp.Command][]Phase{
	sdcp.CommandPausePrint:  {PhasePausing, PhasePaused},
	sdcp.CommandResumePrint: {PhaseResuming, PhasePrinting},
	sdcp.CommandStopPrint:   {PhaseStopping, PhaseStopped},
}

func PrintCommand(command sdcp.Command) bool {
	return command == sdcp.CommandStartPrint || Control(command)
}
func Control(command sdcp.Command) bool { _, ok := transitions[command]; return ok }
func Changed(command sdcp.Command, state State) bool {
	return state.Connected && slices.Contains(transitions[command], state.Phase)
}

func Guarded(command sdcp.Command) bool {
	return command == sdcp.CommandStartPrint || command == sdcp.CommandResumePrint || command == sdcp.CommandMoveAxis || command == sdcp.CommandHomeAxis
}

// Permit says whether the command may be sent now. It returns nil or a
// Refusal whose reason a person can act on. A guarded command needs a
// current status to be judged; an unguarded one needs nothing.
func Permit(state State, now time.Time, command sdcp.Command) error {
	if !Guarded(command) {
		return nil
	}
	if !state.Connected {
		return Refusal{command, "the printer is not connected, wait for a fresh status"}
	}
	if age := now.Sub(state.ObservedAt); age > StatusMaximumAge {
		return Refusal{command, fmt.Sprintf("the last status is %s old; wait for a fresh status", age.Round(time.Second))}
	}
	if state.Status.Print.ErrorNumber != 0 && PrintCommand(command) {
		return Refusal{command, fmt.Sprintf("printer error %d; clear it on the printer", state.Status.Print.ErrorNumber)}
	}
	if state.RestartNeeded && command == sdcp.CommandStartPrint {
		return Refusal{command, RestartReason}
	}
	if state.PreparationStalled() && PrintCommand(command) {
		return Refusal{command, "the last start stalled with no heat, movement or print status for a minute; the printer needs a restart"}
	}
	if PrintCommand(command) && !slices.Contains(allowed[command], state.Phase) {
		next := "wait for idle and check the bed"
		if command == sdcp.CommandResumePrint {
			next = "only resume a paused job"
		}
		return Refusal{command, fmt.Sprintf("the printer is %s; %s", state.Phase, next)}
	}
	if !PrintCommand(command) && state.Phase.Underway() {
		return Refusal{command, fmt.Sprintf("the printer is %s", state.Phase)}
	}
	return nil
}
