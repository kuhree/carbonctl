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
	TaskID       string    `json:"task_id"`
	Filename     string    `json:"filename"`
	StartedAt    time.Time `json:"started_at"`
	EndedAt      time.Time `json:"ended_at,omitzero"`
	Outcome      Outcome   `json:"outcome,omitempty"`
	CurrentLayer int       `json:"current_layer"`
	TotalLayers  int       `json:"total_layers"`
	Progress     float64   `json:"progress_percent"`
}

func (job Job) Exists() bool { return job.TaskID != "" }
func (job Job) Active() bool { return job.Exists() && job.Outcome == OutcomeNone }

// State is the printer as of its last observation.
type State struct {
	Connected        bool
	ObservedAt       time.Time
	QuietSince       time.Time
	StartingFilename string
	// HeldNote, RestartNeeded and StopNote are carbonctl's own knowledge, not
	// the printer's status; Observe leaves them empty.
	HeldNote string
	// HomePending: a Home carbonctl sent has not ended. HomeNote says what
	// that means for the next request.
	HomePending   bool
	HomeNote      string
	RestartNeeded bool
	StopNote      string
	Phase         Phase
	Status        sdcp.Status
	Job           Job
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

// Event is one thing that changed. From and To are set for a phase change;
// Job is the job as it stood after a job event.
type Event struct {
	Kind EventKind `json:"kind"`
	At   time.Time `json:"at"`
	From Phase     `json:"from,omitempty"`
	To   Phase     `json:"to,omitempty"`
	Job  *Job      `json:"job,omitempty"`
}

func jobEvent(kind EventKind, at time.Time, job Job) Event {
	return Event{Kind: kind, At: at, Job: &job}
}

// JobFrom is the job a history of events ends with: what Observe needs to
// carry on after a restart without starting the same job twice.
func JobFrom(events []Event) Job {
	for index := len(events) - 1; index >= 0; index-- {
		if events[index].Job != nil {
			return *events[index].Job
		}
	}
	return Job{}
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
	if next.Phase == PhasePreparing && status.Print.Status == sdcp.PrintIdle && status.NozzleTarget == 0 && status.BedTarget == 0 {
		next.QuietSince = at
		if previous.Connected && !previous.QuietSince.IsZero() && previous.Status.Position == status.Position {
			next.QuietSince = previous.QuietSince
		}
	}
	next.Job, events = observeJob(next.Job, next.Phase, at, status.Print, events)
	if previous.Connected && next.Phase.Underway() && (!next.Job.Active() || next.Job.Filename == "") {
		next.StartingFilename = previous.StartingFilename
	}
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
		// The printer drops the task from the very status that says the
		// job stopped (seen 2026-12-12), so an ended phase with no task is
		// that job's end, seen.
		outcome := OutcomeLost
		if print.TaskID == "" && phase.Ended() {
			outcome = outcomeOf(phase)
		}
		job, events = endJob(job, outcome, at, events)
	}
	if print.TaskID == "" {
		return job, events
	}
	started := print.TaskID != job.TaskID
	if started {
		job = Job{TaskID: print.TaskID, StartedAt: at}
	}
	if !job.Active() {
		return job, events
	}
	layerChanged := print.CurrentLayer > job.CurrentLayer
	job.Filename = print.Filename
	job.CurrentLayer = print.CurrentLayer
	job.TotalLayers = print.TotalLayers
	job.Progress = print.Progress
	if started {
		events = append(events, jobEvent(EventJobStarted, at, job))
	}
	if layerChanged {
		events = append(events, jobEvent(EventLayerChanged, at, job))
	}
	if phase.Ended() {
		job, events = endJob(job, outcomeOf(phase), at, events)
	}
	return job, events
}

func endJob(job Job, outcome Outcome, at time.Time, events []Event) (Job, []Event) {
	job.Outcome = outcome
	job.EndedAt = at
	return job, append(events, jobEvent(EventJobEnded, at, job))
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
