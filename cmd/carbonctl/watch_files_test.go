package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
)

func TestBrowseFiles(t *testing.T) {
	v := layerView()
	if !v.navigate('b') {
		t.Fatal("no listing requested")
	}
	var files []api.File
	for i := range 89 {
		name := fmt.Sprintf("part-%d.gcode", i)
		files = append(files, api.File{Name: name, Path: "/local/" + name, CreatedAt: time.Unix(int64(i), 0).UTC(), Bytes: 1210000, TotalLayers: 12})
	}
	v.listed(files)
	check := func(want ...string) {
		t.Helper()
		lines := watchLines(v, 79, 24)
		for _, s := range want {
			if !strings.Contains(texts(lines), s) {
				t.Fatalf("missing %s: %s", s, texts(lines))
			}
		}
	}
	check("> part-88.gcode", "1.2 MB", "1970-01-01", "Enter open")
	for range 90 {
		v.navigate(downKey)
	}
	check("89 of 89", "> part-0.gcode")
	v.navigate('\n')
	check("3D · part-0.gcode", "2 layers", "turn")
	first := texts(watchLines(v, 79, 24))
	v.navigate(leftKey)
	v.navigate(upKey)
	if first == texts(watchLines(v, 79, 24)) {
		t.Fatal("did not turn")
	}
	v.navigate('m')
	v.navigate('h')
	check("layer 1/2")
	v.navigate(127)
	check("89 of 89")
	v.navigate('f')
	check("◆ nozzle")
}
func TestOlderJob(t *testing.T) {
	v := layerView()
	v.Jobs = append([]printer.Job{{TaskID: "past", Outcome: printer.OutcomeComplete, Filename: "ring.gcode"}}, v.Jobs...)
	layers := v.Layers
	v.Layers = toolpath.Layers{}
	if !strings.Contains(texts(watchLines(v, 79, 24)), "gear.gcode") {
		t.Fatal("missing active job")
	}
	v.Jobs[1].Outcome = printer.OutcomeComplete
	if !strings.Contains(texts(watchLines(v, 79, 24)), "  ring.gcode") || !strings.Contains(texts(watchLines(v, 79, 24)), "complete · gear.gcode") {
		t.Fatal("past job not listed")
	}
	v.navigate('k')
	v.Layers = layers
	v.navigate('m')
	if !strings.Contains(texts(watchLines(v, 79, 24)), "3D · ring.gcode") {
		t.Fatal("past model")
	}
}
func TestDepth(t *testing.T) {
	p := toolpath.Slice([]byte("M83\n;LAYER_CHANGE\nG1 Z0.2\nG1 X10 E1\n;LAYER_CHANGE\nG1 Z1\nG1 X0 E1"))
	if p.Elevations[0] != .2 {
		t.Fatal(p.Elevations)
	}
	top := projectModel(p, angle{pitch: 6 * turnRadians}, 23, 21, 0)
	if top.depth[10*23+11] < .99 {
		t.Fatal("back layer hid the front")
	}
}
func pressed(d *keyDecoder, k byte) byte {
	key, _ := d.decode(k)
	return key
}

func FuzzWatchKeys(f *testing.F) {
	f.Add("b\x1b[B\n\x1bOAmlf")
	f.Fuzz(func(t *testing.T, keys string) {
		var d keyDecoder
		v := layerView()
		for i := 0; i < min(128, len(keys)); i++ {
			if v.navigate(pressed(&d, keys[i])) {
				v.listed([]api.File{{Name: "a", Path: "/local/a"}})
			}
		}
		if len(watchLines(v, 79, 24)) != 24 {
			t.Fatal("resize")
		}
	})
}

func TestFilterWhileListing(t *testing.T) {
	v := layerView()
	v.navigate('b')
	v.navigate('/')
	for _, key := range []byte("qBF") {
		v.navigate(key)
	}
	v.listed([]api.File{{Name: "Qbf.gcode", Path: "/local/Qbf.gcode"}, {Name: "second.gcode"}})
	if len(v.files) != 1 || v.page != filterPage {
		t.Fatal(v.browser)
	}
	v.navigate('x')
	v.navigate('\n')
	if !strings.Contains(texts(watchLines(v, 79, 24)), "No matches") {
		t.Fatal("empty query result")
	}
	v.navigate(127)
	v.navigate('\n')
	if v.opened().Name != "Qbf.gcode" {
		t.Fatal(v.browser)
	}
	v.navigate(8)
	if v.page != filterPage || v.query != "qBF" {
		t.Fatal(v.browser)
	}
	v.navigate(27)
	if v.page != filesPage || len(v.files) != 2 || v.query != "" {
		t.Fatal(v.browser)
	}
}
func TestModelFollowsThePrint(t *testing.T) {
	v := layerView()
	v.navigate('m')
	var model modelCache
	frame := func() string { return texts(renderView(v, 79, 24, &model)) }
	first := frame()
	if !strings.Contains(first, "0 layers done") || !strings.Contains(first, "42%") || strings.Count(first, "◆") != 2 {
		t.Fatal(first)
	}
	depth := &model.whole.depth[0]
	v.Status.Position.X = 5
	if frame() == first || depth != &model.whole.depth[0] {
		t.Fatal("head update did not reuse projection")
	}
	v.Jobs[0].CurrentLayer = 2
	v.Status.Job.CurrentLayer = 2
	if !strings.Contains(frame(), "1 layer done") || model.finished != 1 {
		t.Fatal(frame())
	}
	v.Status.Position.Z = 99.25
	if out := frame(); strings.Contains(out, "◆") || !strings.Contains(out, "nozzle out of view") {
		t.Fatal(out)
	}
	v.Status.Position.Z = 0
	v.Status.IsConnected = false
	if strings.Contains(frame(), "◆") || !strings.Contains(frame(), "Printer offline") {
		t.Fatal(frame())
	}
	v.Status.IsConnected = true
	v.Jobs[0].Outcome = printer.OutcomeStopped
	if strings.Contains(frame(), "◆") || model.finished != 1 || !strings.Contains(frame(), "stopped") {
		t.Fatal(frame())
	}
	v.Jobs[0].Outcome = printer.OutcomeComplete
	if strings.Contains(frame(), "◆") || model.finished != 2 || !strings.Contains(frame(), "complete") {
		t.Fatal(frame())
	}
}
