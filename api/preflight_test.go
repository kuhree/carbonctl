package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
)

func TestRefusalNeverSendsStart(t *testing.T) {
	const boundary = "; filament_type = PLA\n;LAYER_CHANGE\n"
	for _, tc := range []struct {
		name, content, other, slots string
		fault                       simulation.Fault
		reason                      string
	}{
		{"slot map", safeSlice, "", `,"slots":[{"color_index":0,"tray_id":1}]`, 0, "omit slots"},
		{"wrong source before correction", safeSlice + "M749", safeSlice + "M748", "", 0, "MD5"},
		{"wrong material before correction", strings.Replace(safeSlice, "PLA", "PETG", 1) + "M749", "", "", 0, "load PETG"},
		{"multiple final unloads", safeSlice + "M749\nM749", "", "", 0, "cannot check copy"},
		{"earlier unload", safeSlice, "", "", simulation.FaultUnloadError, "error 11"},
		{"tray empty", safeSlice, "", "", simulation.FaultEmptyFeeder, "load PLA"},
		{"wrong material", strings.Replace(safeSlice, "PLA", "PETG", 1), "", "", 0, "load PETG"},
		{"unmapped tools", strings.Replace(safeSlice, "PLA", "PLA;PLA", 1) + "T0\nT1\n", "", "", 0, "unproven"},
		{"incomplete upload", safeSlice, safeSlice[:10], "", 0, "no extrusion"},
		{"same size", safeSlice, strings.Replace(safeSlice, "X1", "X2", 1), "", 0, "MD5"},
		{"extrusion", boundary + "G1 Y256.8 E1", "", "", 0, "outside bed"},
		{"cutter", boundary + "G1 X245 Y0\nG1 X255 Y21", "", "", 0, "cutter"},
		{"arc", boundary + "G1 X245 Y5\nG3 I2 J0", "", "", 0, "cutter"},
		{"relative", boundary + "G1 X100 Y100\nG91\nG1 X160 E1", "", "", 0, "outside bed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := simulation.New(nil)
			fixture := startKeeping(t, model)
			if result := fixture.upload("part.gcode", []byte(tc.content)); result.Code != http.StatusOK {
				t.Fatal(result.Body)
			}
			if tc.other != "" {
				model.AddFile("part.gcode", []byte(tc.other), fixture.now)
			}
			if tc.fault != 0 {
				model.Inject(tc.fault)
				fixture.tick()
			}
			var got problemBody
			result := fixture.call(http.MethodPost, "/print/start", `{"filename":"part.gcode"`+tc.slots+"}", &got)
			if _, _, found := model.Download("part-no-unload.gcode"); found {
				t.Fatal("uploaded a copy despite a failed check")
			}
			if result.Code != http.StatusConflict || !strings.Contains(got.Detail, tc.reason) || slices.Contains(fixture.link.Sent, sdcp.CommandStartPrint) {
				t.Fatalf("%d %s; commands %v", result.Code, result.Body, fixture.link.Sent)
			}
		})
	}
}

func TestStartSends(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fault simulation.Fault
		sends int
		code  int
		says  string
	}{
		{"refused once is sent again", simulation.FaultRefuseNextStart, 2, http.StatusOK, ""},
		{"refused every time stops at three", simulation.FaultRefuseEveryStart, 3, http.StatusConflict, "sent 3 of at most 3"},
		{"an accepted start is never resent", simulation.FaultHangAfterStart, 1, http.StatusGatewayTimeout, "needs a restart"},
	} {
		model := simulation.New(nil)
		model.Inject(tc.fault)
		f := startKeepingWithTimeout(t, model, 20*time.Millisecond)
		f.upload("part.gcode", []byte(safeSlice))
		var got problemBody
		answer := f.call(http.MethodPost, "/print/start", `{"filename":"part.gcode"}`, &got)
		count := 0
		for _, command := range f.link.Sent {
			if command == sdcp.CommandStartPrint {
				count++
			}
		}
		if answer.Code != tc.code || count != tc.sends || !strings.Contains(got.Detail, tc.says) {
			t.Fatalf("%s: %s after %d sends", tc.name, answer.Body, count)
		}
		if tc.fault == simulation.FaultHangAfterStart {
			f.now = f.now.Add(printer.StartConfirmationTimeout)
			f.tick()
			var status Status
			f.call(http.MethodGet, "/status", "", &status)
			if !status.PreparationStalled || status.StartingFilename != "part.gcode" {
				t.Fatal(status)
			}
			f.call(http.MethodPost, "/print/start", `{"filename":"part.gcode"}`, &got)
			if !strings.Contains(got.Detail, "needs a restart") {
				t.Fatal(got)
			}
		}
	}
}

