package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/gcode"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/session"
	"git.kuhree.com/kuhree.com/carbonctl/simulation"
)

// silent is a session that is not connected.
type silent struct{}

func (silent) Request(context.Context, sdcp.Command, any) (sdcp.Response, error) {
	return sdcp.Response{}, session.ErrNotConnected
}

// startKeeping is startHosted with a server that keeps G-code.
func startKeeping(t *testing.T, model *simulation.Printer) *fixture {
	t.Helper()
	return startKeepingWithTimeout(t, model, 0)
}

func startKeepingWithTimeout(t *testing.T, model *simulation.Printer, timeout time.Duration) *fixture {
	fixture := startHosted(t, model, timeout)
	printerHost := simulation.NewHost(model)
	t.Cleanup(printerHost.Close)
	store, err := gcode.OpenStore(t.TempDir(), fixture.now)
	if err != nil {
		t.Fatal(err)
	}
	library, err := gcode.New(gcode.Config{
		Store: store, Printer: fixture.service, BaseURL: "http://" + printerHost.Address(),
		Now: func() time.Time { return fixture.now }, Sleep: func(context.Context, time.Duration) {},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.api.config.GCode = library
	return fixture
}

func (fixture *fixture) gcode(query url.Values, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/files/gcode?"+query.Encode(), nil)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	fixture.api.ServeHTTP(recorder, request)
	return recorder
}

func file(filePath string) url.Values { return url.Values{"path": {filePath}} }

func TestGCodeIsServedAsTheFileStood(t *testing.T) {
	model := simulation.New(nil)
	clock := epoch
	model.Now = func() time.Time { return clock }
	fixture := startKeeping(t, model)
	first, second := []byte(";LAYER_CHANGE\nG1 X1\n"), []byte(";LAYER_CHANGE\nG1 X22\n")

	fixture.upload("part.gcode", first)
	clock, fixture.now = epoch.Add(time.Hour), epoch.Add(time.Hour)
	fixture.upload("part.gcode", second)

	plain := fixture.gcode(file("/local/part.gcode"), nil)
	tag := plain.Header().Get("ETag")
	if plain.Code != http.StatusOK || !bytes.Equal(plain.Body.Bytes(), second) || tag == "" ||
		plain.Header().Get("Content-Type") != "text/x-gcode; charset=utf-8" || plain.Header().Get("Cache-Control") != "private, no-cache" ||
		plain.Header().Get("Content-Encoding") != "" {
		t.Fatalf("answered %d %v %s", plain.Code, plain.Header(), plain.Body)
	}

	zipped := fixture.gcode(file("part.gcode"), map[string]string{"Accept-Encoding": "br, gzip"})
	reader, err := gzip.NewReader(zipped.Body)
	if err != nil || zipped.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("answered %v %v", zipped.Header(), err)
	}
	if content, _ := io.ReadAll(reader); !bytes.Equal(content, second) {
		t.Fatalf("unzipped to %q", content)
	}
	if refused := fixture.gcode(file("part.gcode"), map[string]string{"Accept-Encoding": "gzip;q=0"}); refused.Header().Get("Content-Encoding") != "" {
		t.Error("gzip was sent to a client that refuses it")
	}

	if same := fixture.gcode(file("part.gcode"), map[string]string{"If-None-Match": tag}); same.Code != http.StatusNotModified || same.Body.Len() != 0 {
		t.Fatalf("answered %d with %d bytes", same.Code, same.Body.Len())
	}

	at := file("part.gcode")
	at.Set("at", epoch.Add(time.Minute).Format(time.RFC3339))
	if then := fixture.gcode(at, nil); then.Code != http.StatusOK || !bytes.Equal(then.Body.Bytes(), first) {
		t.Fatalf("at the first upload answered %d %s", then.Code, then.Body)
	}
	at.Set("at", epoch.Add(-time.Hour).Format(time.RFC3339))
	if before := fixture.gcode(at, nil); before.Code != http.StatusNotFound {
		t.Fatalf("before any upload answered %d %s", before.Code, before.Body)
	}
}

func TestGCodeThatCannotBeGivenSaysWhy(t *testing.T) {
	model := simulation.New(nil)
	fixture := startKeeping(t, model)
	fixture.upload("part.3mf", []byte("not G-code"))
	cases := []struct {
		query url.Values
		code  int
	}{
		{file("/local/missing.gcode"), http.StatusNotFound},
		{file("/usb/part.gcode"), http.StatusUnprocessableEntity},
		{file("/local/../secret"), http.StatusUnprocessableEntity},
		{url.Values{}, http.StatusUnprocessableEntity},
		{url.Values{"path": {"part.gcode"}, "at": {"yesterday"}}, http.StatusUnprocessableEntity},
	}
	for _, test := range cases {
		if answer := fixture.gcode(test.query, nil); answer.Code != test.code {
			t.Errorf("%v answered %d %s", test.query, answer.Code, answer.Body)
		}
	}

	fixture.service.SetRequester(silent{})
	if answer := fixture.gcode(file("part.gcode"), nil); answer.Code != http.StatusServiceUnavailable {
		t.Errorf("an unreachable printer answered %d %s", answer.Code, answer.Body)
	}
}

func TestKeptGCodeNeverFetchesFromPrinter(t *testing.T) {
	model := simulation.New(nil)
	model.AddFile("only.gcode", []byte("G1"), epoch)
	fixture := startKeeping(t, model)
	fixture.upload("saved.gcode", []byte("G2"))
	for name, code := range map[string]int{"only": 404, "saved": 200} {
		response := fixture.call(http.MethodGet, "/files/gcode/kept?path="+name+".gcode", "", nil)
		if response.Code != code {
			t.Fatalf("%s: %d", name, response.Code)
		}
	}
}
