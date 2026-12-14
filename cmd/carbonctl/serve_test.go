package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// nested is the server's shape: an inner mux with the API's routes, mounted
// at "/" in the outer mux beside a route of the outer mux's own.
func nested() http.Handler {
	answer := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusNoContent) })
	inner := http.NewServeMux()
	inner.Handle("GET /files/{filename}", answer)
	outer := http.NewServeMux()
	outer.Handle("/", otelhttp.RouteMiddleware(inner))
	outer.Handle("/mcp", answer)
	return outer
}

func TestARequestIsMeasuredByTheRouteThatAnsweredIt(t *testing.T) {
	cases := []struct {
		name, method, path, route, span string
	}{
		{"a route of the inner mux", http.MethodGet, "/files/part.gcode", "/files/{filename}", "GET /files/{filename}"},
		{"a route of the outer mux", http.MethodPost, "/mcp", "/mcp", "POST /mcp"},
	}
	for _, test := range cases {
		spans := tracetest.NewSpanRecorder()
		reader := sdkmetric.NewManualReader()
		handler := measured(nested(),
			otelhttp.WithTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))),
			otelhttp.WithMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))))
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(test.method, test.path, nil))

		ended := spans.Ended()
		if len(ended) != 1 {
			t.Fatalf("%s: %d spans", test.name, len(ended))
		}
		if got := ended[0].Name(); got != test.span {
			t.Errorf("%s: the span is named %q, want %q", test.name, got, test.span)
		}
		spanRoute := ""
		for _, attribute := range ended[0].Attributes() {
			if attribute.Key == "http.route" {
				spanRoute = attribute.Value.AsString()
			}
		}
		if spanRoute != test.route {
			t.Errorf("%s: the span's route is %q, want %q", test.name, spanRoute, test.route)
		}

		var collected metricdata.ResourceMetrics
		if err := reader.Collect(t.Context(), &collected); err != nil {
			t.Fatal(err)
		}
		metricRoute := ""
		for _, scope := range collected.ScopeMetrics {
			for _, metric := range scope.Metrics {
				histogram, ok := metric.Data.(metricdata.Histogram[float64])
				if metric.Name != "http.server.request.duration" || !ok {
					continue
				}
				for _, point := range histogram.DataPoints {
					if value, found := point.Attributes.Value("http.route"); found {
						metricRoute = value.AsString()
					}
				}
			}
		}
		if metricRoute != test.route {
			t.Errorf("%s: the duration's route is %q, want %q", test.name, metricRoute, test.route)
		}
	}
}

func TestASpanIsNotNamedByAPathNoRouteMatched(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/files/secret-name.gcode", nil)
	if got := spanName("", request); got != "GET" {
		t.Fatalf("named %q", got)
	}
}
