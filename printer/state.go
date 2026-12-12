package printer

import (
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

type Outcome string

const (
	OutcomeNone     Outcome = ""
	OutcomeComplete Outcome = "complete"
	OutcomeStopped  Outcome = "stopped"
	OutcomeFailed   Outcome = "failed"
	// OutcomeLost is a job whose end was not seen: the printer moved on to
	// another task, or to none, while carbonctl was not looking.
	OutcomeLost Outcome = "lost"
)

// Job is one print, from the first status that names its task to its end.
type Job struct {
	TaskID       string
	Filename     string
	StartedAt    time.Time
	EndedAt      time.Time
	Outcome      Outcome
	CurrentLayer int
	TotalLayers  int
	Progress     float64
}

func (job Job) Exists() bool { return job.TaskID != "" }
func (job Job) Active() bool { return job.Exists() && job.Outcome == OutcomeNone }

// State is the printer as of its last observation.
type State struct {
	Connected  bool
	ObservedAt time.Time
	Phase      Phase
	Status     sdcp.Status
	Job        Job
}

type EventKind string

const (
	EventConnected            EventKind = "connected"
	EventDisconnected         EventKind = "disconnected"
	EventPhaseChanged         EventKind = "phase-changed"
	EventUnexpectedTransition EventKind = "unexpected-transition"
	EventJobStarted           EventKind = "job-started"
	EventLayerChanged         EventKind = "layer-changed"
	EventJobEnded             EventKind = "job-ended"
)

type Event struct {
	Kind    EventKind
	At      time.Time
	TaskID  string
	From    Phase
	To      Phase
	Layer   int
	Outcome Outcome
}

// Observe folds one status into the state and says what changed.
func Observe(previous State, at time.Time, status sdcp.Status) (State, []Event) {
	next := State{Connected: true, ObservedAt: at, Phase: PhaseOf(status), Status: status, Job: previous.Job}
	var events []Event
	if !previous.Connected {
		events = append(events, Event{Kind: EventConnected, At: at})
	}
	if next.Phase != previous.Phase {
		events = append(events, Event{Kind: EventPhaseChanged, At: at, From: previous.Phase, To: next.Phase})
		if previous.Connected && !Expected(previous.Phase, next.Phase) {
			events = append(events, Event{Kind: EventUnexpectedTransition, At: at, From: previous.Phase, To: next.Phase})
		}
	}
	next.Job, events = observeJob(next.Job, next.Phase, at, status.Print, events)
	return next, events
}

// Disconnect keeps the last status but marks it as no longer current.
func Disconnect(previous State, at time.Time) (State, []Event) {
	if !previous.Connected {
		return previous, nil
	}
	next := previous
	next.Connected = false
	return next, []Event{{Kind: EventDisconnected, At: at}}
}

func observeJob(job Job, phase Phase, at time.Time, print sdcp.PrintInfo, events []Event) (Job, []Event) {
	if job.Active() && print.TaskID != job.TaskID {
		job, events = endJob(job, OutcomeLost, at, events)
	}
	if print.TaskID == "" {
		return job, events
	}
	if print.TaskID != job.TaskID {
		job = Job{TaskID: print.TaskID, StartedAt: at}
		events = append(events, Event{Kind: EventJobStarted, At: at, TaskID: job.TaskID})
	}
	if !job.Active() {
		return job, events
	}
	if print.CurrentLayer > job.CurrentLayer {
		events = append(events, Event{Kind: EventLayerChanged, At: at, TaskID: job.TaskID, Layer: print.CurrentLayer})
	}
	job.Filename = print.Filename
	job.CurrentLayer = print.CurrentLayer
	job.TotalLayers = print.TotalLayers
	job.Progress = print.Progress
	if phase.Ended() {
		job, events = endJob(job, outcomeOf(phase), at, events)
	}
	return job, events
}

func endJob(job Job, outcome Outcome, at time.Time, events []Event) (Job, []Event) {
	job.Outcome = outcome
	job.EndedAt = at
	return job, append(events, Event{Kind: EventJobEnded, At: at, TaskID: job.TaskID, Outcome: outcome})
}

func outcomeOf(phase Phase) Outcome {
	switch phase {
	case PhaseComplete:
		return OutcomeComplete
	case PhaseStopped:
		return OutcomeStopped
	case PhaseFailed:
		return OutcomeFailed
	default:
		panic("printer: outcomeOf called for a phase that has not ended: " + string(phase))
	}
}
