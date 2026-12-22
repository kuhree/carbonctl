package api

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/camera"
	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/service"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
	"git.kuhree.com/kuhree.com/carbonctl/store"
	"git.kuhree.com/kuhree.com/carbonctl/upload"
)

// hosted is the link to a printer that also answers over HTTP: a request
// waits for the host, as the host's own handlers do.
type hosted struct {
	link *simulation.Link
	host *simulation.Host
}

func (hosted hosted) Request(ctx context.Context, command sdcp.Command, parameters any) (response sdcp.Response, err error) {
	hosted.host.With(func(*simulation.Printer) { response, err = hosted.link.Request(ctx, command, parameters) })
	return response, err
}

// startHosted is start with the printer's HTTP side: the camera and the
// upload endpoint.
func startHosted(t *testing.T, model *simulation.Printer, confirmation time.Duration) *fixture {
	t.Helper()
	fixture := &fixture{t: t, now: epoch}
	now := func() time.Time { return fixture.now }
	printerService, err := service.New(context.Background(), service.Config{
		Store: store.NewMemory(), Now: now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), StartConfirmationTimeout: confirmation, StartResendDelay: time.Millisecond, HomePollInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	host := simulation.NewHost(model)
	t.Cleanup(host.Close)
	fixture.service = printerService
	fixture.link = &simulation.Link{Printer: model, Now: now, Deliver: printerService.HandleMessage}
	printerService.SetRequester(hosted{link: fixture.link, host: host})
	fixture.api = New(Config{
		Source: printerService, Now: now,
		Camera:   camera.Camera{Requester: printerService},
		Uploader: upload.Uploader{BaseURL: "http://" + host.Address(), Sleep: func(context.Context, time.Duration) {}},
	})
	fixture.call(http.MethodPost, "/commands/0", `{}`, nil)
	return fixture
}

func (fixture *fixture) upload(name string, content []byte) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPut, "/files/"+name, bytes.NewReader(content))
	request.Header.Set("Content-Type", "application/octet-stream")
	recorder := httptest.NewRecorder()
	fixture.api.ServeHTTP(recorder, request)
	return recorder
}

const safeSlice = "; filament_type = PLA\n;LAYER_CHANGE\nG1 X1 Y1 E1\n"

func TestStartAnswersWithTheJobOnceThePrinterShowsIt(t *testing.T) {
	fixture := startKeeping(t, simulation.New(nil))
	fixture.upload("part.gcode", []byte(safeSlice))
	var started struct {
		Job   printer.Job   `json:"job"`
		Phase printer.Phase `json:"phase"`
	}
	answer := fixture.call(http.MethodPost, "/print/start", `{"filename":"part.gcode","is_bed_leveling_on":true}`, &started)
	if answer.Code != http.StatusOK || started.Job.Filename != "part.gcode" || started.Job.TaskID == "" || started.Phase != printer.PhasePreparing {
		t.Fatalf("answered %d %s", answer.Code, answer.Body)
	}
}

func TestAStartThatDoesNotStartSaysWhy(t *testing.T) {
	cases := []struct {
		name   string
		fault  simulation.Fault
		body   string
		code   int
		detail string
	}{
		{"the file is not on the printer", 0, `{"filename":"missing.gcode"}`, http.StatusConflict, "file not found on printer"},
		{"the printer accepts and loads nothing", simulation.FaultHangAfterStart, `{"filename":"part.gcode"}`, http.StatusGatewayTimeout, "needs a restart"},
		{"no file is named", 0, `{}`, http.StatusUnprocessableEntity, ""},
	}
	for _, test := range cases {
		model := simulation.New(map[string]int{"part.gcode": 3})
		if test.fault != 0 {
			model.Inject(test.fault)
		}
		fixture := startKeepingWithTimeout(t, model, 20*time.Millisecond)
		fixture.upload("part.gcode", []byte(safeSlice))
		var got problemBody
		answer := fixture.call(http.MethodPost, "/print/start", test.body, &got)
		if answer.Code != test.code || !strings.Contains(got.Detail, test.detail) {
			t.Errorf("%s: answered %d %s", test.name, answer.Code, answer.Body)
		}
	}

	fixture := startHosted(t, simulation.New(map[string]int{"part.gcode": 30}), 0)
	fixture.startPrint("part.gcode")
	var got problemBody
	if answer := fixture.call(http.MethodPost, "/print/start", `{"filename":"part.gcode"}`, &got); answer.Code != http.StatusConflict || !strings.Contains(got.Detail, "start-print") {
		t.Fatalf("a second start answered %d %s", answer.Code, answer.Body)
	}
}

