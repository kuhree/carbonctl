package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/client"
	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

const (
	// watchReconnectDelay is how long watch waits before it opens the
	// stream again after losing it.
	watchReconnectDelay = 2 * time.Second
	// watchRecordsKept is how many events watch holds to show the last ones:
	// more than a tall window has rows. Layer changes are not held.
	watchRecordsKept    = 500
	problemMaximumBytes = 1 << 20
)

// applyEvent folds one event of the stream into the view.
func applyEvent(view watchView, event client.StreamEvent) (watchView, error) {
	switch event.Name {
	case "status":
		var status api.Status
		if err := json.Unmarshal([]byte(event.Data), &status); err != nil {
			return view, fmt.Errorf("the status event: %w", err)
		}
		view.Status = &status
		if status.Phase.Underway() && !jobUnderway(status) {
			view.Jobs = nil
		}
		if job := status.Job; job != nil && job.Exists() && (!status.Phase.Underway() || job.Active()) {
			jobs := view.Jobs
			if len(jobs) > 0 && jobs[len(jobs)-1].TaskID == job.TaskID {
				jobs = jobs[:len(jobs)-1]
			}
			view.Jobs = append(slices.Clone(jobs[max(0, len(jobs)+1-watchJobsKept):]), *job)
		}
	case "record":
		var record store.Record
		if err := json.Unmarshal([]byte(event.Data), &record); err != nil {
			return view, fmt.Errorf("the record event: %w", err)
		}
		view.Records = keepRecords(view.Records, record)
		view.LastSequence = record.Sequence
	}
	return view, nil
}

// keepRecords adds the records the page lists, and holds the last of them.
func keepRecords(kept []store.Record, records ...store.Record) []store.Record {
	for _, record := range records {
		if record.Event.Kind != printer.EventLayerChanged {
			kept = append(kept, record)
		}
	}
	return kept[max(0, len(kept)-watchRecordsKept):]
}

type watcher struct {
	caller     client.Client
	operations []client.Operation
	view       watchView
	// braille keeps pictures off.
	braille bool
	publish func(watchView)
}

func (watcher *watcher) operation(identity string) (client.Operation, error) {
	operation, found := client.Find(watcher.operations, identity)
	if !found {
		return operation, fmt.Errorf("the API has no %s operation", identity)
	}
	return operation, nil
}

// loadRecentRecords reads the last few records, so the page opens with what
// happened before it.
func (watcher *watcher) loadRecentRecords(ctx context.Context) error {
	operation, err := watcher.operation("list_events")
	if err != nil {
		return err
	}
	result, err := watcher.caller.Call(ctx, operation, map[string]any{"newest": true, "limit": store.QueryMaximum}, nil)
	if err != nil {
		return err
	}
	if result.IsError() {
		return errors.New(result.Problem())
	}
	var listed struct {
		Records []store.Record `json:"records"`
	}
	if err := json.Unmarshal(result.Body, &listed); err != nil {
		return err
	}
	watcher.view.Records = keepRecords(nil, listed.Records...)
	if count := len(listed.Records); count > 0 {
		watcher.view.LastSequence = listed.Records[count-1].Sequence
	}
	return nil
}

// follow reads the stream once, drawing after every event, until it ends.
func (watcher *watcher) follow(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	operation, err := watcher.operation("stream_events")
	if err != nil {
		return err
	}
	arguments := map[string]any{}
	if watcher.view.LastSequence > 0 {
		arguments["after"] = watcher.view.LastSequence
	}
	opening := time.AfterFunc(watchRequestTimeout, cancel)
	defer opening.Stop()
	response, err := watcher.caller.Open(ctx, operation, arguments, nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode >= http.StatusBadRequest {
		body, _ := io.ReadAll(io.LimitReader(response.Body, problemMaximumBytes))
		return errors.New(client.Result{StatusCode: response.StatusCode, MediaType: "application/problem+json", Body: body}.Problem())
	}
	opening.Stop()
	var applyErr error
	timeout := time.AfterFunc(streamTimeout, func() { response.Body.Close() })
	defer timeout.Stop()
	err = client.ReadStream(heartbeatReader{response.Body, timeout}, func(event client.StreamEvent) bool {
		var view watchView
		if view, applyErr = applyEvent(watcher.view, event); applyErr != nil {
			return false
		}
		if event.Name == "status" {
			view.Problem = ""
			view.Received = time.Now()
		}
		watcher.view = view
		watcher.publish(view)
		return true
	})
	if applyErr != nil {
		return applyErr
	}
	if err == nil {
		err = errors.New("the server closed the stream")
	}
	return err
}

// watch is the terminal page: it follows the server's event stream and
// redraws on every event, reconnecting until it is interrupted. On an output
// that is not a terminal it prints one line for each change.
func watch(ctx context.Context, words []string, output, journal io.Writer) error {
	server := serverFromEnvironment()
	flags := flag.NewFlagSet("carbonctl watch", flag.ContinueOnError)
	flags.SetOutput(journal)
	flags.StringVar(&server, "server", server, "the carbonctl server")
	braille := flags.Bool("braille", os.Getenv("CARBONCTL_BRAILLE") != "", "draw in braille, never as pictures (CARBONCTL_BRAILLE)")
	if err := flags.Parse(words); err != nil {
		return err
	}
	operations, err := client.Operations(api.Document)
	if err != nil {
		return err
	}
	watcher := &watcher{caller: client.Client{BaseURL: server}, operations: operations}
	watcher.view.Location = time.Local
	watcher.braille = *braille
	if file, ok := output.(*os.File); ok {
		if _, _, terminal := dimensions(file); terminal {
			return watcher.terminal(ctx, file)
		}
	}
	last := ""
	watcher.publish = func(view watchView) {
		if line := plainLine(view); line != last {
			fmt.Fprintln(output, line)
			last = line
		}
	}
	watcher.run(ctx, false)
	return nil
}

const (
	streamTimeout       = 3 * api.StreamHeartbeatInterval
	watchRequestTimeout = 15 * time.Second
	watchJobsKept       = 50
)

type heartbeatReader struct {
	io.Reader
	timeout *time.Timer
}

func (r heartbeatReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.timeout.Reset(streamTimeout)
	}
	return n, err
}

func (watcher *watcher) run(ctx context.Context, history bool) {
	for ctx.Err() == nil {
		request, cancel := context.WithTimeout(ctx, watchRequestTimeout)
		err := watcher.loadRecentRecords(request)
		if err == nil && history {
			watcher.loadJobs(request)
		}
		cancel()
		if err == nil {
			err = watcher.follow(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		watcher.view.Problem = err.Error()
		watcher.publish(watcher.view)
		select {
		case <-ctx.Done():
		case <-time.After(watchReconnectDelay):
		}
	}
}

func (watcher *watcher) loadJobs(ctx context.Context) {
	operation, err := watcher.operation("list_jobs")
	if err != nil {
		return
	}
	result, err := watcher.caller.Call(ctx, operation, nil, nil)
	var list struct{ Jobs []printer.Job }
	if err == nil && !result.IsError() && json.Unmarshal(result.Body, &list) == nil {
		watcher.view.Jobs = slices.Clone(list.Jobs[max(0, len(list.Jobs)-watchJobsKept):])
	}
}
