// Package telemetry sets up OpenTelemetry for the process: traces, metrics
// and logs over OTLP to the collector named by the standard OTEL_*
// environment variables, and logs to standard error for the journal.
package telemetry

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/log/global"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

const ServiceName = "carbonctl"

// Enabled says whether a collector is named. Without one, nothing is
// exported and only the journal gets the logs.
func Enabled(environment func(string) string) bool {
	return environment("OTEL_EXPORTER_OTLP_ENDPOINT") != "" && environment("OTEL_SDK_DISABLED") != "true"
}

// Setup installs the providers and the default logger, and returns the
// function that flushes and stops them.
func Setup(ctx context.Context, version string, journal io.Writer) (shutdown func(context.Context) error, err error) {
	journalHandler := slog.NewJSONHandler(journal, nil)
	if !Enabled(os.Getenv) {
		slog.SetDefault(slog.New(journalHandler))
		return func(context.Context) error { return nil }, nil
	}
	described, err := resource.New(ctx, resource.WithFromEnv(), resource.WithTelemetrySDK(), resource.WithHost(),
		resource.WithAttributes(attribute.String("service.name", ServiceName), attribute.String("service.version", version)))
	if err != nil {
		return nil, err
	}
	traces, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	metrics, err := otlpmetrichttp.New(ctx)
	if err != nil {
		return nil, err
	}
	logs, err := otlploghttp.New(ctx)
	if err != nil {
		return nil, err
	}
	tracerProvider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(traces), sdktrace.WithResource(described))
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metrics)), sdkmetric.WithResource(described))
	loggerProvider := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewBatchProcessor(logs)), sdklog.WithResource(described))
	otel.SetTracerProvider(tracerProvider)
	otel.SetMeterProvider(meterProvider)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	global.SetLoggerProvider(loggerProvider)
	slog.SetDefault(slog.New(slog.NewMultiHandler(journalHandler, otelslog.NewHandler(ServiceName))))
	return func(ctx context.Context) error {
		return errors.Join(tracerProvider.Shutdown(ctx), meterProvider.Shutdown(ctx), loggerProvider.Shutdown(ctx))
	}, nil
}
