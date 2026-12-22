package printer

import (
	"fmt"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// A Home heats the nozzle to 140 °C before it moves. One whose nozzle is turned
// off while it heats waits for good, and setting 140 again releases it with no
// restart (both seen 2026-12-22). That a print start waits behind such a Home
// is inferred, not tested. When a Home ends the printer turns its own nozzle
// off: a target falling from 140 to 0 is the end. The phase stays idle
// throughout.
const (
	HomeNozzleTarget = 140.0
	// homeHeatTolerance is how close the printer's heat wait has to be.
	homeHeatTolerance = 2.0
	// HomeQuiet is how long the head must rest after a Home heated or moved.
	HomeQuiet = 30 * time.Second
	// HomeTimeLimit is how long a Home may take, from when it was sent or
	// released; an estimate.
	HomeTimeLimit = 3 * time.Minute
	// homeReportDelay is how long a new Home may take to report its nozzle
	// target; it took 4 s on 2026-12-22.
	homeReportDelay = 10 * time.Second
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
	// NozzleTarget is the last one reported. Finished: the printer turned the
	// nozzle off after the Home got past its heating.
	NozzleTarget float64 `json:"nozzle_target"`
	Finished     bool    `json:"finished"`
	// Held is the lower nozzle target waiting for the Home to end.
	Held *float64 `json:"held_nozzle_target,omitempty"`
	// Stalled: out of time without getting past its heating. It is released by
	// setting 140 again, and only for a start or Home someone asked for, at
	// ReleasedAt.
	Stalled    bool      `json:"stalled,omitempty"`
	ReleasedAt time.Time `json:"released_at,omitzero"`
}

// HomeStep is what is due for a Home.
type HomeStep int

const (
	HomeWait HomeStep = iota
	HomeDone
	HomeStalled
	// HomeReleaseFailed: a released Home did not end in time.
	HomeReleaseFailed
)

func (home Home) Observe(at time.Time, status sdcp.Status) Home {
	if status.Position != home.Position {
		home.Position, home.PassedHeat, home.ActiveAt = status.Position, true, at
	}
	if !home.PassedHeat && status.NozzleTemperature >= HomeNozzleTarget-homeHeatTolerance {
		home.PassedHeat, home.ActiveAt = true, at
	}
	// A lower target from carbonctl is held, so this fall is the printer's or
	// its screen's.
	if home.PassedHeat && home.NozzleTarget == HomeNozzleTarget && status.NozzleTarget == 0 {
		home.Finished = true
	}
	home.NozzleTarget = status.NozzleTarget
	return home
}

// Next is what is due for the Home now.
func (home Home) Next(now time.Time) HomeStep {
	switch {
	case home.Finished || home.PassedHeat && now.Sub(home.ActiveAt) >= HomeQuiet:
		return HomeDone
	case !home.ReleasedAt.IsZero():
		if now.Sub(home.ReleasedAt) >= HomeTimeLimit {
			return HomeReleaseFailed
		}
	case home.Stalled || now.Sub(home.StartedAt) < HomeTimeLimit:
	case home.PassedHeat:
		return HomeDone
	default:
		return HomeStalled
	}
	return HomeWait
}

// NeedsRelease says whether a Home someone is waiting on has to be given its
// 140 °C again: it never got past heating and is no longer heating for it.
func (home Home) NeedsRelease(now time.Time) bool {
	if home.PassedHeat || !home.ReleasedAt.IsZero() {
		return false
	}
	return home.Stalled || home.NozzleTarget != HomeNozzleTarget && now.Sub(home.StartedAt) >= homeReportDelay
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

const (
	RestartReason = "a Home did not finish within 3 minutes of being released; the printer needs a restart"
	// FinishingNote shows while a request waits for an earlier Home.
	FinishingNote = "Finishing an earlier home first, about 1 min"
	StalledNote   = "A Home is stuck; the next start or Home finishes it first"
)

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
