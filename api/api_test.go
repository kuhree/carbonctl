package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"hash/fnv"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/service"
	"git.kuhree.com/kuhree.com/carbonctl/session"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

var update = flag.Bool("update", false, "rewrite openapi.json from the code")

var epoch = time.Unix(1797100000, 0).UTC()

type fixture struct {
	t        *testing.T
	api      *API
	service  *service.Service
	link     *simulation.Link
	now      time.Time
	patience time.Duration
}

func start(t *testing.T, files map[string]int) *fixture {
	t.Helper()
	fixture := &fixture{t: t, now: epoch}
	now := func() time.Time { return fixture.now }
	printerService, err := service.New(context.Background(), service.Config{
		Store: store.NewMemory(), Now: now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.service = printerService
	fixture.link = &simulation.Link{Printer: simulation.New(files), Now: now, Deliver: printerService.HandleMessage}
	printerService.SetRequester(fixture.link)
	fixture.api = New(Config{Source: printerService, Now: now})
	fixture.call(http.MethodPost, "/commands/0", `{}`, nil)
	return fixture
}

func (fixture *fixture) tick() {
	fixture.now = fixture.now.Add(time.Second)
	fixture.link.Tick()
}

// call makes one request and decodes a JSON answer into target when given.
func (fixture *fixture) call(method, path, body string, target any) *httptest.ResponseRecorder {
	fixture.t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	// A request may wait for a Home this fixture's still clock never ends.
	if fixture.patience > 0 {
		ctx, cancel := context.WithTimeout(request.Context(), fixture.patience)
		defer cancel()
		request = request.WithContext(ctx)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	fixture.api.ServeHTTP(recorder, request)
	if target != nil {
		if err := json.Unmarshal(recorder.Body.Bytes(), target); err != nil {
			fixture.t.Fatalf("%s %s answered %d %s: %v", method, path, recorder.Code, recorder.Body, err)
		}
	}
	return recorder
}

// until ticks the printer until it is in the phase, and fails when it does
// not get there.
func (fixture *fixture) until(phase printer.Phase) {
	fixture.t.Helper()
	for range 20 {
		if fixture.service.State().Phase == phase {
			return
		}
		fixture.tick()
	}
	fixture.t.Fatalf("the printer is %s and never got to %s", fixture.service.State().Phase, phase)
}

func (fixture *fixture) startPrint(filename string) {
	fixture.t.Helper()
	if _, err := fixture.service.StartPrint(context.Background(), sdcp.StartPrint{Path: sdcp.LocalPath(filename)}); err != nil {
		fixture.t.Fatal(err)
	}
}

func TestTheCommittedDocumentIsWhatTheCodeGenerates(t *testing.T) {
	generated, err := New(Config{}).Describe()
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile("openapi.json", generated, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if !bytes.Equal(generated, Document) {
		t.Fatal("openapi.json is not what the code generates; run `go test ./api -update` and commit the file")
	}
}

func TestEveryOperationIsNamedAndDescribed(t *testing.T) {
	var document struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Summary     string `json:"summary"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(Document, &document); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for path, methods := range document.Paths {
		for method, operation := range methods {
			if operation.OperationID == "" || operation.Summary == "" || seen[operation.OperationID] {
				t.Errorf("%s %s: identity %q, summary %q", method, path, operation.OperationID, operation.Summary)
			}
			seen[operation.OperationID] = true
		}
	}
	if len(seen) == 0 {
		t.Fatal("the document has no operations")
	}
}

func TestStatusIsThePrintersWithTheReadingBesideIt(t *testing.T) {
	fixture := start(t, map[string]int{"part.gcode": 3})
	fixture.startPrint("part.gcode")
	fixture.until(printer.PhasePrinting)
	fixture.tick()
	fixture.now = fixture.now.Add(2 * time.Second)

	var status Status
	fixture.call(http.MethodGet, "/status", "", &status)
	if !status.IsConnected || status.Phase != printer.PhasePrinting || status.AgeSeconds != 2 {
		t.Fatalf("got %+v", status)
	}
	if status.Job == nil || status.Job.Filename != "part.gcode" || status.Job.CurrentLayer == 0 {
		t.Fatalf("job %+v", status.Job)
	}
	if !slices.Equal(status.MachineStates, []int{int(sdcp.MachinePrinting)}) || status.PrintStatus != int(sdcp.PrintPrinting) {
		t.Fatalf("the printer's own codes are %v and %d", status.MachineStates, status.PrintStatus)
	}
}

func TestBeforeThePrinterIsHeardTheStatusSaysSo(t *testing.T) {
	printerService, err := service.New(context.Background(), service.Config{Store: store.NewMemory()})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &fixture{t: t, api: New(Config{Source: printerService})}
	var status Status
	fixture.call(http.MethodGet, "/status", "", &status)
	if status.IsConnected || status.Phase != printer.PhaseUnknown || status.Job != nil || status.AgeSeconds != 0 {
		t.Fatalf("got %+v", status)
	}
}

func TestPauseResumeAndStopReachThePrinter(t *testing.T) {
	fixture := start(t, map[string]int{"part.gcode": 50})
	fixture.startPrint("part.gcode")
	fixture.until(printer.PhasePrinting)
	steps := []struct {
		path string
		want printer.Phase
	}{
		{"/print/pause", printer.PhasePaused},
		{"/print/resume", printer.PhasePrinting},
		{"/print/stop", printer.PhaseStopped},
	}
	for _, step := range steps {
		var result CommandResult
		if answer := fixture.call(http.MethodPost, step.path, "", &result); answer.Code != http.StatusOK || !result.IsAccepted || result.Before == result.Phase || result.Phase == "" {
			t.Fatalf("%s answered %d %s", step.path, answer.Code, answer.Body)
		}
		fixture.until(step.want)
	}
}

type problemBody struct {
	Status int    `json:"status"`
	Detail string `json:"detail"`
}

func TestWhatGoesWrongSaysWhoseFaultItWas(t *testing.T) {
	t.Run("a guard refuses: conflict, and nothing is sent", func(t *testing.T) {
		fixture := start(t, map[string]int{"part.gcode": 50})
		fixture.startPrint("part.gcode")
		fixture.tick()
		sent := len(fixture.link.Sent)
		var got problemBody
		answer := fixture.call(http.MethodPost, "/commands/401", `{"parameters":{"Axis":"X","Step":10}}`, &got)
		if answer.Code != http.StatusConflict || !strings.Contains(got.Detail, "move-axis") || len(fixture.link.Sent) != sent {
			t.Fatalf("answered %d %s, sent %v", answer.Code, answer.Body, fixture.link.Sent[sent:])
		}
	})
	t.Run("the printer refuses a typed operation: conflict", func(t *testing.T) {
		fixture := start(t, nil)
		var got problemBody
		answer := fixture.call(http.MethodPost, "/print/pause", "", &got)
		if answer.Code != http.StatusConflict || !strings.Contains(got.Detail, "the printer refused pause-print") {
			t.Fatalf("answered %d %s", answer.Code, answer.Body)
		}
	})
	t.Run("no raw start bypass", func(t *testing.T) {
		fixture := start(t, nil)
		var result CommandResult
		answer := fixture.call(http.MethodPost, "/commands/128", `{"parameters":{"Filename":"/local/missing.gcode"}}`, &result)
		if answer.Code != http.StatusConflict || result.IsAccepted {
			t.Fatalf("answered %d %s", answer.Code, answer.Body)
		}
	})
	t.Run("the printer is not connected: unavailable", func(t *testing.T) {
		fixture := start(t, nil)
		fixture.service.SetRequester(failing{session.ErrNotConnected})
		if answer := fixture.call(http.MethodPost, "/print/pause", "", nil); answer.Code != http.StatusServiceUnavailable {
			t.Fatalf("answered %d %s", answer.Code, answer.Body)
		}
	})
	t.Run("the printer does not answer: gateway timeout", func(t *testing.T) {
		fixture := start(t, nil)
		fixture.service.SetRequester(failing{context.DeadlineExceeded})
		if answer := fixture.call(http.MethodPost, "/print/pause", "", nil); answer.Code != http.StatusGatewayTimeout {
			t.Fatalf("answered %d %s", answer.Code, answer.Body)
		}
	})
	t.Run("a request that is not the API's: unprocessable", func(t *testing.T) {
		fixture := start(t, nil)
		if answer := fixture.call(http.MethodGet, "/events?limit=-1", "", nil); answer.Code != http.StatusUnprocessableEntity {
			t.Fatalf("answered %d %s", answer.Code, answer.Body)
		}
	})
}

type failing struct{ err error }

func (failing failing) Request(context.Context, sdcp.Command, any) (sdcp.Response, error) {
	return sdcp.Response{}, failing.err
}

func TestARawCommandCarriesThePrintersData(t *testing.T) {
	fixture := start(t, map[string]int{"a.gcode": 1, "b.gcode": 2})
	var result CommandResult
	fixture.call(http.MethodPost, "/commands/258", `{"parameters":{"Url":"/local"}}`, &result)
	data, _ := result.Data.(map[string]any)
	files, _ := data["FileList"].([]any)
	if result.Name != "list-files" || !result.IsAccepted || len(files) != 2 {
		t.Fatalf("got %+v", result)
	}
}

func TestEventsAndJobsComeFromTheStore(t *testing.T) {
	fixture := start(t, map[string]int{"part.gcode": 2})
	fixture.startPrint("part.gcode")
	for range 12 {
		fixture.tick()
	}
	var events struct {
		Records []store.Record `json:"records"`
	}
	fixture.call(http.MethodGet, "/events", "", &events)
	kinds := []printer.EventKind{}
	for _, record := range events.Records {
		kinds = append(kinds, record.Event.Kind)
	}
	for _, kind := range []printer.EventKind{printer.EventConnected, printer.EventJobStarted, printer.EventJobEnded} {
		if !slices.Contains(kinds, kind) {
			t.Fatalf("no %s among %v", kind, kinds)
		}
	}
	var newest struct {
		Records []store.Record `json:"records"`
	}
	fixture.call(http.MethodGet, "/events?newest=true&limit=1&task_id=task-1", "", &newest)
	if len(newest.Records) != 1 || newest.Records[0].Event.Kind != printer.EventJobEnded {
		t.Fatalf("got %+v", newest.Records)
	}
	var jobs struct {
		Jobs []printer.Job `json:"jobs"`
	}
	fixture.call(http.MethodGet, "/jobs", "", &jobs)
	if len(jobs.Jobs) != 1 || jobs.Jobs[0].Outcome != printer.OutcomeComplete {
		t.Fatalf("got %+v", jobs.Jobs)
	}
}

// streamEvent is one server-sent event as it is read off the wire.
type streamEvent struct{ name, id, data string }

func readEvents(t *testing.T, body io.Reader, count int) []streamEvent {
	t.Helper()
	var events []streamEvent
	var event streamEvent
	scanner := bufio.NewScanner(body)
	for len(events) < count && scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "id: "):
			event.id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "data: "):
			event.data = strings.TrimPrefix(line, "data: ")
		case line == "" && event.data != "":
			events = append(events, event)
			event = streamEvent{}
		}
	}
	if len(events) < count {
		t.Fatalf("the stream ended after %d of %d events: %v", len(events), count, scanner.Err())
	}
	return events
}

func TestTheStreamSendsTheStatusThenEveryChange(t *testing.T) {
	fixture := start(t, map[string]int{"part.gcode": 2})
	server := httptest.NewServer(fixture.api)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	open := func(path string) io.Reader {
		request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { response.Body.Close() })
		if mediaType := response.Header.Get("Content-Type"); mediaType != "text/event-stream" {
			t.Fatalf("the stream is %q", mediaType)
		}
		return response.Body
	}

	live := open("/events/stream")
	first := readEvents(t, live, 1)
	if first[0].name != "status" || !strings.Contains(first[0].data, `"phase":"idle"`) {
		t.Fatalf("the stream opened with %+v", first[0])
	}
	fixture.startPrint("part.gcode")
	next := readEvents(t, live, 3)
	if next[0].name != "record" || next[0].id == "" || !strings.Contains(next[0].data, `"kind":"phase-changed"`) ||
		next[1].name != "record" || !strings.Contains(next[1].data, `"kind":"job-started"`) || next[2].name != "status" {
		t.Fatalf("after the start the stream sent %+v", next)
	}

	replayed := readEvents(t, open("/events/stream?after=2"), 3)
	if replayed[0].id != "3" || replayed[1].id != "4" || replayed[2].name != "status" {
		t.Fatalf("a client that had record 2 got %+v", replayed)
	}
}

// TestRandomCallsNeverBreakTheAPI makes random requests, some of them not
// the API's, between random steps of the printer. Whatever is asked, the API
// never answers with a server error, what it calls JSON is JSON, and the
// status stays readable.
func TestRandomCallsNeverBreakTheAPI(t *testing.T) {
	requests := []struct{ method, path, body string }{
		{http.MethodGet, "/status", ""},
		{http.MethodGet, "/printer", ""},
		{http.MethodGet, "/events?newest=true&limit=5", ""},
		{http.MethodGet, "/jobs", ""},
		{http.MethodPost, "/print/pause", ""},
		{http.MethodPost, "/print/resume", ""},
		{http.MethodPost, "/print/stop", ""},
		{http.MethodPost, "/commands/128", `{"parameters":{"Filename":"/local/part.gcode"}}`},
		{http.MethodPost, "/commands/128", `{"parameters":{"Filename":"/local/missing.gcode"}}`},
		{http.MethodPost, "/commands/401", `{"parameters":{"Axis":"X","Step":1}}`},
		{http.MethodPost, "/commands/258", `{"parameters":{"Url":"/local"}}`},
		{http.MethodPost, "/print/start", `{"filename":"part.gcode"}`},
		{http.MethodPost, "/print/start", `{"filename":"missing.gcode"}`},
		{http.MethodPost, "/print/start", `{"filename":""}`},
		{http.MethodGet, "/files", ""},
		{http.MethodGet, "/files/details?path=/local/part.gcode", ""},
		{http.MethodGet, "/files/details", ""},
		{http.MethodGet, "/history?limit=3", ""},
		{http.MethodGet, "/history?limit=0", ""},
		{http.MethodPost, "/machine/move", `{"axis":"X","distance_millimetres":1}`},
		{http.MethodPost, "/machine/home", `{"axes":"XYZ"}`},
		{http.MethodPost, "/machine/settings", `{"model_fan_percent":50}`},
		{http.MethodPost, "/machine/settings", `{"speed_percent":0}`},
		{http.MethodGet, "/materials", ""},
		{http.MethodPost, "/files/delete", `{"paths":[]}`},
		{http.MethodPost, "/history/delete", `{"task_ids":["task-1"]}`},
		{http.MethodPost, "/commands/99999", `{}`},
		{http.MethodPost, "/commands/-1", `{}`},
		{http.MethodPost, "/commands/128", `{"parameters":"not an object"}`},
		{http.MethodPost, "/commands/128", `{"unknown":1}`},
		{http.MethodPost, "/commands/128", `not json`},
		{http.MethodGet, "/events?after=many", ""},
		{http.MethodDelete, "/status", ""},
		{http.MethodGet, "/nothing", ""},
	}
	hash := fnv.New64a()
	hash.Write([]byte(t.Name()))
	for seed := range uint64(40) {
		random := rand.New(rand.NewPCG(hash.Sum64(), seed))
		fixture := start(t, map[string]int{"part.gcode": 3})
		fixture.patience = 5 * time.Millisecond
		if random.IntN(4) == 0 {
			fixture.link.Printer.Inject(simulation.FaultRefuseNextStart)
		}
		for step := range 150 {
			if random.IntN(3) == 0 {
				fixture.tick()
				continue
			}
			request := requests[random.IntN(len(requests))]
			answer := fixture.call(request.method, request.path, request.body, nil)
			isJSON := strings.Contains(answer.Header().Get("Content-Type"), "json")
			if answer.Code >= 500 || isJSON && !json.Valid(answer.Body.Bytes()) {
				t.Fatalf("seed %d step %d: %s %s %s answered %d %s", seed, step, request.method, request.path, request.body, answer.Code, answer.Body)
			}
			var status Status
			fixture.call(http.MethodGet, "/status", "", &status)
			if !slices.Contains(printer.Phases, status.Phase) || !status.IsConnected {
				t.Fatalf("seed %d step %d: after %s %s the status is %+v", seed, step, request.method, request.path, status)
			}
		}
	}
}

type lastError struct{ err error }

func (connection lastError) LastError() error { return connection.err }

func TestADisconnectedStatusSaysWhy(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	printerService, err := service.New(context.Background(), service.Config{Store: store.NewMemory()})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &fixture{t: t, api: New(Config{Source: printerService, Connection: lastError{refused}})}
	var status Status
	fixture.call(http.MethodGet, "/status", "", &status)
	if status.IsConnected || status.DisconnectReason != session.DisconnectProgramNotListening || !strings.Contains(status.DisconnectError, "connection refused") {
		t.Fatalf("got %+v", status)
	}

	connected := withDisconnection(Status{IsConnected: true}, refused)
	unexplained := withDisconnection(Status{}, nil)
	if connected.DisconnectReason != "" || unexplained.DisconnectReason != "" || unexplained.DisconnectError != "" {
		t.Fatalf("a reason was given where there is none: %+v %+v", connected, unexplained)
	}
}
