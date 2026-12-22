package gcode

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const (
	instrumentationName = "git.kuhree.com/kuhree.com/carbonctl/gcode"
	sourceUpload        = "upload"
	sourcePrinter       = "printer"
)

type instruments struct {
	tracer    trace.Tracer
	reads     metric.Int64Counter
	readBytes metric.Int64Counter
	kept      metric.Int64Counter
}

func newInstruments(config Config) (instruments, error) {
	meters, tracers := config.MeterProvider, config.TracerProvider
	if meters == nil {
		meters = otel.GetMeterProvider()
	}
	if tracers == nil {
		tracers = otel.GetTracerProvider()
	}
	meter := meters.Meter(instrumentationName)
	result := instruments{tracer: tracers.Tracer(instrumentationName)}
	var readsErr, bytesErr, keptErr, sizeErr error
	result.reads, readsErr = meter.Int64Counter("carbonctl.gcode.reads", metric.WithDescription("Reads of a file from the printer, by outcome."))
	result.readBytes, bytesErr = meter.Int64Counter("carbonctl.gcode.read.bytes", metric.WithUnit("By"), metric.WithDescription("Bytes of files read from the printer."))
	result.kept, keptErr = meter.Int64Counter("carbonctl.gcode.copies", metric.WithDescription("Copies of files added, by source and outcome."))
	_, sizeErr = meter.Int64ObservableGauge("carbonctl.gcode.kept.size", metric.WithUnit("By"), metric.WithDescription("What the kept copies take on disk."),
		metric.WithInt64Callback(func(_ context.Context, observer metric.Int64Observer) error {
			observer.Observe(config.Store.Size())
			return nil
		}))
	return result, errors.Join(readsErr, bytesErr, keptErr, sizeErr)
}

func (instruments instruments) countRead(ctx context.Context, err error, bytes int64) {
	outcome := "read"
	switch {
	case errors.Is(err, errWrongSize):
		outcome = "wrong-size"
	case errors.Is(err, errHTML):
		outcome = "web-page"
	case errors.Is(err, ErrNotKept):
		outcome = "not-found"
	case errors.Is(err, ErrUnreachable):
		outcome = "unreachable"
	case err != nil:
		outcome = "failed"
	}
	instruments.reads.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", outcome)))
	instruments.readBytes.Add(ctx, bytes)
}

func (instruments instruments) countKept(ctx context.Context, source string, err error) {
	outcome := "kept"
	if err != nil {
		outcome = "failed"
	}
	instruments.kept.Add(ctx, 1, metric.WithAttributes(attribute.String("source", source), attribute.String("outcome", outcome)))
}
