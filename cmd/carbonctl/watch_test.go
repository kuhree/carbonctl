package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

func texts(lines []watchLine) string {
	var joined []string
	for _, line := range lines {
		joined = append(joined, line.Text)
	}
	return strings.Join(joined, "\n")
}

func TestWatchLines(t *testing.T) {
	at := time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC)
	job := printer.Job{TaskID: "task-1", Filename: "part.gcode", CurrentLayer: 21, TotalLayers: 50, Progress: 42}
	ended := job
	ended.Outcome = printer.OutcomeComplete
	printing := api.Status{
		IsConnected: true, Phase: printer.PhasePrinting, Job: &job, ElapsedSeconds: 600, RemainingSeconds: 3900,
		Temperatures: api.Temperatures{Nozzle: api.Temperature{Current: 214.6, Target: 220}, Bed: api.Temperature{Current: 60, Target: 60}, Chamber: api.Temperature{Current: 35}},
	}
	stale := printing
	stale.AgeSeconds = 120
	disconnected := printing
	disconnected.IsConnected = false
	complete := api.Status{IsConnected: true, Phase: printer.PhaseComplete, Job: &ended}
	failed := api.Status{IsConnected: true, Phase: printer.PhaseFailed, ErrorNumber: 7}
	records := []store.Record{
		{Sequence: 1, Event: printer.Event{Kind: printer.EventConnected, At: at}},
		{Sequence: 1, Event: printer.Event{Kind: printer.EventPhaseChanged, At: at, To: printer.PhaseIdle}},
		{Sequence: 2, Event: printer.Event{Kind: printer.EventJobStarted, At: at.Add(time.Minute), Job: &job}},
		{Sequence: 3, Event: printer.Event{Kind: printer.EventLayerChanged, At: at.Add(2 * time.Minute), Job: &job}},
		{Sequence: 4, Event: printer.Event{Kind: printer.EventPhaseChanged, At: at.Add(3 * time.Minute), From: printer.PhasePreparing, To: printer.PhasePrinting}},
	}
	for _, test := range []struct {
		name  string
		view  watchView
		width int
		want  string
	}{
		{"before any status", watchView{}, 40, "Waiting          waiting for the printer"},
		{"the server is gone", watchView{Problem: "connection refused"}, 40, "Waiting       carbonctl is not answering\nconnection refused"},
		{"printing with events", watchView{Status: &printing, Records: records}, 60, strings.Join([]string{
			"Printing                                                live",
			"part.gcode",
			"████████████████░░░░░░░░░░░░░░░░░░░░░░░  42%  layer 21 of 50",
			"elapsed 10 min   remaining 1 h 05 min",
			"",
			"nozzle 215 of 220 °C   bed 60 of 60 °C   chamber 35 °C",
			"",
			"09:33  Printing, after preparing",
			"09:31  Started part.gcode",
			"09:30  Idle",
			"09:30  Connected to the printer",
		}, "\n")},
		{"a narrow terminal cuts lines", watchView{Status: &printing}, 24, strings.Join([]string{
			"Printing            live",
			"part.gcode",
			"█░░  42%  layer 21 of 50",
			"elapsed 10 min   remaini",
			"",
			"nozzle 215 of 220 °C   b",
		}, "\n")},
		{"a stale status", watchView{Status: &stale}, 40, "Printing" + strings.Repeat(" ", 15) + "no word for 2 min"},
		{"a disconnected printer", watchView{Status: &disconnected}, 40, "Printing" + strings.Repeat(" ", 11) + "printer not connected"},
		{"an ended job", watchView{Status: &complete}, 40, "Complete                            live\nLast job: part.gcode\n\nnozzle 0 °C   bed 0 °C   chamber 0 °C"},
		{"a failure", watchView{Status: &failed}, 40, "Failed                              live\nThe printer reports error 7.\n\nnozzle 0 °C   bed 0 °C   chamber 0 °C"},
	} {
		t.Run(test.name, func(t *testing.T) {
			lines := watchLines(test.view, test.width)
			got := texts(lines)
			if !strings.HasPrefix(got, test.want) {
				t.Errorf("got\n%s\nwant\n%s", got, test.want)
			}
			for _, line := range lines {
				if len([]rune(line.Text)) > test.width {
					t.Errorf("the line %q is wider than %d", line.Text, test.width)
				}
			}
		})
	}
}

