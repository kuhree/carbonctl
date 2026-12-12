package client_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/client"
	"git.kuhree.com/kuhree.com/carbonctl/service"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

func operations(t *testing.T) []client.Operation {
	t.Helper()
	operations, err := client.Operations(api.Document)
	if err != nil {
		t.Fatal(err)
	}
	return operations
}

func operation(t *testing.T, id string) client.Operation {
	t.Helper()
	found, ok := client.Find(operations(t), id)
	if !ok {
		t.Fatalf("the document has no %s", id)
	}
	return found
}

func TestTheDocumentsOperationsStandAlone(t *testing.T) {
	all := operations(t)
	if len(all) < 9 {
		t.Fatalf("read %d operations", len(all))
	}
	for index, operation := range all {
		if index > 0 && all[index-1].ID >= operation.ID {
			t.Fatalf("%s comes after %s", operation.ID, all[index-1].ID)
		}
		schema, err := json.Marshal(operation.InputSchema())
		if err != nil || strings.Contains(string(schema), "$ref") {
			t.Fatalf("%s: its input schema still refers elsewhere: %s %v", operation.ID, schema, err)
		}
	}
	send := operation(t, "send_command")
	properties := send.InputSchema()["properties"].(map[string]any)
	if send.Method != http.MethodPost || send.Path != "/commands/{command}" || properties["command"] == nil || properties["parameters"] == nil {
		t.Fatalf("send_command reads as %+v with %v", send, properties)
	}
	if !reflect.DeepEqual(send.InputSchema()["required"], []string{"command"}) {
		t.Fatalf("send_command requires %v", send.InputSchema()["required"])
	}
	if stream := operation(t, "stream_events"); !stream.IsStream || len(stream.Arguments()) != 1 {
		t.Fatalf("stream_events reads as %+v", stream)
	}
}

func TestASchemaThatRefersToItselfIsAnError(t *testing.T) {
	document := `{"paths":{"/a":{"post":{"operationId":"a","requestBody":{"content":{"application/json":{"schema":{"$ref":"#/components/schemas/Loop"}}}}}}},
		"components":{"schemas":{"Loop":{"type":"object","properties":{"next":{"$ref":"#/components/schemas/Loop"}}}}}}`
	if _, err := client.Operations([]byte(document)); err == nil || !strings.Contains(err.Error(), "too deep") {
		t.Fatalf("got %v", err)
	}
	if _, err := client.Operations([]byte(`{"paths":{"/a":{"get":{"parameters":[{"name":"a","schema":{"$ref":"#/elsewhere"}}],"operationId":"a"}}}}`)); err == nil {
		t.Fatal("a reference to nowhere was accepted")
	}
}

