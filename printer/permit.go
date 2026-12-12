package printer

import (
	"fmt"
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
	return fmt.Sprintf("%s is not permitted: %s", refusal.Command.Name(), refusal.Reason)
}

var jobUnderway = []Phase{PhasePreparing, PhasePrinting, PhaseFeeding, PhasePausing, PhasePaused, PhaseResuming}

// forbiddenPhases holds the only commands carbonctl refuses, each with the
// phases in which it would wreck a print: moving the toolhead under a job,
// and starting a second job over one. Every other command goes to the
// printer, which answers for itself.
var forbiddenPhases = map[sdcp.Command][]Phase{
	sdcp.CommandMoveAxis:   jobUnderway,
	sdcp.CommandHomeAxis:   jobUnderway,
	sdcp.CommandStartPrint: jobUnderway,
}

func Guarded(command sdcp.Command) bool {
	_, guarded := forbiddenPhases[command]
	return guarded
}

// Permit says whether the command may be sent now. It returns nil or a
// Refusal whose reason a person can act on. A guarded command needs a
// current status to be judged; an unguarded one needs nothing.
func Permit(state State, now time.Time, command sdcp.Command) error {
	forbidden, guarded := forbiddenPhases[command]
	if !guarded {
		return nil
	}
	if !state.Connected {
		return Refusal{command, "the printer is not connected, so its phase is not known"}
	}
	if age := now.Sub(state.ObservedAt); age > StatusMaximumAge {
		return Refusal{command, fmt.Sprintf("the last status is %s old", age.Round(time.Second))}
	}
	for _, phase := range forbidden {
		if phase == state.Phase {
			return Refusal{command, fmt.Sprintf("the printer is %s", state.Phase)}
		}
	}
	return nil
}
