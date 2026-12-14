// Package store keeps the printer's events. A Store is an append-only log:
// records get a sequence number as they are written and are never changed.
// What else carbonctl knows about the past (its jobs) is derived from them.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
)

var ErrClosed = errors.New("store: the store is closed")

// QueryMaximum is the most records one query returns.
const QueryMaximum = 1000

type Record struct {
	Sequence int64         `json:"sequence"`
	Event    printer.Event `json:"event"`
}

// Query selects records with a sequence above After, optionally of one task,
// oldest first, at most Limit of them (QueryMaximum when zero or above it).
// With Newest set, it is the last Limit that match, still oldest first.
type Query struct {
	After  int64
	TaskID string
	Limit  int
	Newest bool
}

type Store interface {
	Append(ctx context.Context, events []printer.Event) ([]Record, error)
	Records(ctx context.Context, query Query) ([]Record, error)
	Close() error
}

// Select applies a query to records in sequence order.
func Select(records []Record, query Query) []Record {
	limit := query.Limit
	if limit <= 0 || limit > QueryMaximum {
		limit = QueryMaximum
	}
	selected := []Record{}
	for _, record := range records {
		if record.Sequence <= query.After {
			continue
		}
		if query.TaskID != "" && (record.Event.Job == nil || record.Event.Job.TaskID != query.TaskID) {
			continue
		}
		selected = append(selected, record)
	}
	if len(selected) <= limit {
		return selected
	}
	if query.Newest {
		return selected[len(selected)-limit:]
	}
	return selected[:limit]
}

// Jobs is every job the records tell of, as each last stood, oldest first.
func Jobs(records []Record) []printer.Job {
	position := map[string]int{}
	jobs := []printer.Job{}
	for _, record := range records {
		job := record.Event.Job
		if job == nil {
			continue
		}
		if index, seen := position[job.TaskID]; seen {
			jobs[index] = *job
			continue
		}
		position[job.TaskID] = len(jobs)
		jobs = append(jobs, *job)
	}
	return jobs
}

// WithLiveJob is the jobs with the one still underway as it stands now. The
// records hold a job as of its last event, and a job has no event between
// two layers, so its progress there is as old as its layer.
func WithLiveJob(jobs []printer.Job, live printer.Job) []printer.Job {
	if !live.Active() {
		return jobs
	}
	current := make([]printer.Job, len(jobs))
	copy(current, jobs)
	for index, job := range current {
		if job.TaskID == live.TaskID && job.Active() {
			current[index] = live
		}
	}
	return current
}

// EncodeLine writes a record as one line of JSON, without the line's end.
func EncodeLine(record Record) ([]byte, error) {
	return json.Marshal(record)
}

// DecodeLine reads a line EncodeLine wrote.
func DecodeLine(line []byte) (Record, error) {
	var record Record
	if err := json.Unmarshal(line, &record); err != nil {
		return Record{}, err
	}
	if record.Sequence <= 0 || record.Event.Kind == "" {
		return Record{}, errors.New("store: the line is not a record")
	}
	return record, nil
}

func number(events []printer.Event, last int64) []Record {
	records := make([]Record, len(events))
	for index, event := range events {
		event.At = event.At.UTC().Round(0).Truncate(time.Microsecond)
		records[index] = Record{Sequence: last + int64(index) + 1, Event: event}
	}
	return records
}