func TestAFileIsUploadedListedRenamedStartedAndDeleted(t *testing.T) {
	fixture := startKeeping(t, simulation.New(nil))
	content := []byte("; filament_type = PLA\nG1 X1\n;LAYER_CHANGE\nG1 X2 E1\n;LAYER_CHANGE\n")

	if answer := fixture.upload("part.gcode", content); answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), `"path":"/local/part.gcode"`) {
		t.Fatalf("the upload answered %d %s", answer.Code, answer.Body)
	}
	var listed struct {
		Files []File `json:"files"`
	}
	fixture.call(http.MethodGet, "/files", "", &listed)
	if len(listed.Files) != 1 || listed.Files[0].Name != "part.gcode" || listed.Files[0].Path != "/local/part.gcode" || listed.Files[0].TotalLayers != 2 || listed.Files[0].IsFolder {
		t.Fatalf("the files are %+v", listed.Files)
	}

	if answer := fixture.call(http.MethodPost, "/files/rename", `{"from":"/local/part.gcode","to":"/local/bracket.gcode"}`, nil); answer.Code != http.StatusOK {
		t.Fatalf("the rename answered %d %s", answer.Code, answer.Body)
	}
	var details struct {
		Details map[string]any `json:"details"`
	}
	if answer := fixture.call(http.MethodGet, "/files/details?path=/local/bracket.gcode", "", &details); answer.Code != http.StatusOK || details.Details["FileInfo"] == nil {
		t.Fatalf("the details answered %d %s", answer.Code, answer.Body)
	}
	if answer := fixture.call(http.MethodPost, "/print/start", `{"filename":"bracket.gcode"}`, nil); answer.Code != http.StatusOK {
		t.Fatalf("the start answered %d %s", answer.Code, answer.Body)
	}
	fixture.call(http.MethodPost, "/print/stop", "", nil)
	fixture.until(printer.PhaseStopped)

	if answer := fixture.call(http.MethodPost, "/files/delete", `{"paths":["/local/bracket.gcode"]}`, nil); answer.Code != http.StatusOK {
		t.Fatalf("the delete answered %d %s", answer.Code, answer.Body)
	}
	fixture.call(http.MethodGet, "/files", "", &listed)
	if len(listed.Files) != 0 {
		t.Fatalf("the files are %+v", listed.Files)
	}

	if answer := fixture.upload("a%2Fb.gcode", content); answer.Code != http.StatusUnprocessableEntity {
		t.Errorf("an upload named as a path answered %d %s", answer.Code, answer.Body)
	}
	model := simulation.New(nil)
	model.Inject(simulation.FaultCorruptUpload)
	if answer := startHosted(t, model, 0).upload("part.gcode", content); answer.Code != http.StatusConflict || !strings.Contains(answer.Body.String(), "MD5") {
		t.Fatalf("a corrupt upload answered %d %s", answer.Code, answer.Body)
	}
}

