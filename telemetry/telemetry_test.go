package telemetry

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
)

func TestEnabledNeedsAnEndpoint(t *testing.T) {
	environment := func(values map[string]string) func(string) string {
		return func(name string) string { return values[name] }
	}
	if Enabled(environment(nil)) {
		t.Fatal("enabled with no endpoint")
	}
	if !Enabled(environment(map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4318"})) {
		t.Fatal("not enabled with an endpoint")
	}
	if Enabled(environment(map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4318", "OTEL_SDK_DISABLED": "true"})) {
		t.Fatal("enabled while the SDK is disabled")
	}
}

func TestWithoutACollectorOnlyTheJournalGetsLogs(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	var journal bytes.Buffer
	shutdown, err := Setup(context.Background(), "test", &journal)
	if err != nil {
		t.Fatal(err)
	}
	slog.Info("hello", "phase", "idle")
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(journal.String(), `"msg":"hello"`) || !strings.Contains(journal.String(), `"phase":"idle"`) {
		t.Fatalf("journal has %q", journal.String())
	}
}

func TestWithACollectorAllThreeSignalsArrive(t *testing.T) {
	var mutex sync.Mutex
	paths := map[string]int{}
	collector := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mutex.Lock()
		paths[request.URL.Path]++
		mutex.Unlock()
		writer.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer collector.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)

	var journal bytes.Buffer
	shutdown, err := Setup(context.Background(), "test", &journal)
	if err != nil {
		t.Fatal(err)
	}
	ctx, span := otel.Tracer("test").Start(context.Background(), "a span")
	counter, err := otel.Meter("test").Int64Counter("test.count")
	if err != nil {
		t.Fatal(err)
	}
	counter.Add(ctx, 1)
	slog.InfoContext(ctx, "inside the span")
	span.End()
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	mutex.Lock()
	defer mutex.Unlock()
	for _, path := range []string{"/v1/traces", "/v1/metrics", "/v1/logs"} {
		if paths[path] == 0 {
			t.Errorf("the collector got nothing on %s (got %v)", path, paths)
		}
	}
	if !strings.Contains(journal.String(), "inside the span") {
		t.Fatalf("journal has %q", journal.String())
	}
}