func TestAFileNotUploadedHereIsReadAndStarted(t *testing.T) {
	model := simulation.New(nil)
	f := startKeeping(t, model)
	model.AddFile("usb.gcode", []byte(safeSlice), f.now)
	if answer := f.call(http.MethodPost, "/print/start", `{"filename":"usb.gcode"}`, nil); answer.Code != http.StatusOK {
		t.Fatal(answer.Body)
	}
	kept, err := f.api.config.GCode.KeptCopy("/local/usb.gcode", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	kept.Close()
}

func TestAStopWhilePreparingIsPendingAtOnce(t *testing.T) {
	model := simulation.New(nil)
	f := startKeeping(t, model)
	f.upload("part.gcode", []byte(safeSlice))
	f.call(http.MethodPost, "/print/start", `{"filename":"part.gcode"}`, nil)
	model.Inject(simulation.FaultStuckControl)
	var got CommandResult
	answer := f.call(http.MethodPost, "/print/stop", "{}", &got)
	if answer.Code != http.StatusOK || !got.IsPending || !got.IsAccepted || got.Phase != printer.PhasePreparing {
		t.Fatal(answer.Body)
	}
}

func TestControlsReachEvenAWedgedPrinter(t *testing.T) {
	model := simulation.New(nil)
	model.Inject(simulation.FaultStuckControl)
	f := startHosted(t, model, 0)
	f.api.confirmationTimeout = time.Millisecond
	f.api.controls.Lock()
	defer f.api.controls.Unlock()
	f.api.files.Lock()
	defer f.api.files.Unlock()
	f.service.HandleDisconnect(f.now)
	for _, path := range []string{"/print/pause", "/print/stop", "/commands/130"} {
		var got problemBody
		answer := f.call(http.MethodPost, path, `{}`, &got)
		if answer.Code != http.StatusGatewayTimeout || !strings.Contains(got.Detail, "no change confirmed") {
			t.Fatalf("%s: %s", path, answer.Body)
		}
	}
	if !slices.Equal(f.link.Sent[1:], []sdcp.Command{sdcp.CommandPausePrint, sdcp.CommandStopPrint, sdcp.CommandStopPrint}) {
		t.Fatal(f.link.Sent)
	}
}

func TestResumeRequiresPauseAndAChange(t *testing.T) {
	model := simulation.New(nil)
	f := startKeeping(t, model)
	f.api.confirmationTimeout = time.Millisecond
	var got problemBody
	for _, path := range []string{"/print/resume", "/commands/131"} {
		if answer := f.call(http.MethodPost, path, "{}", &got); answer.Code != http.StatusConflict || !strings.Contains(got.Detail, "paused job") || slices.Contains(f.link.Sent, sdcp.CommandResumePrint) {
			t.Fatalf("%s: %s", path, answer.Body)
		}
	}
	f.upload("part.gcode", []byte(safeSlice))
	if answer := f.call(http.MethodPost, "/print/start", `{"filename":"part.gcode"}`, nil); answer.Code != http.StatusOK {
		t.Fatal(answer.Body)
	}
	f.until(printer.PhasePrinting)
	f.call(http.MethodPost, "/print/pause", "", nil)
	f.until(printer.PhasePaused)
	model.Inject(simulation.FaultStuckControl)
	if answer := f.call(http.MethodPost, "/print/resume", "", &got); answer.Code != http.StatusGatewayTimeout || !strings.Contains(got.Detail, "before paused, now paused") {
		t.Fatal(answer.Body)
	}
}

func TestStartStopsAtBusyOrStaleStatus(t *testing.T) {
	f := startKeeping(t, simulation.New(nil))
	f.upload("part.gcode", []byte(safeSlice))
	check := func(want string) {
		t.Helper()
		var got problemBody
		answer := f.call(http.MethodPost, "/print/start", `{"filename":"part.gcode"}`, &got)
		if answer.Code != http.StatusConflict || !strings.Contains(got.Detail, want) || slices.Contains(f.link.Sent, sdcp.CommandStartPrint) {
			t.Fatalf("%s: %s", want, answer.Body)
		}
	}
	f.api.files.Lock()
	check("upload")
	f.api.files.Unlock()
	f.now = f.now.Add(time.Minute)
	check("fresh status")
	f.service.HandleDisconnect(f.now)
	check("not connected")
}

func TestFinalUnloadCopy(t *testing.T) {
	const original = safeSlice + "  m749 ; CANVAS\r\nM84\r\n; M749 in comments is preserved"
	const corrected = safeSlice + "M84\r\n; M749 in comments is preserved"
	const copyName = "part-no-unload.gcode"
	different := strings.Replace(corrected, "X1", "X2", 1)
	for _, tc := range []struct {
		name, existing string
		fault          simulation.Fault
		want           string
	}{
		{"new", "", 0, ""}, {"new without digest", "", simulation.FaultMissingDigest, ""},
		{"reuse", corrected, 0, ""}, {"compare bytes", corrected, simulation.FaultMissingDigest, ""},
		{"conflict", different, 0, "different content"}, {"conflict without digest", different, simulation.FaultMissingDigest, "different content"},
		{"upload failed", "", simulation.FaultCorruptUpload, "upload failed"}, {"short copy", corrected[:8], 0, "different content"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := simulation.New(nil)
			f := startKeeping(t, model)
			if a := f.upload("part.gcode", []byte(original)); a.Code != http.StatusOK {
				t.Fatal(a.Body)
			}
			if tc.existing != "" {
				model.AddFile(copyName, []byte(tc.existing), f.now)
				f.api.config.Uploader = nil
			}
			if tc.fault != 0 {
				model.Inject(tc.fault)
			}
			answer := f.call(http.MethodPost, "/print/start", `{"filename":"part.gcode"}`, nil)
			data, _, _ := model.Download("part.gcode")
			if string(data) != original {
				t.Fatal("original changed")
			}
			data, _, _ = model.Download(copyName)
			if tc.existing != "" && string(data) != tc.existing {
				t.Fatal("overwrote existing file")
			}
			starts := 0
			for _, cmd := range f.link.Sent {
				if cmd == sdcp.CommandStartPrint {
					starts++
				}
			}
			if tc.want != "" {
				if starts != 0 || answer.Code != http.StatusConflict || !strings.Contains(answer.Body.String(), tc.want) {
					t.Fatal(answer.Body)
				}
				return
			}
			if starts != 1 || answer.Code != http.StatusOK || string(data) != corrected || model.Status().Print.Filename != copyName || !strings.Contains(answer.Body.String(), "precaution") {
				t.Fatalf("%s %q", answer.Body, data)
			}
		})
	}
}

