package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/client"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

const (
	// watchReconnectDelay is how long watch waits before it opens the
	// stream again after losing it.
	watchReconnectDelay = 2 * time.Second
	// watchRecordsKept is how many records watch holds to show the last few.
	watchRecordsKept = 100
	// streamLineMaximumBytes is the longest line of the event stream watch
	// reads.
	streamLineMaximumBytes = 1 << 20
	problemMaximumBytes    = 1 << 20
)

// serverSentEvent is one event of a text/event-stream response.
type serverSentEvent struct {
	Name string
	ID   string
	Data string
}

// readServerSentEvents hands each event of the stream to handle until the
// stream ends or handle fails.
func readServerSentEvents(stream io.Reader, handle func(serverSentEvent) error) error {
	lines := bufio.NewScanner(stream)
	lines.Buffer(make([]byte, 0, bufio.MaxScanTokenSize), streamLineMaximumBytes)
	var event serverSentEvent
	var data []string
	for lines.Scan() {
		line := lines.Text()
		if line == "" {
			if len(data) > 0 {
				event.Data = strings.Join(data, "\n")
				if err := handle(event); err != nil {
					return err
				}
			}
			event, data = serverSentEvent{}, nil
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event.Name = value
		case "id":
			event.ID = value
		case "data":
			data = append(data, value)
		}
	}
	return lines.Err()
}

// applyEvent folds one event of the stream into the view.
func applyEvent(view watchView, event serverSentEvent) (watchView, error) {
	switch event.Name {
	case "status":
		var status api.Status
		if err := json.Unmarshal([]byte(event.Data), &status); err != nil {
			return view, fmt.Errorf("the status event: %w", err)
		}
		view.Status = &status
	case "record":
		var record store.Record
		if err := json.Unmarshal([]byte(event.Data), &record); err != nil {
			return view, fmt.Errorf("the record event: %w", err)
		}
		view.Records = append(view.Records, record)
		if len(view.Records) > watchRecordsKept {
			view.Records = view.Records[len(view.Records)-watchRecordsKept:]
		}
	}
	return view, nil
}

// terminalWidth is the width of the terminal the file is, and whether it is
// one.
func terminalWidth(file *os.File) (int, bool) {
	var size struct{ Rows, Columns, WidthPixels, HeightPixels uint16 }
	_, _, failure := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size)))
	if failure != 0 {
		return 0, false
	}
	if size.Columns == 0 {
		return watchWidthDefault, true
	}
	return int(size.Columns), true
}

type watcher struct {
	caller     client.Client
	operations []client.Operation
	output     io.Writer
	terminal   *os.File
	view       watchView
	lastLine   string
}

func (watcher *watcher) draw() {
	if watcher.terminal != nil {
		width, _ := terminalWidth(watcher.terminal)
		fmt.Fprint(watcher.output, renderWatch(watcher.view, width))
		return
	}
	if line := plainLine(watcher.view); line != watcher.lastLine {
		watcher.lastLine = line
		fmt.Fprintln(watcher.output, line)
	}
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
	result, err := watcher.caller.Call(ctx, operation, map[string]any{"newest": true, "limit": watchRecordsKept}, nil)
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
	watcher.view.Records = listed.Records
	return nil
}

// follow reads the stream once, drawing after every event, until it ends.
func (watcher *watcher) follow(ctx context.Context) error {
	operation, err := watcher.operation("stream_events")
	if err != nil {
		return err
	}
	arguments := map[string]any{}
	if count := len(watcher.view.Records); count > 0 {
		arguments["after"] = watcher.view.Records[count-1].Sequence
	}
	response, err := watcher.caller.Open(ctx, operation, arguments, nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode >= http.StatusBadRequest {
		body, _ := io.ReadAll(io.LimitReader(response.Body, problemMaximumBytes))
		return errors.New(client.Result{StatusCode: response.StatusCode, MediaType: "application/problem+json", Body: body}.Problem())
	}
	err = readServerSentEvents(response.Body, func(event serverSentEvent) error {
		view, err := applyEvent(watcher.view, event)
		if err != nil {
			return err
		}
		view.Problem = ""
		watcher.view = view
		watcher.draw()
		return nil
	})
	if err == nil {
		err = errors.New("the server closed the stream")
	}
	return err
}

// watch is the terminal page: it follows the server's event stream and
// redraws on every event, reconnecting until it is interrupted. On an output
// that is not a terminal it prints one line for each change.
func watch(ctx context.Context, words []string, output, journal io.Writer) error {
	server := os.Getenv(serverEnvironment)
	if server == "" {
		server = defaultServer
	}
	flags := flag.NewFlagSet("carbonctl watch", flag.ContinueOnError)
	flags.SetOutput(journal)
	flags.StringVar(&server, "server", server, "the carbonctl server")
	if err := flags.Parse(words); err != nil {
		return err
	}
	operations, err := client.Operations(api.Document)
	if err != nil {
		return err
	}
	watcher := &watcher{caller: client.Client{BaseURL: server}, operations: operations, output: output}
	watcher.view.Location = time.Local
	if file, isFile := output.(*os.File); isFile {
		if _, isTerminal := terminalWidth(file); isTerminal {
			watcher.terminal = file
			fmt.Fprint(output, escapeEnterScreen)
			defer fmt.Fprint(output, escapeLeaveScreen)
		}
	}
	for ctx.Err() == nil {
		err := watcher.loadRecentRecords(ctx)
		if err == nil {
			err = watcher.follow(ctx)
		}
		if ctx.Err() != nil {
			break
		}
		watcher.view.Problem = err.Error()
		watcher.draw()
		select {
		case <-ctx.Done():
		case <-time.After(watchReconnectDelay):
		}
	}
	return nil
}