func TestRenderWatchRedrawsFromTheTop(t *testing.T) {
	screen := renderWatch(watchView{}, 40)
	if !strings.HasPrefix(screen, escapeHome+escapeBold+"Waiting") || !strings.HasSuffix(screen, escapeClearLine+"\r\n"+escapeClearBelow) {
		t.Errorf("the screen is %q", screen)
	}
}

func TestPlainLine(t *testing.T) {
	job := printer.Job{TaskID: "task-1", Filename: "part.gcode", CurrentLayer: 21, TotalLayers: 50, Progress: 42}
	for _, test := range []struct {
		view watchView
		want string
	}{
		{watchView{}, "waiting for the printer"},
		{watchView{Problem: "connection refused"}, "carbonctl is not answering: connection refused"},
		{watchView{Status: &api.Status{IsConnected: true, Phase: printer.PhaseIdle}}, "idle"},
		{watchView{Status: &api.Status{IsConnected: true, Phase: printer.PhasePrinting, Job: &job}}, "printing: part.gcode, layer 21 of 50, 42%"},
		{watchView{Status: &api.Status{Phase: printer.PhasePrinting}}, "printer not connected, last seen printing"},
	} {
		if got := plainLine(test.view); got != test.want {
			t.Errorf("got %q, want %q", got, test.want)
		}
	}
}

func TestReadServerSentEvents(t *testing.T) {
	stream := ": the printer is quiet\n\nevent: status\ndata: {\"phase\":\n data: \"idle\"}\n\nid: 7\nevent: record\ndata: {}\n\nevent: unfinished\ndata: lost"
	var events []serverSentEvent
	if err := readServerSentEvents(strings.NewReader(stream), func(event serverSentEvent) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0] != (serverSentEvent{Name: "status", Data: "{\"phase\":"}) || events[1] != (serverSentEvent{Name: "record", ID: "7", Data: "{}"}) {
		t.Errorf("got %+v", events)
	}
}

type lockedBuffer struct {
	mutex sync.Mutex
	text  strings.Builder
}

func (buffer *lockedBuffer) Write(payload []byte) (int, error) {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.text.Write(payload)
}

func (buffer *lockedBuffer) String() string {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.text.String()
}

func TestWatchPrintsALineForEachChangeWhenNotOnATerminal(t *testing.T) {
	running := startServer(t, map[string]int{"part.gcode": 50}, t.TempDir())
	defer running.stop()
	running.eventually("the printer is idle", []string{"get-status"}, hasPhase("idle"))

	ctx, cancel := context.WithCancel(context.Background())
	var output lockedBuffer
	watched := make(chan error, 1)
	go func() { watched <- watch(ctx, []string{"--server", running.server}, &output, &output) }()
	sees := func(text string) {
		t.Helper()
		for range 500 {
			if strings.Contains(output.String(), text) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("watch never printed %q; it printed %q", text, output.String())
	}
	sees("idle\n")
	if _, err := running.carbonctl("send-command", "--command", "128", "--parameters", `{"Filename":"/local/part.gcode"}`); err != nil {
		t.Fatal(err)
	}
	for range 6 {
		running.host.Tick()
	}
	sees("printing: part.gcode, layer 2 of 50, 4%\n")
	cancel()
	if err := <-watched; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "\x1b") {
		t.Errorf("watch wrote escape sequences to an output that is not a terminal: %q", output.String())
	}
}