// The events of 2026-12-22: Home, then nozzle off while it heated.
func TestNozzleOffIsHeldWhileAHomeRuns(t *testing.T) {
	model := simulation.New(nil)
	f := startKeeping(t, model)
	f.upload("part.gcode", []byte(safeSlice))
	f.call(http.MethodPost, "/machine/home", `{"axes":"XYZ"}`, nil)
	for _, request := range []struct{ path, body string }{
		{"/machine/settings", `{"nozzle_target_celsius":0}`},
		{"/commands/403", `{"parameters":{"TempTargetNozzle":0}}`},
	} {
		var got CommandResult
		if answer := f.call(http.MethodPost, request.path, request.body, &got); answer.Code != http.StatusOK || got.Note != printer.HeldNote(0) {
			t.Fatal(answer.Body)
		}
	}
	if slices.Contains(f.link.Sent, sdcp.CommandSetStatus) {
		t.Fatal("sent during the Home")
	}
	f.now = f.now.Add(printer.HomeTimeLimit)
	f.tick()
	f.service.Advance(t.Context())
	if !slices.Contains(f.link.Sent, sdcp.CommandSetStatus) {
		t.Fatal("the held request was lost")
	}
	var refused problemBody
	if answer := f.call(http.MethodPost, "/print/start", `{"filename":"part.gcode"}`, &refused); answer.Code != http.StatusConflict || !strings.Contains(refused.Detail, "needs a restart") {
		t.Fatal(answer.Body)
	}
}
