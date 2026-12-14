package sdcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const mainboardID = "0123456789abcdef0000000000000000"

func recorded(t *testing.T, name string) []byte {
	t.Helper()
	payload, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func decodeAs[M Message](t *testing.T, name string) M {
	t.Helper()
	message, err := Decode(recorded(t, name))
	if err != nil {
		t.Fatal(err)
	}
	typed, ok := message.(M)
	if !ok {
		t.Fatalf("%s decoded as %T", name, message)
	}
	return typed
}

func TestRequestEncodesAsThePrinterExpects(t *testing.T) {
	encoded, err := Request{
		Command:     CommandListFiles,
		Parameters:  map[string]string{"Url": "/local"},
		MessageID:   "m1",
		RequestID:   "r1",
		MainboardID: mainboardID,
		SentAt:      time.Unix(1797106325, 0),
	}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"Id":"m1","Data":{"Cmd":258,"Data":{"Url":"/local"},"RequestID":"r1","MainboardID":"` + mainboardID +
		`","TimeStamp":1797106325000,"From":1},"Topic":"sdcp/request/` + mainboardID + `"}`
	if string(encoded) != want {
		t.Fatalf("got  %s\nwant %s", encoded, want)
	}
}

func TestRequestWithoutParametersSendsAnEmptyObject(t *testing.T) {
	encoded, err := Request{Command: CommandStatus, RequestID: "r1", MainboardID: mainboardID}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Data struct {
			Data json.RawMessage `json:"Data"`
		} `json:"Data"`
	}
	if err := json.Unmarshal(encoded, &envelope); err != nil {
		t.Fatal(err)
	}
	if string(envelope.Data.Data) != "{}" {
		t.Fatalf("parameters are %s", envelope.Data.Data)
	}
}

func TestRequestNeedsItsIdentityButNotTheMainboards(t *testing.T) {
	encoded, err := (Request{RequestID: "r1"}).Encode()
	if err != nil || !strings.Contains(string(encoded), `"Topic":"sdcp/request/"`) {
		t.Fatalf("got %s %v", encoded, err)
	}
	if _, err := (Request{MainboardID: mainboardID}).Encode(); !errors.Is(err, ErrMissingRequestID) {
		t.Fatalf("got %v", err)
	}
}

func TestDecodeStatus(t *testing.T) {
	report := decodeAs[StatusReport](t, "status_preparing.json")
	want := Status{
		MachineStates:      []MachineState{MachinePrinting},
		Print:              PrintInfo{Status: 16, SpeedPercent: 100},
		NozzleTemperature:  205.87563435572258,
		NozzleTarget:       250,
		BedTemperature:     44.2987792562702,
		BedTarget:          60,
		ChamberTemperature: 19.5402784024921,
		Position:           Position{X: 202, Y: 264.5, Z: 14.36},
		Light:              Light{On: true},
		FeederConnected:    true,
	}
	if report.MainboardID != mainboardID || !reflect.DeepEqual(report.Status, want) {
		t.Fatalf("got %+v", report)
	}
}

func TestDecodeAttributes(t *testing.T) {
	attributes := decodeAs[AttributesReport](t, "attributes.json").Attributes
	if attributes.FirmwareVersion != "V1.4.49" || attributes.MainboardID != mainboardID ||
		!attributes.CameraConnected || attributes.MaximumVideoStreams != 4 || attributes.VideoStreams != 0 ||
		attributes.RemainingBytes != 5547528192 {
		t.Fatalf("got %+v", attributes)
	}
}

func TestDecodeResponse(t *testing.T) {
	response := decodeAs[Response](t, "response_status.json")
	if response.Command != CommandStatus || response.Acknowledgement != Accepted ||
		response.RequestID != "609347095dfe42fc81a32fa6c77f6bee" || response.MainboardID != mainboardID {
		t.Fatalf("got %+v", response)
	}
}

func TestDecodeTrimsTheStrayByteAfterARequestID(t *testing.T) {
	frame := `{"Data":{"Cmd":0,"Data":{"Ack":0},"RequestID":"abc\u0001"},"Topic":"sdcp/response/` + mainboardID + `"}`
	message, err := Decode([]byte(frame))
	if err != nil {
		t.Fatal(err)
	}
	if response := message.(Response); response.RequestID != "abc" || response.MainboardID != mainboardID {
		t.Fatalf("got %+v", response)
	}
}

func TestResponseFiles(t *testing.T) {
	files, err := decodeAs[Response](t, "response_file_list.json").Files()
	if err != nil {
		t.Fatal(err)
	}
	want := []File{
		{Path: "/local/part-1.gcode", Kind: KindFile, CreatedAt: 1797105515, Bytes: 1978781, TotalLayers: 21},
		{Path: "/local/part-2.gcode", Kind: KindFile, CreatedAt: 1796843006, Bytes: 710837, TotalLayers: 50},
	}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("got %+v", files)
	}
}

