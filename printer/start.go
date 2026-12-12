package printer

import (
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

const (
	// StartAttemptsMaximum is how often a start is sent when the printer
	// answers "file not found". After a finished print the first start has
	// been refused that way and the same command sent again has worked
	// (seen twice on 2026-12-05).
	StartAttemptsMaximum = 2
	// StartConfirmationTimeout is how long an accepted start may take to
	// show at work. The printer has accepted a start and never loaded it
	// (seen on 2026-12-09), so acceptance alone is not a started print.
	StartConfirmationTimeout = 60 * time.Second
)

const startFileNotFound sdcp.Acknowledgement = 2

// ShouldRetryStart says whether a refused start is worth sending again.
func ShouldRetryStart(acknowledgement sdcp.Acknowledgement, attempt int) bool {
	return acknowledgement == startFileNotFound && attempt < StartAttemptsMaximum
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