func TestThePrintersHistoryComesNewestFirst(t *testing.T) {
	fixture := startHosted(t, simulation.New(map[string]int{"first.gcode": 1, "second.gcode": 50}), 0)
	fixture.startPrint("first.gcode")
	fixture.until(printer.PhaseComplete)
	fixture.startPrint("second.gcode")
	fixture.until(printer.PhasePrinting)
	fixture.call(http.MethodPost, "/print/stop", "", nil)
	fixture.until(printer.PhaseStopped)

	var history struct {
		Tasks []Task `json:"tasks"`
	}
	fixture.call(http.MethodGet, "/history", "", &history)
	if len(history.Tasks) != 2 || history.Tasks[0].Filename != "second.gcode" || history.Tasks[0].Outcome != "stopped" ||
		history.Tasks[1].Filename != "first.gcode" || history.Tasks[1].Outcome != "complete" || history.Tasks[1].TotalLayers != 1 {
		t.Fatalf("got %+v", history.Tasks)
	}
	fixture.call(http.MethodGet, "/history?limit=1", "", &history)
	if len(history.Tasks) != 1 || history.Tasks[0].Filename != "second.gcode" {
		t.Fatalf("with a limit of one got %+v", history.Tasks)
	}
	if answer := fixture.call(http.MethodPost, "/history/delete", `{"task_ids":["`+history.Tasks[0].TaskID+`"]}`, nil); answer.Code != http.StatusOK {
		t.Fatalf("the delete answered %d %s", answer.Code, answer.Body)
	}
	fixture.call(http.MethodGet, "/history", "", &history)
	if len(history.Tasks) != 1 || history.Tasks[0].Filename != "first.gcode" {
		t.Fatalf("after the delete got %+v", history.Tasks)
	}
}

func TestSettingsChangeWhatIsNamedAndKeepTheRest(t *testing.T) {
	fixture := startHosted(t, simulation.New(nil), 0)
	steps := []string{
		`{"model_fan_percent":80,"chamber_fan_percent":30}`,
		`{"auxiliary_fan_percent":50,"nozzle_target_celsius":215,"is_light_on":true}`,
		`{"bed_target_celsius":60,"speed_percent":130}`,
	}
	for _, body := range steps {
		if answer := fixture.call(http.MethodPost, "/machine/settings", body, nil); answer.Code != http.StatusOK {
			t.Fatalf("%s answered %d %s", body, answer.Code, answer.Body)
		}
	}
	var status Status
	fixture.call(http.MethodGet, "/status", "", &status)
	if status.FansPercent != (Fans{Model: 80, Auxiliary: 50, Chamber: 30}) || status.Temperatures.Nozzle.Target != 215 ||
		status.Temperatures.Bed.Target != 60 || !status.IsLightOn || status.SpeedPercent != 130 {
		t.Fatalf("got %+v", status)
	}
	for _, body := range []string{`{}`, `{"model_fan_percent":101}`, `{"nozzle_target_celsius":-1}`, `{"wings":true}`} {
		if answer := fixture.call(http.MethodPost, "/machine/settings", body, nil); answer.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s answered %d %s", body, answer.Code, answer.Body)
		}
	}
}

func TestAnAxisMovesOnlyWhileNoJobIsUnderway(t *testing.T) {
	fixture := startHosted(t, simulation.New(map[string]int{"part.gcode": 30}), 0)
	for path, body := range map[string]string{"/machine/move": `{"axis":"Z","distance_millimetres":-5}`, "/machine/home": `{"axes":"XYZ"}`} {
		if answer := fixture.call(http.MethodPost, path, body, nil); answer.Code != http.StatusOK {
			t.Errorf("%s on an idle printer answered %d %s", path, answer.Code, answer.Body)
		}
	}
	if answer := fixture.call(http.MethodPost, "/machine/move", `{"axis":"W","distance_millimetres":1}`, nil); answer.Code != http.StatusUnprocessableEntity {
		t.Errorf("an axis the printer does not have answered %d", answer.Code)
	}
	// A start would wait for the Home sent above; this printer reports no end.
	fixture = startHosted(t, simulation.New(map[string]int{"part.gcode": 30}), 0)
	fixture.startPrint("part.gcode")
	sent := len(fixture.link.Sent)
	for path, body := range map[string]string{"/machine/move": `{"axis":"Z","distance_millimetres":-5}`, "/machine/home": `{"axes":"XYZ"}`} {
		if answer := fixture.call(http.MethodPost, path, body, nil); answer.Code != http.StatusConflict {
			t.Errorf("%s during a print answered %d %s", path, answer.Code, answer.Body)
		}
	}
	if len(fixture.link.Sent) != sent {
		t.Fatalf("the guarded commands were sent: %v", fixture.link.Sent[sent:])
	}
}