func TestResponseHistoryAndTasks(t *testing.T) {
	taskIDs, err := decodeAs[Response](t, "response_history.json").HistoryTaskIDs()
	if err != nil || len(taskIDs) != 2 || taskIDs[0] != "6c453c37-0854-43cd-9c9e-d561cf42d9d9" {
		t.Fatalf("got %v, %v", taskIDs, err)
	}
	tasks, err := decodeAs[Response](t, "response_task_details.json").Tasks()
	if err != nil || len(tasks) != 1 {
		t.Fatalf("got %v, %v", tasks, err)
	}
	task := tasks[0]
	if task.ID != taskIDs[0] || task.FilePath != "/local/part-1.gcode" || task.Status != TaskStopped ||
		task.BeganAt != 1796835389 || task.EndedAt != 1797106220 || task.Slice.TotalLayers != 65 {
		t.Fatalf("got %+v", task)
	}
}

func TestResponseReadsOnlyItsOwnCommand(t *testing.T) {
	if _, err := decodeAs[Response](t, "response_history.json").Files(); err == nil {
		t.Fatal("a history response was read as a file list")
	}
}

func TestRefusedResponseSaysWhy(t *testing.T) {
	response := Response{Command: CommandVideoStream, Acknowledgement: 1}
	_, err := response.VideoURL()
	if err == nil || err.Error() != "sdcp: video-stream refused: the limit of open video streams is reached" {
		t.Fatalf("got %v", err)
	}
	if got := Refusal(CommandStartPrint, 2); got != "the file was not found" {
		t.Fatalf("got %q", got)
	}
	if got := Refusal(CommandPausePrint, 9); got != "the printer answered 9" {
		t.Fatalf("got %q", got)
	}
}

func TestDecodeErrorAndNotice(t *testing.T) {
	message, err := Decode([]byte(`{"Data":{"Data":{"ErrorCode":2},"MainboardID":"m"},"Topic":"sdcp/error/m"}`))
	if err != nil || message != (ErrorReport{MainboardID: "m", Code: "2"}) {
		t.Fatalf("got %+v, %v", message, err)
	}
	message, err = Decode([]byte(`{"Data":{"Data":{"Message":"synced","Type":1},"MainboardID":"m"},"Topic":"sdcp/notice/m"}`))
	if err != nil || message != (Notice{MainboardID: "m", Kind: 1, Text: "synced"}) {
		t.Fatalf("got %+v, %v", message, err)
	}
}

func TestDecodeRefusesWhatItDoesNotKnow(t *testing.T) {
	if _, err := Decode([]byte(`{"Topic":"sdcp/other/m"}`)); !errors.Is(err, ErrUnknownTopic) {
		t.Fatalf("got %v", err)
	}
	if _, err := Decode([]byte(`not json`)); err == nil {
		t.Fatal("decoded text that is not JSON")
	}
	if _, err := Decode([]byte(`{"Status":{},"Topic":"sdcp/status/m"}`)); err == nil {
		t.Fatal("decoded a status with no machine state")
	}
	if _, err := Decode([]byte(`{"Data":{"Cmd":0,"Data":{}},"Topic":"sdcp/response/m"}`)); err == nil {
		t.Fatal("decoded a response with no acknowledgement")
	}
}

func TestPositionAndFlagRoundTrip(t *testing.T) {
	encoded, err := json.Marshal(struct {
		Position Position
		Flag     Flag
	}{Position{X: 1, Y: 2.5, Z: 3.255}, true})
	if err != nil || string(encoded) != `{"Position":"1,2.5,3.255","Flag":1}` {
		t.Fatalf("got %s, %v", encoded, err)
	}
	var position Position
	if err := json.Unmarshal([]byte(`"1,2"`), &position); err == nil {
		t.Fatal("decoded a position with two parts")
	}
}

func TestDecodeDiscovery(t *testing.T) {
	discovery, err := DecodeDiscovery(recorded(t, "discovery.json"))
	if err != nil || discovery.MainboardID != mainboardID || discovery.FirmwareVersion != "V1.4.49" {
		t.Fatalf("got %+v, %v", discovery, err)
	}
	if _, err := DecodeDiscovery([]byte(`{"Data":{}}`)); err == nil {
		t.Fatal("decoded a discovery answer with no mainboard identity")
	}
}

func TestEveryCommandHasAName(t *testing.T) {
	if !CommandSetStatus.Known() || CommandSetStatus.Name() != "set-status" {
		t.Fatal("set-status is not named")
	}
	if Command(999).Known() || Command(999).Name() != "unknown" {
		t.Fatal("999 is named")
	}
}

