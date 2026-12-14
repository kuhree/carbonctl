package service

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

const instrumentationName = "git.kuhree.com/kuhree.com/carbonctl/service"

type instruments struct {
	events        metric.Int64Counter
	unexpected    metric.Int64Counter
	jobs          metric.Int64Counter
	guarded       metric.Int64Counter
	storeFailures metric.Int64Counter
	dropped       metric.Int64Counter
	starts        metric.Int64Counter
}

// newInstruments registers the counters and the gauges. A gauge is read from
// the service's state each time the metrics are collected.
func newInstruments(provider metric.MeterProvider, service *Service) (instruments, error) {
	if provider == nil {
		provider = otel.GetMeterProvider()
	}
	meter := provider.Meter(instrumentationName)
	var result instruments
	var err error
	counter := func(name, description string) metric.Int64Counter {
		if err != nil {
			return nil
		}
		var created metric.Int64Counter
		created, err = meter.Int64Counter(name, metric.WithDescription(description))
		return created
	}
	result.events = counter("carbonctl.printer.events", "Events derived from the printer's status, by kind.")
	result.unexpected = counter("carbonctl.printer.unexpected_transitions", "Phase changes outside the expected table, by from and to.")
	result.jobs = counter("carbonctl.printer.jobs", "Jobs ended, by outcome.")
	result.guarded = counter("carbonctl.commands.guarded", "Commands a guard refused, by command.")
	result.storeFailures = counter("carbonctl.store.failures", "Writes of events to the store that failed.")
	result.starts = counter("carbonctl.print.starts", "Starts of a print, by outcome and whether the start was sent again.")
	result.dropped = counter("carbonctl.subscribers.dropped", "Subscribers dropped for falling behind.")
	if err != nil {
		return result, err
	}

	gauge := func(name, unit, description string) metric.Float64ObservableGauge {
		if err != nil {
			return nil
		}
		var created metric.Float64ObservableGauge
		created, err = meter.Float64ObservableGauge(name, metric.WithUnit(unit), metric.WithDescription(description))
		return created
	}
	temperature := gauge("carbonctl.printer.temperature", "Cel", "Temperatures, by part and by current or target.")
	phase := gauge("carbonctl.printer.phase", "1", "1 for the printer's phase, 0 for every other.")
	connected := gauge("carbonctl.printer.connected", "1", "1 while the last status is current.")
	progress := gauge("carbonctl.printer.job.progress", "%", "Progress of the active job.")
	layer := gauge("carbonctl.printer.job.layer", "{layer}", "Layers of the active job, current and total.")
	fan := gauge("carbonctl.printer.fan.speed", "%", "Fan speeds, by fan.")
	statusAge := gauge("carbonctl.printer.status.age", "s", "Age of the last status.")
	underway := gauge("carbonctl.printer.job.underway", "1", "1 from a job's start to its end, whether or not the printer is connected.")
	if err != nil {
		return result, err
	}
	_, err = meter.RegisterCallback(func(_ context.Context, observer metric.Observer) error {
		state := service.State()
		status := state.Status
		part := func(name, kind string) metric.ObserveOption {
			return metric.WithAttributes(attribute.String("part", name), attribute.String("kind", kind))
		}
		labelled := func(key, value string) metric.ObserveOption {
			return metric.WithAttributes(attribute.String(key, value))
		}
		for _, known := range printer.Phases {
			observer.ObserveFloat64(phase, boolean(state.Connected && known == state.Phase), labelled("phase", string(known)))
		}
		observer.ObserveFloat64(connected, boolean(state.Connected))
		// The job is kept through a disconnection, so this one gauge holds
		// while every other reading of the printer stops.
		observer.ObserveFloat64(underway, boolean(state.Job.Active()))
		if !state.Connected {
			return nil
		}
		observer.ObserveFloat64(temperature, status.NozzleTemperature, part("nozzle", "current"))
		observer.ObserveFloat64(temperature, status.NozzleTarget, part("nozzle", "target"))
		observer.ObserveFloat64(temperature, status.BedTemperature, part("bed", "current"))
		observer.ObserveFloat64(temperature, status.BedTarget, part("bed", "target"))
		observer.ObserveFloat64(temperature, status.ChamberTemperature, part("chamber", "current"))
		observer.ObserveFloat64(temperature, status.ChamberTarget, part("chamber", "target"))
		observer.ObserveFloat64(fan, float64(status.Fans.Model), labelled("fan", "model"))
		observer.ObserveFloat64(fan, float64(status.Fans.Auxiliary), labelled("fan", "auxiliary"))
		observer.ObserveFloat64(fan, float64(status.Fans.Chamber), labelled("fan", "chamber"))
		observer.ObserveFloat64(statusAge, service.config.Now().Sub(state.ObservedAt).Seconds())
		if state.Job.Active() {
			observer.ObserveFloat64(progress, state.Job.Progress)
			observer.ObserveFloat64(layer, float64(state.Job.CurrentLayer), labelled("kind", "current"))
			observer.ObserveFloat64(layer, float64(state.Job.TotalLayers), labelled("kind", "total"))
		}
		return nil
	}, temperature, phase, connected, underway, progress, layer, fan, statusAge)
	return result, err
}

func boolean(value bool) float64 {
	if value {
		return 1
	}
	return 0
}

func (instruments instruments) countEvent(ctx context.Context, event printer.Event) {
	instruments.events.Add(ctx, 1, metric.WithAttributes(attribute.String("kind", string(event.Kind))))
	switch event.Kind {
	case printer.EventUnexpectedTransition:
		instruments.unexpected.Add(ctx, 1, metric.WithAttributes(
			attribute.String("from", string(event.From)), attribute.String("to", string(event.To))))
	case printer.EventJobEnded:
		instruments.jobs.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", string(event.Job.Outcome))))
	}
}

func (instruments instruments) countGuarded(ctx context.Context, command sdcp.Command) {
	instruments.guarded.Add(ctx, 1, metric.WithAttributes(attribute.String("command", command.Name())))
}

func (instruments instruments) countStoreFailure(ctx context.Context) {
	instruments.storeFailures.Add(ctx, 1)
}

func (instruments instruments) countDroppedSubscriber(ctx context.Context) {
	instruments.dropped.Add(ctx, 1)
}

func (instruments instruments) countStart(ctx context.Context, err error, attempts int) {
	var refused StartRefused
	var guarded printer.Refusal
	outcome := "started"
	switch {
	case errors.As(err, &refused):
		outcome = "refused"
	case errors.As(err, &guarded):
		outcome = "guarded"
	case errors.Is(err, ErrStartNotConfirmed):
		outcome = "unconfirmed"
	case err != nil:
		outcome = "failed"
	}
	instruments.starts.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", outcome), attribute.Bool("retried", attempts > 1)))
}
