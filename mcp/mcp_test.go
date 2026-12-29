package mcp

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/client"
	"git.kuhree.com/kuhree.com/carbonctl/service"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

var ctx = context.Background()

type fixture struct {
	session *sdk.ClientSession
	link    *simulation.Link
}

// connect joins an MCP client to the tools, which call the real API over
// the simulated printer, all in this process.
func connect(t *testing.T, files map[string]int) *fixture {
	t.Helper()
	printerService, err := service.New(ctx, service.Config{Store: store.NewMemory(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	link := &simulation.Link{Printer: simulation.New(files), Now: time.Now, Deliver: printerService.HandleMessage}
	printerService.SetRequester(link)
	operations, err := client.Operations(api.Document)
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer("test", operations, client.Client{BaseURL: "http://carbonctl", HTTP: client.Through(api.New(api.Config{Source: printerService}))})
	serverTransport, clientTransport := sdk.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	session, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	fixture := &fixture{session: session, link: link}
	fixture.call(t, "carbonctl_send_command", map[string]any{"command": 0})
	return fixture
}

func (fixture *fixture) call(t *testing.T, name string, arguments map[string]any) *sdk.CallToolResult {
	t.Helper()
	result, err := fixture.session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return result
}

func text(result *sdk.CallToolResult) string {
	if len(result.Content) == 0 {
		return ""
	}
	content, _ := result.Content[0].(*sdk.TextContent)
	return content.Text
}

func TestAnOperationThatAnswersWithAFileIsNoTool(t *testing.T) {
	operations, err := client.Operations(api.Document)
	if err != nil {
		t.Fatal(err)
	}
	for id, offered := range map[string]bool{"get_gcode": false, "get_snapshot": true} {
		operation, found := client.Find(operations, id)
		if !found || Offered(operation) != offered {
			t.Errorf("%s: found %v, offered %v", id, found, Offered(operation))
		}
	}
}

func TestEveryOfferedOperationIsATool(t *testing.T) {
	fixture := connect(t, nil)
	listed, err := fixture.session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range listed.Tools {
		names[tool.Name] = true
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
	}
	operations, _ := client.Operations(api.Document)
	for _, operation := range operations {
		if names[ToolPrefix+operation.ID] != Offered(operation) {
			t.Errorf("%s: a tool is %v, offered is %v", operation.ID, names[ToolPrefix+operation.ID], Offered(operation))
		}
	}
	for _, name := range []string{"carbonctl_get_status", "carbonctl_get_snapshot", "carbonctl_get_history", "carbonctl_pause", "carbonctl_resume", "carbonctl_stop"} {
		if !names[name] {
			t.Errorf("the tool %s, which agents already call, is gone", name)
		}
	}
	if names["carbonctl_stream_events"] || names["carbonctl_stream_camera"] || names["carbonctl_upload_file"] {
		t.Error("a stream or a file upload is offered as a tool")
	}
}

func TestOnlyTheToolsThatReadAreMarkedReadOnly(t *testing.T) {
	listed, err := connect(t, nil).session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	reads := map[string]bool{
		"carbonctl_get_status": true, "carbonctl_get_materials": true, "carbonctl_get_printer": true,
		"carbonctl_get_history": true, "carbonctl_get_file": true, "carbonctl_get_snapshot": true,
		"carbonctl_get_thumbnail": true, "carbonctl_list_events": true, "carbonctl_list_files": true, "carbonctl_list_jobs": true,
	}
	for _, tool := range listed.Tools {
		if tool.Annotations == nil || tool.Annotations.ReadOnlyHint != reads[tool.Name] {
			t.Errorf("%s: annotations %+v, only reads %v", tool.Name, tool.Annotations, reads[tool.Name])
		}
	}
}

func TestAToolCallsTheOperation(t *testing.T) {
	fixture := connect(t, map[string]int{"part.gcode": 50})

	status := fixture.call(t, "carbonctl_get_status", nil)
	structured, _ := status.StructuredContent.(map[string]any)
	if status.IsError || structured["phase"] != "idle" || !strings.Contains(text(status), `"phase":"idle"`) {
		t.Fatalf("got %+v with %s", status.StructuredContent, text(status))
	}

	started := fixture.call(t, "carbonctl_send_command", map[string]any{"command": 128, "parameters": map[string]any{"Filename": "/local/part.gcode"}})
	if !started.IsError || !strings.Contains(text(started), "raw print control") {
		t.Fatalf("got %s", text(started))
	}
	if _, err := fixture.link.Request(ctx, 128, map[string]any{"Filename": "/local/part.gcode"}); err != nil {
		t.Fatal(err)
	}
	for range 6 {
		fixture.link.Tick()
	}
	if paused := fixture.call(t, "carbonctl_pause", nil); paused.IsError {
		t.Fatalf("got %s", text(paused))
	}
}

func TestAFailedCallIsAToolErrorWithItsReason(t *testing.T) {
	fixture := connect(t, nil)
	for name, test := range map[string]struct {
		tool      string
		arguments map[string]any
		reason    string
	}{
		"the printer refuses":           {"carbonctl_pause", nil, "the printer refused pause-print"},
		"an argument is not the tool's": {"carbonctl_get_status", map[string]any{"speed": 1}, "takes no speed"},
		"an argument is out of range":   {"carbonctl_send_command", map[string]any{"command": -1}, "path.command"},
	} {
		result := fixture.call(t, test.tool, test.arguments)
		if !result.IsError || !strings.Contains(text(result), test.reason) {
			t.Errorf("%s: got error %v %q", name, result.IsError, text(result))
		}
	}
}

func TestAnImageStaysAnImage(t *testing.T) {
	result := toolResult(client.Result{StatusCode: 200, MediaType: "image/jpeg", Body: []byte{0xff, 0xd8}})
	image, ok := result.Content[0].(*sdk.ImageContent)
	if !ok || image.MIMEType != "image/jpeg" || len(image.Data) != 2 || result.IsError {
		t.Fatalf("got %+v", result.Content[0])
	}
}