func TestParametersEncodeAsThePrintersOwnPageSendsThem(t *testing.T) {
	nozzle, speed := 215.0, 130
	cases := []struct {
		parameters any
		want       string
	}{
		{StartPrint{Path: LocalPath("part.gcode"), BedLeveling: true}, `{"Filename":"/local/part.gcode","StartLayer":0,"Calibration_switch":1,"PrintPlatformType":0,"Tlp_Switch":0,"slot_map":[]}`},
		{StartPrint{Path: "/local/a.gcode", Slots: []Slot{{ColorIndex: 1, TrayID: 2}}}, `{"Filename":"/local/a.gcode","StartLayer":0,"Calibration_switch":0,"PrintPlatformType":0,"Tlp_Switch":0,"slot_map":[{"t":1,"canvas_id":0,"tray_id":2}]}`},
		{InDirectory{Path: LocalDirectory}, `{"Url":"/local"}`},
		{DeleteFiles{Paths: []string{"/local/a.gcode"}}, `{"FileList":["/local/a.gcode"]}`},
		{RenameFile{From: "/local/a.gcode", To: "/local/b.gcode"}, `{"SrcPath":"/local/a.gcode","TargetPath":"/local/b.gcode"}`},
		{TaskIDs{IDs: []string{"t1"}}, `{"Id":["t1"]}`},
		{VideoStream{Enable: true}, `{"Enable":1}`},
		{MoveAxis{Axis: "X", Step: -10}, `{"Axis":"X","Step":-10}`},
		{HomeAxis{Axes: "XYZ"}, `{"Axis":"XYZ"}`},
		{SetStatus{NozzleTarget: &nozzle}, `{"TempTargetNozzle":215}`},
		{SetStatus{SpeedPercent: &speed, Fans: &FanSpeeds{Model: 80}}, `{"TargetFanSpeed":{"ModelFan":80,"AuxiliaryFan":0,"BoxFan":0},"PrintSpeedPct":130}`},
		{SetStatus{Light: &Light{On: true}}, `{"LightStatus":{"SecondLight":1,"RgbLight":[0,0,0]}}`},
		{PowerLossAction{Resume: true}, `{"action":1}`},
	}
	for _, test := range cases {
		encoded, err := json.Marshal(test.parameters)
		if err != nil || string(encoded) != test.want {
			t.Errorf("%T: got %s %v, want %s", test.parameters, encoded, err, test.want)
		}
	}
	for name, want := range map[string]string{"part.gcode": "/local/part.gcode", "/local/part.gcode": "/local/part.gcode", " a/b/c.gcode ": "/local/c.gcode"} {
		if got := LocalPath(name); got != want {
			t.Errorf("LocalPath(%q) = %q, want %q", name, got, want)
		}
	}
}

// Read from the printer on 2026-12-12: a finished task with no video.
const recordedHistoryTask = `{"AlreadyPrintLayer":0,"BeginTime":1796835389,"EndTime":1797107206,"ErrorStatusReason":0,"MD5":"afd27d8979d58e8f9f4342ab600db83b","SliceInformation":{"layer_height":0,"model_size_x":0,"model_size_y":0,"model_size_z":0,"print_time":0,"total_layer_numbers":65},"TaskId":"6c453c37-0854-43cd-9c9e-d561cf42d9d9","TaskName":"/local/airpods-dock-usbc-test-pla.gcode","TaskStatus":3,"TimeLapseVideoStatus":4,"TimeLapseVideoUrl":"/local/airpods-dock-usbc-test-pla.gcode"}`

func TestARecordedHistoryTaskDecodes(t *testing.T) {
	var task Task
	if err := json.Unmarshal([]byte(recordedHistoryTask), &task); err != nil {
		t.Fatal(err)
	}
	if task.TimeLapseStatus == TimeLapseRecorded || task.TimeLapseStatus != 4 {
		t.Fatalf("the time-lapse status is %d", task.TimeLapseStatus)
	}
}

func TestAStatusReadDuringAPrintDecodes(t *testing.T) {
	report := decodeAs[StatusReport](t, "status_printing.json")
	print := report.Status.Print
	if print.Status != PrintPrinting || print.CurrentLayer != 14 || print.TotalLayers != 227 || print.ElapsedSeconds < 129 || print.ElapsedSeconds > 130 || print.TotalSeconds != 1457 {
		t.Fatalf("got %+v", print)
	}
}

func TestResponseMaterials(t *testing.T) {
	materials, err := decodeAs[Response](t, "response_materials.json").Materials()
	if err != nil {
		t.Fatal(err)
	}
	if materials.ActiveFeederID != 0 || materials.ActiveTrayID != 1 || !materials.AutoRefill || len(materials.Feeders) != 1 {
		t.Fatalf("got %+v", materials)
	}
	feeder := materials.Feeders[0]
	want := Tray{
		ID: 1, Status: TrayInUse, FilamentType: "PLA", FilamentName: "PLA Basic", Brand: "Generic", Color: "#FFFFFF",
		NozzleMinimumTemperature: 190, NozzleMaximumTemperature: 230,
	}
	if !feeder.Connected || len(feeder.Trays) != 4 || feeder.Trays[1] != want || feeder.Trays[0].Status != TrayNotLoaded {
		t.Fatalf("got %+v", feeder)
	}
}
