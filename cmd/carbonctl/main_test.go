package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"git.kuhree.com/kuhree.com/carbonctl/simulation"
)

// running is the whole server on a free port, connected over a real
// websocket to the simulated printer.
type running struct {
	t              *testing.T
	host           *simulation.Host
	server         string
	stateDirectory string
	stop           func()
}

func startServer(t *testing.T, files map[string]int, stateDirectory string, allowedHosts ...string) *running {
	t.Helper()
	host := simulation.NewHost(simulation.New(files))
	listener, err := listenOnLoopback("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() {
		stopped <- serveOn(ctx, listener, serveConfig{
			websocketURL: host.URL(), uploadURL: "http://" + host.Address(), stateDirectory: stateDirectory,
			allowedHosts: allowedHosts,
		})
	}()
	running := &running{t: t, host: host, server: "http://" + listener.Addr().String(), stateDirectory: stateDirectory}
	running.stop = func() {
		cancel()
		select {
		case err := <-stopped:
			if err != nil {
				t.Errorf("the server stopped with %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the server did not stop")
		}
		host.Close()
	}
	return running
}

// carbonctl runs the command line against the server.
func (running *running) carbonctl(words ...string) (string, error) {
	var output bytes.Buffer
	err := run(context.Background(), append(words, "--server", running.server), &output, io.Discard)
	return output.String(), err
}

func (running *running) eventually(what string, words []string, holds func(output string) bool) {
	running.t.Helper()
	var output string
	var err error
	for range 200 {
		if output, err = running.carbonctl(words...); err == nil && holds(output) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	running.t.Fatalf("%s never held; last answer %q %v", what, output, err)
}

func hasPhase(phase string) func(string) bool {
	return func(output string) bool { return strings.Contains(output, `"phase": "`+phase+`"`) }
}

func TestTheServerTheCommandLineAndMCPEndToEnd(t *testing.T) {
	running := startServer(t, map[string]int{"part.gcode": 50}, t.TempDir())
	defer running.stop()

	running.eventually("the printer is connected and idle", []string{"get-status"}, hasPhase("idle"))
	running.eventually("the printer has said what it is", []string{"get-printer"}, func(output string) bool {
		return strings.Contains(output, `"name": "Simulated"`)
	})

	if _, err := running.carbonctl("pause"); err == nil || !strings.Contains(err.Error(), "the printer refused pause-print") {
		t.Fatalf("pausing an idle printer gave %v", err)
	}
	if output, err := running.startPart(); err != nil || !strings.Contains(output, `"outcome": "working"`) {
		t.Fatalf("start gave %q %v", output, err)
	}
	for range 6 {
		running.host.Tick()
	}
	running.eventually("the print is underway", []string{"get-status"}, hasPhase("printing"))
	if _, err := running.carbonctl("send-command", "--command", "401", "--parameters", `{"Axis":"X","Step":10}`); err == nil || !strings.Contains(err.Error(), "move-axis") {
		t.Fatalf("moving an axis mid-print gave %v", err)
	}

	transport := &sdk.StreamableClientTransport{Endpoint: running.server + "/mcp"}
	session, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	paused, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: "carbonctl_pause"})
	if err != nil || paused.IsError {
		t.Fatalf("the pause tool gave %+v %v", paused, err)
	}
	for range 3 {
		running.host.Tick()
	}
	running.eventually("the print is paused", []string{"get-status"}, hasPhase("paused"))

	output, err := running.carbonctl("list-jobs")
	var jobs struct {
		Jobs []struct {
			Filename string `json:"filename"`
		} `json:"jobs"`
	}
	if err != nil || json.Unmarshal([]byte(output), &jobs) != nil || len(jobs.Jobs) != 1 || jobs.Jobs[0].Filename != "part.gcode" {
		t.Fatalf("the jobs are %q %v", output, err)
	}
}

func TestARestartedServerStillKnowsTheJob(t *testing.T) {
	stateDirectory := t.TempDir()
	first := startServer(t, map[string]int{"part.gcode": 50}, stateDirectory)
	first.eventually("the printer is idle", []string{"get-status"}, hasPhase("idle"))
	if _, err := first.startPart(); err != nil {
		t.Fatal(err)
	}
	first.eventually("the job is recorded", []string{"list-jobs"}, func(output string) bool { return strings.Contains(output, "part.gcode") })
	first.stop()

	log, err := os.ReadFile(filepath.Join(stateDirectory, eventsFilename))
	if err != nil || !bytes.Contains(log, []byte(`"job-started"`)) {
		t.Fatalf("the event log holds %q %v", log, err)
	}

	second := startServer(t, nil, stateDirectory)
	defer second.stop()
	second.eventually("the stored job is listed", []string{"list-jobs"}, func(output string) bool { return strings.Contains(output, "part.gcode") })
}

