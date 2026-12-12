package session

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

const instrumentationName = "git.kuhree.com/kuhree.com/carbonctl/session"

type instruments struct {
	tracer          trace.Tracer
	requests        metric.Int64Counter
	requestDuration metric.Float64Histogram
	messages        metric.Int64Counter
	connections     metric.Int64Counter
	connected       metric.Int64UpDownCounter
}

func newInstruments(tracerProvider trace.TracerProvider, meterProvider metric.MeterProvider) (instruments, error) {
	if tracerProvider == nil {
		tracerProvider = otel.GetTracerProvider()
	}
	if meterProvider == nil {
		meterProvider = otel.GetMeterProvider()
	}
	meter := meterProvider.Meter(instrumentationName)
	result := instruments{tracer: tracerProvider.Tracer(instrumentationName)}
	var err error
	if result.requests, err = meter.Int64Counter("carbonctl.sdcp.requests",
		metric.WithDescription("Requests sent to the printer, by command and outcome.")); err != nil {
		return result, err
	}
	if result.requestDuration, err = meter.Float64Histogram("carbonctl.sdcp.request.duration",
		metric.WithUnit("s"), metric.WithDescription("Time from sending a request to its reply.")); err != nil {
		return result, err
	}
	if result.messages, err = meter.Int64Counter("carbonctl.sdcp.messages",
		metric.WithDescription("Messages received from the printer, by kind.")); err != nil {
		return result, err
	}
	if result.connections, err = meter.Int64Counter("carbonctl.sdcp.connections",
		metric.WithDescription("Connection attempts to the printer, by outcome.")); err != nil {
		return result, err
	}
	result.connected, err = meter.Int64UpDownCounter("carbonctl.sdcp.connected",
		metric.WithDescription("1 while the websocket to the printer is open."))
	return result, err
}

// Outcomes of a request, as the label `outcome`.
const (
	outcomeAccepted     = "accepted"
	outcomeRefused      = "refused"
	outcomeTimedOut     = "timed-out"
	outcomeDisconnected = "disconnected"
	outcomeNotSent      = "not-sent"
)

func (instruments instruments) recordRequest(ctx context.Context, span trace.Span, command sdcp.Command, outcome string, elapsed time.Duration, err error) {
	attributes := metric.WithAttributes(
		attribute.String("command", command.Name()),
		attribute.String("outcome", outcome),
	)
	instruments.requests.Add(ctx, 1, attributes)
	instruments.requestDuration.Record(ctx, elapsed.Seconds(), attributes)
	span.SetAttributes(attribute.String("sdcp.outcome", outcome))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}

func messageKind(message sdcp.Message) string {
	switch message.(type) {
	case sdcp.StatusReport:
		return "status"
	case sdcp.AttributesReport:
		return "attributes"
	case sdcp.Response:
		return "response"
	case sdcp.ErrorReport:
		return "error"
	case sdcp.Notice:
		return "notice"
	default:
		return "undecodable"
	}
}
