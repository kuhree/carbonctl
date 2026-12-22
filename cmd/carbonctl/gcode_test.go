package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
)

// A print started past carbonctl, as the slicer or the printer's screen does,
// with the filename coming after the task.
func TestTheFileOfAJobStartedElsewhereIsKept(t *testing.T) {
	stateDirectory := t.TempDir()
	server := startServer(t, nil, stateDirectory)
	defer server.stop()
	content := ";LAYER_CHANGE\nG1 X1\n;LAYER_CHANGE\nG1 X2\n"
	server.eventually("connected", []string{"get-status"}, hasPhase("idle"))
	server.host.With(func(printer *simulation.Printer) {
		printer.AddFile("part.gcode", []byte(content), time.Now())
		printer.Inject(simulation.FaultLateTask)
		if printer.Send(sdcp.CommandStartPrint, "part.gcode") != sdcp.Accepted {
			t.Error("the start was refused")
		}
	})
	for range 5 {
		server.host.Tick()
	}
	kept := func() bool {
		matches, _ := filepath.Glob(filepath.Join(stateDirectory, gcodeDirectory, "*.json"))
		return len(matches) == 1
	}
	for range 500 {
		if kept() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !kept() {
		t.Fatal("the job's file was not kept")
	}

	if output, err := server.carbonctl("get-gcode", "--path", "part.gcode"); err != nil || output != content {
		t.Fatalf("got %q %v", output, err)
	}
	saved := filepath.Join(t.TempDir(), "saved.gcode")
	if _, err := server.carbonctl("get-gcode", "--path", "/local/part.gcode", "--output", saved); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(saved); err != nil || string(got) != content {
		t.Fatalf("saved %q %v", got, err)
	}
	if _, err := server.carbonctl("get-gcode", "--path", "missing.gcode"); err == nil {
		t.Fatal("a missing file was given")
	}
}