func TestARequestPutsEachArgumentWhereTheDocumentSays(t *testing.T) {
	ctx := context.Background()
	request, err := operation(t, "send_command").NewRequest(ctx, "http://server/", map[string]any{
		"command": int64(258), "parameters": map[string]any{"Url": "/local"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(request.Body)
	if request.Method != http.MethodPost || request.URL.String() != "http://server/commands/258" ||
		string(body) != `{"parameters":{"Url":"/local"}}` || request.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("got %s %s %s", request.Method, request.URL, body)
	}

	request, err = operation(t, "list_events").NewRequest(ctx, "http://server", map[string]any{"newest": true, "limit": int64(5), "task_id": "a b"}, nil)
	if err != nil || request.URL.String() != "http://server/events?limit=5&newest=true&task_id=a+b" || request.Body != nil {
		t.Fatalf("got %v %v", request.URL, err)
	}

	for name, arguments := range map[string]map[string]any{
		"takes no speed": {"command": 1, "speed": 2},
		"needs command":  {},
	} {
		if _, err := operation(t, "send_command").NewRequest(ctx, "http://server", arguments, nil); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("want an error that it %s, got %v", name, err)
		}
	}
}

func TestCommandLineWordsBecomeTypedArguments(t *testing.T) {
	events := operation(t, "list_events")
	cases := []struct {
		words []string
		want  map[string]any
		fails string
	}{
		{[]string{"--limit", "5", "--newest", "--task-id=task-1"}, map[string]any{"limit": int64(5), "newest": true, "task_id": "task-1"}, ""},
		{[]string{"--newest=false", "--after", "7"}, map[string]any{"newest": false, "after": int64(7)}, ""},
		{[]string{"--newest", "--limit", "5"}, map[string]any{"newest": true, "limit": int64(5)}, ""},
		{nil, map[string]any{}, ""},
		{[]string{"--limit", "many"}, nil, "--limit"},
		{[]string{"--limit"}, nil, "needs a value"},
		{[]string{"--speed", "5"}, nil, "takes no --speed"},
		{[]string{"limit", "5"}, nil, "is not an argument"},
	}
	for _, test := range cases {
		got, err := client.ParseArguments(events, test.words)
		if test.fails != "" {
			if err == nil || !strings.Contains(err.Error(), test.fails) {
				t.Errorf("%v: want an error with %q, got %v", test.words, test.fails, err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, test.want) {
			t.Errorf("%v: got %v %v, want %v", test.words, got, err, test.want)
		}
	}
	got, err := client.ParseArguments(operation(t, "send_command"), []string{"--command", "258", "--parameters", `{"Url":"/local"}`})
	if err != nil || !reflect.DeepEqual(got, map[string]any{"command": int64(258), "parameters": map[string]any{"Url": "/local"}}) {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestTheUsageListsEveryOperationAndItsArguments(t *testing.T) {
	usage := client.Usage(operations(t))
	for _, name := range []string{"get-status", "send-command", "stream-events"} {
		if !strings.Contains(usage, name) {
			t.Errorf("the usage does not list %s:\n%s", name, usage)
		}
	}
	detail := client.OperationUsage(operation(t, "send_command"))
	if !strings.Contains(detail, "--command (integer, required)") || !strings.Contains(detail, "--parameters (JSON)") {
		t.Fatalf("got:\n%s", detail)
	}
}

// TestACallGoesThroughTheAPI calls the real API in this process, served to
// the client without a socket.
func TestACallGoesThroughTheAPI(t *testing.T) {
	ctx := context.Background()
	printerService, err := service.New(ctx, service.Config{Store: store.NewMemory(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	printerService.SetRequester(&simulation.Link{Printer: simulation.New(nil), Now: time.Now, Deliver: printerService.HandleMessage})
	caller := client.Client{BaseURL: "http://carbonctl", HTTP: client.Through(api.New(api.Config{Source: printerService}))}

	result, err := caller.Call(ctx, operation(t, "send_command"), map[string]any{"command": 0}, nil)
	if err != nil || result.IsError() || !result.IsJSON() {
		t.Fatalf("got %+v %v", result, err)
	}
	result, err = caller.Call(ctx, operation(t, "get_status"), nil, nil)
	if err != nil || !strings.Contains(string(result.Body), `"phase":"idle"`) {
		t.Fatalf("got %s %v", result.Body, err)
	}
	result, err = caller.Call(ctx, operation(t, "pause"), nil, nil)
	if err != nil || !result.IsError() || !strings.HasPrefix(result.Problem(), "the printer refused pause-print") {
		t.Fatalf("got %+v %v", result, err)
	}
	result, err = caller.Call(ctx, operation(t, "send_command"), map[string]any{"command": -1}, nil)
	if err != nil || result.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(result.Problem(), "path.command") {
		t.Fatalf("got %d %q %v", result.StatusCode, result.Problem(), err)
	}
}

func FuzzOperations(f *testing.F) {
	f.Add(api.Document)
	f.Add([]byte(`{"paths":{"/a":{"get":{"operationId":"a","parameters":[{"name":"b","in":"query"}]}}}}`))
	f.Fuzz(func(t *testing.T, document []byte) {
		operations, err := client.Operations(document)
		if err != nil {
			return
		}
		for _, operation := range operations {
			_ = operation.InputSchema()
			_ = client.OperationUsage(operation)
			_, _ = operation.NewRequest(context.Background(), "http://server", map[string]any{}, nil)
		}
	})
}

func FuzzParseArguments(f *testing.F) {
	all, err := client.Operations(api.Document)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(uint8(0), "--limit 5 --newest")
	f.Add(uint8(3), "--command=1 --parameters {}")
	f.Fuzz(func(t *testing.T, index uint8, line string) {
		operation := all[int(index)%len(all)]
		arguments, err := client.ParseArguments(operation, strings.Fields(line))
		if err != nil {
			return
		}
		known := map[string]bool{}
		for _, argument := range operation.Arguments() {
			known[argument.Name] = true
		}
		for name := range arguments {
			if !known[name] {
				t.Fatalf("%s got an argument %q it does not have", operation.ID, name)
			}
		}
	})
}

func TestAFileAndAStreamAreToldApart(t *testing.T) {
	upload := operation(t, "upload_file")
	if !upload.TakesFile() || len(upload.Arguments()) != 1 || upload.Arguments()[0].Name != "name" {
		t.Fatalf("upload_file reads as %+v", upload)
	}
	if _, err := upload.NewRequest(context.Background(), "http://server", map[string]any{"name": "part.gcode"}, nil); err == nil || !strings.Contains(err.Error(), "needs a file") {
		t.Fatalf("an upload without a file gave %v", err)
	}
	request, err := upload.NewRequest(context.Background(), "http://server", map[string]any{"name": "my part.gcode"}, strings.NewReader("G1"))
	if err != nil || request.Method != http.MethodPut || request.URL.String() != "http://server/files/my%20part.gcode" || request.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("got %v %v", request, err)
	}
	for _, id := range []string{"stream_events", "stream_camera"} {
		if !operation(t, id).IsStream {
			t.Errorf("%s is not read as a stream", id)
		}
	}
	if operation(t, "get_snapshot").IsStream {
		t.Error("a snapshot is read as a stream")
	}
}

func TestReadStreamGivesEachEventAndStopsWhenTold(t *testing.T) {
	stream := ": a comment\n\nevent: status\ndata: {\"a\":1}\n\nid: 7\nevent: record\ndata: first\ndata: second\nretry: 5\n\nevent: status\ndata: last\n\n"
	var events []client.StreamEvent
	if err := client.ReadStream(strings.NewReader(stream), func(event client.StreamEvent) bool {
		events = append(events, event)
		return len(events) < 2
	}); err != nil {
		t.Fatal(err)
	}
	want := []client.StreamEvent{{Name: "status", Data: `{"a":1}`}, {Name: "record", ID: "7", Data: "first\nsecond"}}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("got %+v", events)
	}
}

func FuzzReadStream(f *testing.F) {
	f.Add("event: status\ndata: {}\n\n")
	f.Fuzz(func(t *testing.T, stream string) {
		_ = client.ReadStream(strings.NewReader(stream), func(event client.StreamEvent) bool {
			if event.Data == "" {
				t.Fatalf("an event with no data was handed over: %+v", event)
			}
			return true
		})
	})
}
