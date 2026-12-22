package printer

import (
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// Status stream on 2026-12-22, from the cold hang through the restart
// and the next start's leveling, up to the first printing report. Keep
// only the time and readings used by the detector, omitting repeats once
// the second start is working.
func TestRecordedStarts(t *testing.T) {
	f, err := os.Open("testdata/starts.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var state State
	warnings := 0
	for {
		var clock string
		var machine sdcp.MachineState
		var r sdcp.Status
		_, err := fmt.Fscanln(f, &clock, &machine, &r.Print.Status, &r.NozzleTarget, &r.BedTarget, &r.Position.X, &r.Position.Y, &r.Position.Z)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		at, err := time.Parse("15:04:05.000", clock)
		if err != nil {
			t.Fatal(err)
		}
		r.MachineStates = []sdcp.MachineState{machine}
		state, _ = Observe(state, at, r)
		if state.PreparationStalled() {
			warnings++
		}
		want := clock >= "20:22:55" && clock < "20:25:49"
		if state.PreparationStalled() != want {
			t.Errorf("%s: stalled=%t", clock, !want)
		}
	}
	if warnings != 16 || state.Phase != PhasePrinting {
		t.Fatalf("%d warnings, ended %s", warnings, state.Phase)
	}
}
