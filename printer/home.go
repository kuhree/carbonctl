package printer

import (
	"fmt"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// A Home heats the nozzle to 140 °C before it moves. On 2026-12-22 the nozzle
// was turned off while it heated; the Home never moved and the next start
// waited behind it. That the unfinished Home blocks the printer's queue is
// likely, not proven. The printer does not report a Home's end, so it is read
// from what the status shows.
const (
	HomeNozzleTarget = 140.0
	// homeHeatTolerance is how close the printer's heat wait has to be.
	homeHeatTolerance = 2.0
	// HomeQuiet is how long the head must rest after a Home heated or moved.
	HomeQuiet = 30 * time.Second
	// HomeTimeLimit is how long a Home may take; an estimate.
	HomeTimeLimit = 3 * time.Minute
	// restartOffline is the shortest absence read as a restart: one took 51 s
	// on 2026-12-22, and a 2 s drop that day restarted nothing.
	restartOffline = 30 * time.Second
)

// Home is a Home carbonctl sent and has not seen end.
type Home struct {
	StartedAt time.Time     `json:"started_at"`
	Position  sdcp.Position `json:"position"`
	// PassedHeat: the nozzle got near 140 °C or the head moved.
	PassedHeat bool      `json:"passed_heat"`
	ActiveAt   time.Time `json:"active_at"`
	// Held is the lower nozzle target waiting for the Home to end.
	Held *float64 `json:"held_nozzle_target,omitempty"`
}

func (home Home) Observe(at time.Time, status sdcp.Status) Home {
	if status.Position != home.Position {
		home.Position, home.PassedHeat, home.ActiveAt = status.Position, true, at
	}
	if !home.PassedHeat && status.NozzleTemperature >= HomeNozzleTarget-homeHeatTolerance {
		home.PassedHeat, home.ActiveAt = true, at
	}
	return home
}

// Ended says whether a held request may be sent now, and whether the Home
// stalled: out of time without ever getting past its heating.
func (home Home) Ended(now time.Time) (ended, stalled bool) {
	if home.PassedHeat && now.Sub(home.ActiveAt) >= HomeQuiet {
		return true, false
	}
	overdue := now.Sub(home.StartedAt) >= HomeTimeLimit
	return overdue, overdue && !home.PassedHeat
}

// Restarted says whether an absence this long was the printer restarting.
func Restarted(offlineSince, now time.Time) bool {
	return !offlineSince.IsZero() && now.Sub(offlineSince) >= restartOffline
}

// HeldNote is what the caller of a held nozzle request is told.
func HeldNote(target float64) string {
	if target == 0 {
		return "Homing needs 140 °C; turning off when it finishes"
	}
	return fmt.Sprintf("Homing needs 140 °C; lowering to %.0f °C when it finishes", target)
}

const RestartReason = "a Home did not finish within 3 minutes; the printer needs a restart"

const (
	// levelingUsual is from start to the end of leveling: ten starts took
	// 7 min 10 s to 7 min 58 s.
	levelingUsual   = 7*time.Minute + 40*time.Second
	levelingMaximum = 9 * time.Minute
)

// StopNote describes a stop accepted while leveling. A zero start is one
// carbonctl did not send.
func StopNote(startedAt, now time.Time) string {
	left := levelingUsual - now.Sub(startedAt)
	switch {
	case startedAt.IsZero():
		return "Stopping after leveling. The printer stays hot and keeps moving until then."
	case now.Sub(startedAt) >= levelingMaximum:
		return "Stop has not taken effect; the printer may need a restart"
	case left <= 0:
		return "Stopping after leveling, any moment now"
	}
	minutes := int((left + time.Minute - 1) / time.Minute)
	return fmt.Sprintf("Stopping after leveling, about %d min left", minutes)
}
