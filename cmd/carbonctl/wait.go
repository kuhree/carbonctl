package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"git.kuhree.com/kuhree.com/carbonctl/client"
	"git.kuhree.com/kuhree.com/carbonctl/printer"
)

// waitProgress is what one event of the stream means to a wait: the line to
// print for it, if any, and whether the wait is over.
type waitProgress struct {
	line   string
	isDone bool
}

// waitStep reads one event of the stream. A status with nothing underway
// ends the wait, and the first status is printed; the records tell the
// story between, one line each, until the job ends. A phase of a job counts
// as underway without a job: the printer names its task late. Layers are left out unless asked for: a print
// has thousands.
func waitStep(event client.StreamEvent, hasSeenStatus, withLayers bool) (waitProgress, error) {
	switch event.Name {
	case "status":
		var status struct {
			Hung        bool          `json:"preparation_stalled"`
			Phase       printer.Phase `json:"phase"`
			IsConnected bool          `json:"is_connected"`
			Job         *printer.Job  `json:"job"`
		}
		if err := json.Unmarshal([]byte(event.Data), &status); err != nil {
			return waitProgress{}, fmt.Errorf("the status did not decode: %w", err)
		}
		if status.IsConnected && status.Hung {
			return waitProgress{line: `{"kind":"hung","reason":"No heater target, movement or print status for a minute. The start stalled; the printer needs a restart."}`, isDone: true}, nil
		}
		isUnderway := status.Phase.Underway() || (status.Job != nil && status.Job.Active())
		progress := waitProgress{isDone: status.IsConnected && !isUnderway}
		if !hasSeenStatus {
			line, _ := json.Marshal(map[string]any{"kind": "waiting", "phase": status.Phase, "is_connected": status.IsConnected, "job": status.Job})
			progress.line = string(line)
		}
		return progress, nil
	case "record":
		var record struct {
			Event printer.Event `json:"event"`
		}
		if err := json.Unmarshal([]byte(event.Data), &record); err != nil {
			return waitProgress{}, fmt.Errorf("a record did not decode: %w", err)
		}
		if record.Event.Kind == printer.EventLayerChanged && !withLayers {
			return waitProgress{}, nil
		}
		line, _ := json.Marshal(record.Event)
		return waitProgress{line: string(line), isDone: record.Event.Kind == printer.EventJobEnded}, nil
	}
	return waitProgress{}, nil
}

// wait follows the server's event stream and prints one JSON line for each
// change, until the job underway ends. With no job underway it says so and
// returns at once. It is made to run as a monitor: each line is one thing
// worth knowing.
func wait(ctx context.Context, operations []client.Operation, words []string, output io.Writer) error {
	flags := flag.NewFlagSet("carbonctl wait", flag.ContinueOnError)
	server := flags.String("server", serverFromEnvironment(), "the carbonctl server")
	withLayers := flags.Bool("layers", false, "print a line for every layer too")
	if err := flags.Parse(words); err != nil {
		return err
	}
	stream, found := client.Find(operations, "stream_events")
	if !found {
		return errors.New("the API has no event stream")
	}
	caller := client.Client{BaseURL: *server}
	lastID, hasSeenStatus := int64(0), false
	for ctx.Err() == nil {
		response, err := caller.Open(ctx, stream, map[string]any{"after": lastID}, nil)
		if err != nil {
			return err
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			return fmt.Errorf("the event stream answered %s", response.Status)
		}
		var stepErr error
		isDone := false
		err = client.ReadStream(response.Body, func(event client.StreamEvent) bool {
			if id, parseErr := strconv.ParseInt(event.ID, 10, 64); parseErr == nil {
				lastID = id
			}
			var progress waitProgress
			progress, stepErr = waitStep(event, hasSeenStatus, *withLayers)
			hasSeenStatus = hasSeenStatus || event.Name == "status"
			if progress.line != "" {
				fmt.Fprintln(output, progress.line)
			}
			isDone = progress.isDone
			return stepErr == nil && !isDone
		})
		response.Body.Close()
		switch {
		case stepErr != nil:
			return stepErr
		case isDone:
			return nil
		case err != nil && ctx.Err() == nil:
			return err
		}
	}
	return nil
}
