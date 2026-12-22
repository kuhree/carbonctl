package printer

import (
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

const (
	// StartConfirmationTimeout is how long an accepted start may take to
	// show at work. The printer has accepted a start and never loaded it
	// (seen on 2026-12-09), so acceptance alone is not a started print.
	StartConfirmationTimeout = 60 * time.Second
)

// PreparationStalled needs repeated observations, not time since the last
// message. Even a stop on the screen left this status unchanged on 2026-12-22.
func (state State) PreparationStalled() bool {
	return state.Connected && !state.QuietSince.IsZero() && state.ObservedAt.Sub(state.QuietSince) >= StartConfirmationTimeout
}

// HasStarted says whether the state shows a start at work: the job's own
// status (checking, homing, leveling, heating, printing), or a heater the
// start turned on. Neither the machine's state nor a task tells: a start
// that hung read "printing" with no job status and no heater target (seen
// on 2026-12-09), and a good start showed its job status for 50 seconds
// before its task and filename (seen on 2026-12-12).
func HasStarted(before, now State) bool {
	if !now.Connected {
		return false
	}
	if now.Status.Print.Status != sdcp.PrintIdle {
		return now.Phase == PhasePreparing || now.Phase == PhasePrinting || now.Phase == PhaseFeeding
	}
	wasHeating := before.Status.NozzleTarget > 0 || before.Status.BedTarget > 0
	isHeating := now.Status.NozzleTarget > 0 || now.Status.BedTarget > 0
	return now.Phase == PhasePreparing && isHeating && !wasHeating
}
