package camera

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
)

var ctx = context.Background()

// requester sends a command straight to the host's simulated printer.
type requester struct {
	host *simulation.Host
	sent []sdcp.Command
}

func (requester *requester) Send(_ context.Context, command sdcp.Command, parameters any) (response sdcp.Response, err error) {
	requester.sent = append(requester.sent, command)
	requester.host.With(func(printer *simulation.Printer) {
		link := simulation.Link{Printer: printer, Now: time.Now, Deliver: func(time.Time, sdcp.Message) {}}
		response, err = link.Request(ctx, command, parameters)
	})
	return response, err
}

func TestTheCameraServesNothingUntilTheStreamIsEnabled(t *testing.T) {
	host := simulation.NewHost(simulation.New(nil))
	defer host.Close()

	// What the old server did: read the camera's address and nothing else.
	response, err := http.Get("http://" + host.Address() + "/video")
	if err != nil {
		t.Fatal(err)
	}
	_, err = FirstFrame(response.Body, response.Header.Get("Content-Type"))
	response.Body.Close()
	if !errors.Is(err, ErrNoFrame) {
		t.Fatalf("an address nobody enabled gave %v", err)
	}

	requester := &requester{host: host}
	frame, err := Camera{Requester: requester}.Snapshot(ctx)
	if err != nil || !bytes.Equal(frame, simulation.Frame) {
		t.Fatalf("got %d bytes %v", len(frame), err)
	}
	if len(requester.sent) != 1 || requester.sent[0] != sdcp.CommandVideoStream {
		t.Fatalf("sent %v", requester.sent)
	}
}

func TestOpenGivesTheStreamAsItIs(t *testing.T) {
	host := simulation.NewHost(simulation.New(nil))
	defer host.Close()
	stream, contentType, err := Camera{Requester: &requester{host: host}}.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	body, _ := io.ReadAll(stream)
	if contentType != "multipart/x-mixed-replace; boundary=--foo" || !bytes.Contains(body, simulation.Frame) {
		t.Fatalf("got %q and %d bytes", contentType, len(body))
	}
}

func part(contentType string, frame []byte) string {
	return "--foo\r\nContent-Type: " + contentType + "\r\n\r\n" + string(frame) + "\r\n--foo\r\n"
}

func TestFirstFrameTakesOnlyAJPEGFromAnMJPEGStream(t *testing.T) {
	jpeg := string(simulation.Frame)
	cases := []struct {
		name, contentType, body string
		fails                   string
	}{
		{"the printer's boundary, dashes and all", "multipart/x-mixed-replace; boundary=--foo", part("image/jpeg", simulation.Frame), ""},
		{"a boundary as the standard has it", "multipart/x-mixed-replace; boundary=foo", part("image/jpeg", simulation.Frame), ""},
		{"an empty stream", "multipart/x-mixed-replace; boundary=--foo", "", "no frame"},
		{"a page instead of a stream", "text/html", "<html>", "not an MJPEG stream"},
		{"a stream with no boundary", "multipart/x-mixed-replace", part("image/jpeg", simulation.Frame), "not an MJPEG stream"},
		{"a part that is not a JPEG", "multipart/x-mixed-replace; boundary=--foo", part("image/png", simulation.Frame), "not a JPEG"},
		{"a JPEG that is cut short", "multipart/x-mixed-replace; boundary=--foo", part("image/jpeg", []byte(jpeg[:4])), "no frame"},
	}
	for _, test := range cases {
		frame, err := FirstFrame(strings.NewReader(test.body), test.contentType)
		if test.fails == "" {
			if err != nil || string(frame) != jpeg {
				t.Errorf("%s: got %d bytes %v", test.name, len(frame), err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), test.fails) {
			t.Errorf("%s: got %v, want an error with %q", test.name, err, test.fails)
		}
	}
}

func FuzzFirstFrame(f *testing.F) {
	f.Add("multipart/x-mixed-replace; boundary=--foo", []byte(part("image/jpeg", simulation.Frame)))
	f.Add("text/html", []byte("<html>"))
	f.Fuzz(func(t *testing.T, contentType string, body []byte) {
		frame, err := FirstFrame(bytes.NewReader(body), contentType)
		if err == nil && !isJPEG(frame) {
			t.Fatalf("a frame that is not a JPEG was returned: %x", frame)
		}
	})
}
