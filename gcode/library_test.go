package gcode

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/session"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
)

// hosted sends commands to the printer the host serves.
type hosted struct {
	host *simulation.Host
	down bool
}

func (hosted *hosted) Send(ctx context.Context, command sdcp.Command, parameters any) (response sdcp.Response, err error) {
	if hosted.down {
		return response, session.ErrNotConnected
	}
	hosted.host.With(func(printer *simulation.Printer) {
		link := &simulation.Link{Printer: printer, Now: func() time.Time { return epoch }, Deliver: func(time.Time, sdcp.Message) {}}
		response, err = link.Request(ctx, command, parameters)
	})
	return response, err
}

type counting struct{ reads atomic.Int64 }

func (counting *counting) RoundTrip(request *http.Request) (*http.Response, error) {
	counting.reads.Add(1)
	return http.DefaultTransport.RoundTrip(request)
}

type fixture struct {
	library *Library
	printer *hosted
	http    *counting
	// slept is what the reads waited, on a clock that only the waits move.
	slept time.Duration
	mutex sync.Mutex
}

func start(t *testing.T, model *simulation.Printer) *fixture {
	t.Helper()
	host := simulation.NewHost(model)
	t.Cleanup(host.Close)
	fixture := &fixture{printer: &hosted{host: host}, http: &counting{}}
	library, err := New(Config{
		Store: open(t, t.TempDir(), epoch), Printer: fixture.printer, BaseURL: "http://" + host.Address(),
		HTTP: &http.Client{Transport: fixture.http}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time {
			fixture.mutex.Lock()
			defer fixture.mutex.Unlock()
			return epoch.Add(fixture.slept)
		},
		Sleep: func(_ context.Context, duration time.Duration) {
			fixture.mutex.Lock()
			defer fixture.mutex.Unlock()
			fixture.slept += duration
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.library = library
	return fixture
}

func withFile(name, content string) *simulation.Printer {
	model := simulation.New(nil)
	model.AddFile(name, []byte(content), epoch)
	return model
}

func text(content Content) (string, error) {
	defer content.Close()
	unzipped, err := gzip.NewReader(content.Compressed)
	if err != nil {
		return "", err
	}
	read, err := io.ReadAll(unzipped)
	return string(read), err
}

func (fixture *fixture) get(filePath string) (string, error) {
	content, err := fixture.library.Get(context.Background(), filePath, noTime)
	if err != nil {
		return "", err
	}
	return text(content)
}

func TestAFileIsReadOnceAndNoFasterThanTheLimit(t *testing.T) {
	content := strings.Repeat("G1 X1 Y1\n", (2<<20)/9)
	name := "a part #1?.gcode"
	fixture := start(t, withFile(name, content))
	var readers sync.WaitGroup
	for range 3 {
		readers.Go(func() {
			if got, err := fixture.get("/local/" + name); err != nil || got != content {
				t.Errorf("got %d bytes, %v", len(got), err)
			}
		})
	}
	readers.Wait()
	if reads := fixture.http.reads.Load(); reads != 1 {
		t.Errorf("the printer was read %d times", reads)
	}
	least := time.Duration(len(content)) * time.Second / ReadBytesPerSecondMaximum
	if fixture.slept < least-time.Millisecond || fixture.slept > least+time.Second {
		t.Errorf("waited %v for %d bytes, want %v", fixture.slept, len(content), least)
	}
}

func TestABadAnswerIsNotKept(t *testing.T) {
	cases := []struct {
		name  string
		model func() *simulation.Printer
		want  error
	}{
		{"wrong size", func() *simulation.Printer {
			model := withFile("a.gcode", "G1 X1\n")
			model.Inject(simulation.FaultShortDownload)
			return model
		}, errWrongSize},
		{"a web page", func() *simulation.Printer {
			model := withFile("a.gcode", "G1 X1\n")
			model.Inject(simulation.FaultWebPageDownload)
			return model
		}, errHTML},
		{"not found", func() *simulation.Printer { return simulation.New(map[string]int{"a.gcode": 1}) }, ErrNotKept},
		{"not listed", func() *simulation.Printer { return simulation.New(nil) }, ErrNotKept},
	}
	for _, test := range cases {
		fixture := start(t, test.model())
		if _, err := fixture.get("a.gcode"); !errors.Is(err, test.want) {
			t.Errorf("%s: got %v", test.name, err)
		}
		if kept := copies(t, fixture.library.config.Store); len(kept) != 0 {
			t.Errorf("%s: kept %+v", test.name, kept)
		}
	}
}

func TestAKeptCopyServesWhenThePrinterCannot(t *testing.T) {
	fixture := start(t, simulation.New(nil))
	fixture.printer.down = true
	if _, err := fixture.get("a.gcode"); !errors.Is(err, ErrUnreachable) || !errors.Is(err, session.ErrNotConnected) {
		t.Fatalf("got %v", err)
	}
	if err := fixture.library.Keep(context.Background(), "a.gcode", strings.NewReader("old")); err != nil {
		t.Fatal(err)
	}
	if got, err := fixture.get("a.gcode"); got != "old" {
		t.Fatalf("got %q %v", got, err)
	}
	// The printer lists a newer file and its web server does not answer.
	fixture.printer.down = false
	fixture.printer.host.With(func(printer *simulation.Printer) {
		printer.AddFile("a.gcode", []byte("newer"), epoch.Add(time.Hour))
	})
	fixture.library.config.BaseURL = "http://127.0.0.1:1"
	if got, err := fixture.get("a.gcode"); got != "old" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := fixture.get("/usb/a.gcode"); !errors.Is(err, ErrPath) {
		t.Fatalf("got %v", err)
	}
}
