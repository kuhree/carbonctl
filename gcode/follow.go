package gcode

import (
	"context"
	"sync"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/service"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

// startedJobsMaximum is how many started jobs may wait for their file to be
// kept; a printer starts one job at a time, minutes apart.
const startedJobsMaximum = 4

// Follow says which file to keep after one update. A job's filename can come
// after its start (simulation.FaultLateTask), so the task that waits for it is
// carried from one update to the next.
func Follow(waiting string, records []store.Record, job printer.Job) (next, filename string) {
	for _, record := range records {
		if record.Event.Kind != printer.EventJobStarted || record.Event.Job == nil {
			continue
		}
		if record.Event.Job.Filename != "" {
			waiting, filename = "", record.Event.Job.Filename
		} else {
			waiting = record.Event.Job.TaskID
		}
	}
	if waiting == "" || job.TaskID != waiting {
		return "", filename
	}
	if job.Filename == "" {
		return waiting, filename
	}
	return "", job.Filename
}

// Updates is where the started jobs are seen: the service.
type Updates interface {
	Subscribe() (<-chan service.Update, func())
}

// FollowJobs subscribes at once and returns the loop that keeps the file of
// the latest job once idle, until the context ends.
func (library *Library) FollowJobs(source Updates) func(ctx context.Context) {
	updates, cancel := source.Subscribe()
	return func(ctx context.Context) {
		started := make(chan string, startedJobsMaximum)
		var worker sync.WaitGroup
		worker.Go(func() { library.keepStarted(ctx, started) })
		defer worker.Wait()
		defer close(started)
		defer func() { cancel() }()
		waiting, pending := "", ""
		for {
			select {
			case <-ctx.Done():
				return
			case update, subscribed := <-updates:
				if !subscribed {
					updates, cancel = source.Subscribe()
					continue
				}
				var filename string
				waiting, filename = Follow(waiting, update.Records, update.State.Job)
				if filename != "" {
					pending = filename
				}
				if pending == "" || !canRead(update.State, library.config.Now()) {
					continue
				}
				select {
				case started <- pending:
					pending = ""
				default:
					library.config.Logger.WarnContext(ctx, "a started job's file is not kept: too many are waiting", "file", pending)
				}
			}
		}
	}
}

func (library *Library) keepStarted(ctx context.Context, started <-chan string) {
	for filename := range started {
		if ctx.Err() != nil {
			continue
		}
		content, err := library.Get(ctx, filename, noTime)
		if err != nil {
			library.config.Logger.WarnContext(ctx, "a started job's file was not kept", "file", filename, "error", err)
			continue
		}
		_ = content.Close()
	}
}
