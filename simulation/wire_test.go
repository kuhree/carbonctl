package simulation

import (
	"bytes"
	"image/jpeg"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

func request(t *testing.T, command sdcp.Command, parameters any) []byte {
	t.Helper()
	frame, err := sdcp.Request{
		Command: command, Parameters: parameters, RequestID: "r1", MainboardID: MainboardID, SentAt: time.Unix(1, 0),
	}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func TestHandleAnswersAsThePrinterDoes(t *testing.T) {
	printer := New(map[string]int{"part.gcode": 2})
	if frames := printer.Handle([]byte("ping")); len(frames) != 1 || string(frames[0]) != "pong" {
		t.Fatalf("heartbeat answered %q", frames)
	}
	frames := printer.Handle(request(t, sdcp.CommandListFiles, map[string]string{"Url": "/local"}))
	message, err := sdcp.Decode(frames[0])
	if err != nil {
		t.Fatal(err)
	}
	files, err := message.(sdcp.Response).Files()
	if err != nil || len(files) != 1 || files[0].Path != "/local/part.gcode" {
		t.Fatalf("got %+v, %v", files, err)
	}
	frames = printer.Handle(request(t, sdcp.CommandStartPrint, map[string]any{"Filename": "/local/part.gcode"}))
	if len(frames) != 2 {
		t.Fatalf("start answered %d frames", len(frames))
	}
	status, err := sdcp.Decode(frames[1])
	if err != nil || status.(sdcp.StatusReport).Status.Print.TaskID != "task-1" {
		t.Fatalf("got %+v, %v", status, err)
	}
}

func TestHandleFaults(t *testing.T) {
	printer := New(nil)
	printer.Inject(FaultStrayByte)
	frames := printer.Handle(request(t, sdcp.CommandStatus, nil))
	message, err := sdcp.Decode(frames[0])
	if err != nil || message.(sdcp.Response).RequestID != "r1" {
		t.Fatalf("got %+v, %v", message, err)
	}
	printer.Inject(FaultNoReply)
	if frames := printer.Handle(request(t, sdcp.CommandStatus, nil)); frames != nil {
		t.Fatalf("a swallowed request answered %q", frames)
	}
}

func TestARequestThatNamesNoMainboardIsAnsweredAndOneForAnotherIsNot(t *testing.T) {
	printer := New(nil)
	frame := func(mainboardID string) []byte {
		encoded, err := sdcp.Request{Command: sdcp.CommandStatus, RequestID: "r1", MainboardID: mainboardID, SentAt: time.Unix(1, 0)}.Encode()
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	answers := printer.Handle(frame(""))
	if len(answers) != 2 {
		t.Fatalf("a request that names no mainboard got %d frames", len(answers))
	}
	message, err := sdcp.Decode(answers[0])
	if response, ok := message.(sdcp.Response); err != nil || !ok || response.MainboardID != MainboardID {
		t.Fatalf("the answer does not name the mainboard: %+v %v", message, err)
	}
	if answers := printer.Handle(frame("another")); answers != nil {
		t.Fatalf("a request for another mainboard got %d frames", len(answers))
	}
}

func TestTheCameraFrameIsAPictureABrowserCanDraw(t *testing.T) {
	picture, err := jpeg.Decode(bytes.NewReader(Frame))
	if err != nil {
		t.Fatal(err)
	}
	if size := picture.Bounds().Size(); size.X != frameWidth || size.Y != frameHeight {
		t.Fatalf("the frame is %v", size)
	}
}
