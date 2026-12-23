package main

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/client"
	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/store"
	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
)

func texts(lines []watchLine) string {
	var joined []string
	for _, line := range lines {
		joined = append(joined, line.Text)
	}
	return strings.Join(joined, "\n")
}

func TestPlainLine(t *testing.T) {
	job := printer.Job{TaskID: "task-1", Filename: "part.gcode", CurrentLayer: 21, TotalLayers: 50, Progress: 42}
	for _, test := range []struct {
		view watchView
		want string
	}{
		{watchView{}, "waiting for the printer"},
		{watchView{Status: &api.Status{IsConnected: true, Phase: printer.PhasePreparing, Job: &printer.Job{Filename: "past.gcode", Outcome: printer.OutcomeComplete}}}, "preparing"},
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
	if _, err := running.startPart(); err != nil {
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

func layerView() watchView {
	job := printer.Job{TaskID: "1", Filename: "gear.gcode", CurrentLayer: 1, TotalLayers: 2, Progress: 42}
	layers := toolpath.Slice([]byte("M83\n;LAYER_CHANGE\nG1 X10 Y10 E1\n;LAYER_CHANGE\nG1 Y0 E1"))
	return watchView{Status: &api.Status{IsConnected: true, Phase: printer.PhasePrinting, Job: &job, RemainingSeconds: 600, Temperatures: api.Temperatures{Nozzle: api.Temperature{Current: 214.6, Target: 220}}}, preview: preview{Jobs: []printer.Job{job}, Layers: layers}}
}

func TestWatchLines(t *testing.T) {
	view := layerView()
	check := func(want ...string) {
		t.Helper()
		lines := watchLines(view, 79, 24)
		got := texts(lines)
		for _, part := range want {
			if !strings.Contains(got, part) {
				t.Fatalf("missing %q in %s", part, got)
			}
		}
		if strings.Contains(renderChanges(nil, lines, false), "[36m") || renderChanges(lines, lines, true) != "" {
			t.Fatal("colour or redraw")
		}
	}
	check("Printing", "42% · layer 1/2", "Est. 10 min left", "215/220°C", "gear.gcode", "◆ nozzle", "10.0 × 10.0 mm", "q quit")
	view.Layer = 2
	check("Inspect · layer 2/2")
	view.Status.Phase = printer.PhaseFailed
	view.Status.ErrorNumber = 7
	check("Failed · error 7")
	view.SilentSeconds = 120
	check("no word for 2 min")
	view.Status.IsConnected = false
	check("Printer offline")
	view.Problem = "timeout"
	check("Server offline", "retrying", "timeout")
	view = watchView{}
	check("Connecting")
}

func TestLayerNavigation(t *testing.T) {
	view := layerView()
	view.Jobs = append([]printer.Job{{TaskID: "older"}}, view.Jobs...)
	for i, key := range []byte("hll!kkjlf") {
		view.selection = view.press(key, len(view.Jobs), view.layer(), len(view.Layers.Paths))
		want := []selection{{0, 1}, {0, 2}, {0, 2}, {0, 2}, {1, 0}, {1, 0}, {}, {0, 2}, {}}[i]
		if view.selection != want {
			t.Fatalf("after %c got %v", key, view.selection)
		}
	}
	if got := texts(drawLayer(view.Layers, 1, 2, 1, nil)); got != "⡠⠊" {
		t.Fatalf("diagonal %q", got)
	}
}

func TestResizeAndInput(t *testing.T) {
	view := layerView()
	view.Jobs[0].Filename = "\033[2J\n界"
	random := rand.New(rand.NewSource(20261222))
	for range 500 {
		width, height := 1+random.Intn(400), 1+random.Intn(150)
		view.selection = view.press("hljkf"[random.Intn(5)], 1, view.layer(), 2)
		lines := watchLines(view, width, height)
		if len(lines) != height || view.layer() < 1 || view.layer() > 2 {
			t.Fatal(view.selection)
		}
		for _, line := range lines {
			if len([]rune(line.Text)) > width || strings.ContainsAny(line.Text, "\033\n界") {
				t.Fatal(line)
			}
		}
	}
}

func BenchmarkWatch(b *testing.B) {
	view := layerView()
	view.Layers.Paths[0] = slices.Repeat(view.Layers.Paths[0], 1000)
	for b.Loop() {
		renderChanges(nil, watchLines(view, 79, 24), true)
	}
}

func TestIdleOverview(t *testing.T) {
	view := layerView()
	job := &view.Jobs[0]
	job.Outcome, job.CurrentLayer, job.Progress = printer.OutcomeComplete, 2, 92
	view.Status.Job, view.Status.Phase = job, printer.PhaseIdle
	if got := plainLine(view); got != "idle: gear.gcode, complete" {
		t.Fatal(got)
	}
	if got := texts(watchLines(view, 92, 32)); !strings.Contains(got, "Longest extrusion path · layer 1/2") {
		t.Fatal(got)
	}
	view.selection = view.press('l', 1, view.layer(), 2)
	if view.layer() != 2 {
		t.Fatal(view.layer())
	}
	view.Layers = toolpath.Layers{}
	view.Jobs = append([]printer.Job{{TaskID: "old", Filename: "last.gcode", Outcome: printer.OutcomeComplete}}, view.Jobs...)
	if got := texts(watchLines(view, 92, 32)); !strings.Contains(got, "last.gcode") {
		t.Fatal(got)
	}
}

func TestSafeTextAndWideSplit(t *testing.T) {
	if got := safeText("Homing needs 140 °C; \033[2J\n界"); got != "Homing needs 140 °C; ?[2J??" {
		t.Fatalf("safeText got %q", got)
	}
	view := layerView()
	view.Status.HeldNote = "Homing needs 140 °C; turning off when it finishes"
	view.Status.IsConnected = false
	lines := watchLines(view, 140, 40)
	got := texts(lines)
	for _, want := range []string{"Printer offline", "140 °C", "215/220°C", "Recent events", "│"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in wide offline view:\n%s", want, got)
		}
	}
	view.Status.IsConnected = true
	view.Status.Phase = printer.PhaseIdle
	view.Status.Job = nil
	view.Status.HeldNote = ""
	view.Status.HomeNote = printer.FinishingNote
	got = texts(watchLines(view, 80, 24))
	for _, want := range []string{"Finishing home", printer.FinishingNote, "stop cancels"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in finishing-home view:\n%s", want, got)
		}
	}
}

// A window of any size is filled: the footer on the last row, the rule and the
// bar across the whole width.
func TestFillsTheWindow(t *testing.T) {
	view := layerView()
	for i := range 60 {
		view.Jobs = append([]printer.Job{{TaskID: fmt.Sprint(i), Filename: fmt.Sprintf("old-%d.gcode", i), Outcome: printer.OutcomeComplete}}, view.Jobs...)
		view.Records = keepRecords(view.Records, store.Record{Sequence: int64(i), Event: printer.Event{Kind: printer.EventConnected}})
	}
	for _, size := range []struct{ width, height int }{{80, 100}, {300, 90}, {400, 120}} {
		lines := watchLines(view, size.width, size.height)
		if len(lines) != size.height || lines[size.height-1].Style != styleFooter {
			t.Fatal(size, len(lines))
		}
		if len([]rune(lines[1].Text)) != size.width {
			t.Fatal(size, "bar", lines[1].Text)
		}
		got := texts(lines)
		if listed := strings.Count(got, "old-"); listed < 20 {
			t.Fatal(size, "jobs listed", listed)
		}
		if shown := strings.Count(got, "Connected to the printer"); shown < 20 {
			t.Fatal(size, "events shown", shown)
		}
	}
}

func TestSmallWindowKeepsStatusAndTimeLeft(t *testing.T) {
	view := layerView()
	view.Status.PreparationStalled = true
	for _, size := range []struct{ width, height int }{{31, 20}, {80, 7}, {20, 8}} {
		got := texts(watchLines(view, size.width, size.height))
		for _, want := range []string{"● Printing 42%", "Preparation", "restart", "10 min left"} {
			if !strings.Contains(got, want) {
				t.Fatalf("%v: missing %q in\n%s", size, want, got)
			}
		}
	}
	if got := texts(watchLines(view, 40, 1)); got != "● Printing 42% · 10 min left" {
		t.Fatal(got)
	}
}

func TestLayerChangesAreNotHeld(t *testing.T) {
	view := watchView{}
	view, err := applyEvent(view, client.StreamEvent{Name: "record", Data: `{"sequence":7,"event":{"kind":"layer-changed"}}`})
	if err != nil || len(view.Records) != 0 || view.LastSequence != 7 {
		t.Fatal(err, view.Records, view.LastSequence)
	}
}

func TestHelpKeepsWholeKeys(t *testing.T) {
	if got := fitHelp("b files   m 3D   q quit", 16); got != "q quit  b files" {
		t.Fatalf("%q", got)
	}
}