func TestTheFeederAndThePowerLossAnswer(t *testing.T) {
	fixture := startHosted(t, simulation.New(nil), 0)
	var materials Materials
	if answer := fixture.call(http.MethodGet, "/materials", "", &materials); answer.Code != http.StatusOK || len(materials.Feeders) != 1 || len(materials.Feeders[0].Trays) != 2 {
		t.Fatalf("answered %d %s", answer.Code, answer.Body)
	}
	if loaded := materials.Feeders[0].Trays[0]; loaded.State != "in-use" || !loaded.IsActive || loaded.FilamentType != "PLA" || loaded.NozzleMaximumCelsius != 230 {
		t.Fatalf("the loaded tray reads %+v", loaded)
	}
	if answer := fixture.call(http.MethodPost, "/machine/power-loss", `{"action":"resume"}`, nil); answer.Code != http.StatusOK {
		t.Fatalf("answered %d %s", answer.Code, answer.Body)
	}
	if answer := fixture.call(http.MethodPost, "/machine/power-loss", `{"action":"shrug"}`, nil); answer.Code != http.StatusUnprocessableEntity {
		t.Fatalf("answered %d %s", answer.Code, answer.Body)
	}
}

func TestTheCameraGivesAPictureAndTheVideo(t *testing.T) {
	fixture := startHosted(t, simulation.New(nil), 0)
	snapshot := fixture.call(http.MethodGet, "/camera/snapshot", "", nil)
	if snapshot.Code != http.StatusOK || snapshot.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(snapshot.Body.Bytes(), simulation.Frame) {
		t.Fatalf("the snapshot answered %d %s with %d bytes", snapshot.Code, snapshot.Header().Get("Content-Type"), snapshot.Body.Len())
	}
	video := fixture.call(http.MethodGet, "/camera/stream", "", nil)
	if video.Code != http.StatusOK || !strings.HasPrefix(video.Header().Get("Content-Type"), "multipart/x-mixed-replace") || !bytes.Contains(video.Body.Bytes(), simulation.Frame) {
		t.Fatalf("the video answered %d %s with %d bytes", video.Code, video.Header().Get("Content-Type"), video.Body.Len())
	}

	without := start(t, nil)
	if answer := without.call(http.MethodGet, "/camera/snapshot", "", nil); answer.Code != http.StatusNotImplemented {
		t.Fatalf("a server with no camera answered %d", answer.Code)
	}
}

// The first accepted start on 2026-12-22, including the interval after
// Stop on the printer's screen. The last task was still the previous job.
func TestPreparationWithoutWork(t *testing.T) {
	state := printer.State{Job: printer.Job{TaskID: "past", Outcome: printer.OutcomeComplete}}
	report := sdcp.Status{MachineStates: []sdcp.MachineState{sdcp.MachinePrinting}}
	for _, point := range []struct {
		stamp   string
		stalled bool
	}{
		{"20:21:49.299833625", false}, {"20:22:49.275795571", false}, {"20:22:55.32140742", true}, {"20:24:25.311566686", true},
	} {
		at, err := time.Parse(time.RFC3339Nano, "2026-12-22T"+point.stamp+"Z")
		if err != nil {
			t.Fatal(err)
		}
		state, _ = printer.Observe(state, at, report)
		got := statusOf(state, at)
		if got.Phase != printer.PhasePreparing || got.Job != nil || got.PreparationStalled != point.stalled {
			t.Fatalf("%s: %+v", point.stamp, got)
		}
	}
	for _, change := range []func(*sdcp.Status){func(s *sdcp.Status) { s.Position.X = 236.5 }, func(s *sdcp.Status) { s.BedTarget = 60 }, func(s *sdcp.Status) { s.Print.Status = sdcp.PrintPreheating }} {
		next := report
		change(&next)
		got, _ := printer.Observe(state, state.ObservedAt.Add(time.Second), next)
		if got.PreparationStalled() {
			t.Fatal("missed activity")
		}
	}
	offline, _ := printer.Disconnect(state, state.ObservedAt)
	back, _ := printer.Observe(offline, state.ObservedAt.Add(time.Minute), report)
	if offline.PreparationStalled() || back.PreparationStalled() {
		t.Fatal("counted a disconnect as evidence")
	}
}