func TestTheCommandLineExplainsItself(t *testing.T) {
	var output bytes.Buffer
	if err := run(context.Background(), nil, &output, io.Discard); err != nil || !strings.Contains(output.String(), "get-status") || !strings.Contains(output.String(), "carbonctl serve") {
		t.Fatalf("got %q %v", output.String(), err)
	}
	output.Reset()
	if err := run(context.Background(), []string{"help", "list-events"}, &output, io.Discard); err != nil || !strings.Contains(output.String(), "--task-id") {
		t.Fatalf("got %q %v", output.String(), err)
	}
	for _, word := range []string{"--help", "-h"} {
		output.Reset()
		if err := run(context.Background(), []string{"start", word}, &output, io.Discard); err != nil || !strings.Contains(output.String(), "--filename") {
			t.Fatalf("start %s gave %q %v", word, output.String(), err)
		}
	}
	if err := run(context.Background(), []string{"levitate"}, &output, io.Discard); err == nil {
		t.Fatal("an operation that does not exist was accepted")
	}
}

func TestTheServerListensOnLoopbackOnly(t *testing.T) {
	for _, address := range []string{"0.0.0.0:0", "192.0.2.1:0", "example.com:80"} {
		if listener, err := listenOnLoopback(address); err == nil {
			listener.Close()
			t.Errorf("%s was accepted", address)
		}
	}
	if err := serve(context.Background(), nil, io.Discard); err == nil || !strings.Contains(err.Error(), "--printer") {
		t.Fatalf("serve without a printer gave %v", err)
	}
}

func TestAPrintFromFileToFinishOverTheCommandLine(t *testing.T) {
	running := startServer(t, nil, t.TempDir())
	defer running.stop()
	running.eventually("the printer is idle", []string{"get-status"}, hasPhase("idle"))

	file := filepath.Join(t.TempDir(), "bracket.gcode")
	if err := os.WriteFile(file, []byte("; filament_type = PLA\nG1 X1\n;LAYER_CHANGE\nG1 X2 E1\n;LAYER_CHANGE\nG1 X3\n;LAYER_CHANGE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if output, err := running.carbonctl("upload-file", "--name", "bracket.gcode", "--file", file); err != nil || !strings.Contains(output, `"path": "/local/bracket.gcode"`) {
		t.Fatalf("the upload gave %q %v", output, err)
	}
	if output, err := running.carbonctl("list-files"); err != nil || !strings.Contains(output, `"total_layers": 3`) {
		t.Fatalf("the files are %q %v", output, err)
	}
	if output, err := running.carbonctl("start", "--filename", "bracket.gcode"); err != nil || !strings.Contains(output, `"filename": "bracket.gcode"`) {
		t.Fatalf("the start gave %q %v", output, err)
	}

	waited := make(chan string, 1)
	go func() {
		var output bytes.Buffer
		if err := run(context.Background(), []string{"wait", "--server", running.server}, &output, io.Discard); err != nil {
			output.WriteString("error: " + err.Error())
		}
		waited <- output.String()
	}()
	var lines string
	for step := 0; lines == "" && step < 400; step++ {
		running.host.Tick()
		select {
		case lines = <-waited:
		case <-time.After(10 * time.Millisecond):
		}
	}
	if !strings.HasPrefix(lines, `{"`) || !strings.Contains(lines, `"kind":"waiting"`) || !strings.Contains(lines, `"kind":"job-ended"`) ||
		!strings.Contains(lines, `"outcome":"complete"`) || strings.Contains(lines, "layer-changed") || strings.Contains(lines, "error:") {
		t.Fatalf("the wait printed:\n%s", lines)
	}

	if output, err := running.carbonctl("wait"); err != nil || strings.Count(output, "\n") != 1 || !strings.Contains(output, `"phase":"complete"`) {
		t.Fatalf("a wait with no job underway gave %q %v", output, err)
	}
	if output, err := running.carbonctl("get-history"); err != nil || !strings.Contains(output, `"outcome": "complete"`) {
		t.Fatalf("the history is %q %v", output, err)
	}

	picture := filepath.Join(t.TempDir(), "chamber.jpg")
	if _, err := running.carbonctl("get-snapshot", "--output", picture); err != nil {
		t.Fatal(err)
	}
	if saved, err := os.ReadFile(picture); err != nil || !bytes.Equal(saved, simulation.Frame) {
		t.Fatalf("the picture is %x %v", saved, err)
	}
	if _, err := running.carbonctl("get-snapshot"); err == nil || !strings.Contains(err.Error(), "--output") {
		t.Fatalf("a picture with nowhere to go gave %v", err)
	}
}

func (r *running) startPart() (string, error) {
	file := filepath.Join(r.t.TempDir(), "part.gcode")
	if err := os.WriteFile(file, []byte("; filament_type = PLA\n"+strings.Repeat(";LAYER_CHANGE\nG1 X1 Y1 E1\n", 50)), 0600); err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.carbonctl("upload-file", "--name", "part.gcode", "--file", file); err != nil {
		r.t.Fatal(err)
	}
	return r.carbonctl("start", "--filename", "part.gcode")
}
