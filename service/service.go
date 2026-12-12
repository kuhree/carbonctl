// Package service is the printer as carbonctl's clients see it: the current
// state, the stored events, and commands. It joins the session (the socket),
// the printer package (the rules) and the store (the record), and holds no
// rule of its own.
package service

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"go.opentelemetry.io/otel/metric"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

// Requester is the part of the session the service sends commands through.
type Requester interface {
	Request(ctx context.Context, command sdcp.Command, parameters any) (sdcp.Response, error)
}

type Config struct {
	Store         store.Store
	Requester     Requester
	Now           func() time.Time
	Logger        *slog.Logger
	MeterProvider metric.MeterProvider
}

type Service struct {
	config      Config
	instruments instruments

	mutex      sync.Mutex
	state      printer.State
	attributes sdcp.Attributes
}

// New restores the last job from the store, so a restart in the middle of a
// print carries on with it.
func New(ctx context.Context, config Config) (*Service, error) {
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	records, err := config.Store.Records(ctx, store.Query{Newest: true})
	if err != nil {
		return nil, err
	}
	events := make([]printer.Event, len(records))
	for index, record := range records {
		events[index] = record.Event
	}
	service := &Service{config: config, state: printer.State{Job: printer.JobFrom(events)}}
	service.instruments, err = newInstruments(config.MeterProvider, service)
	return service, err
}

// SetRequester gives the service its session once both exist.
func (service *Service) SetRequester(requester Requester) {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	service.config.Requester = requester
}

func (service *Service) State() printer.State {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	return service.state
}

func (service *Service) Attributes() sdcp.Attributes {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	return service.attributes
}

// HandleMessage is the session's OnMessage.
func (service *Service) HandleMessage(at time.Time, message sdcp.Message) {
	switch message := message.(type) {
	case sdcp.StatusReport:
		service.mutex.Lock()
		next, events := printer.Observe(service.state, at, message.Status)
		service.state = next
		service.mutex.Unlock()
		service.record(events)
	case sdcp.AttributesReport:
		service.mutex.Lock()
		service.attributes = message.Attributes
		service.mutex.Unlock()
	case sdcp.ErrorReport:
		service.config.Logger.Warn("the printer reported an error", "code", message.Code)
	case sdcp.Notice:
		service.config.Logger.Info("the printer sent a notice", "kind", message.Kind, "text", message.Text)
	}
}

// HandleDisconnect is the session's OnDisconnect.
func (service *Service) HandleDisconnect(at time.Time) {
	service.mutex.Lock()
	next, events := printer.Disconnect(service.state, at)
	service.state = next
	service.mutex.Unlock()
	service.record(events)
}

// Send sends a command unless it is one of the few that would wreck a print
// now (printer.Permit). The printer's own refusal comes back as a Response.
func (service *Service) Send(ctx context.Context, command sdcp.Command, parameters any) (sdcp.Response, error) {
	service.mutex.Lock()
	state, requester := service.state, service.config.Requester
	service.mutex.Unlock()
	if err := printer.Permit(state, service.config.Now(), command); err != nil {
		service.instruments.countGuarded(ctx, command)
		service.config.Logger.WarnContext(ctx, "a command was refused by a guard", "command", command.Name(), "phase", state.Phase)
		return sdcp.Response{}, err
	}
	return requester.Request(ctx, command, parameters)
}

func (service *Service) Records(ctx context.Context, query store.Query) ([]store.Record, error) {
	return service.config.Store.Records(ctx, query)
}

func (service *Service) Jobs(ctx context.Context) ([]printer.Job, error) {
	records, err := service.config.Store.Records(ctx, store.Query{})
	if err != nil {
		return nil, err
	}
	return store.Jobs(records), nil
}

func (service *Service) record(events []printer.Event) {
	if len(events) == 0 {
		return
	}
	ctx := context.Background()
	for _, event := range events {
		service.instruments.countEvent(ctx, event)
		level := slog.LevelInfo
		if event.Kind == printer.EventUnexpectedTransition {
			level = slog.LevelWarn
		}
		if event.Kind == printer.EventLayerChanged {
			level = slog.LevelDebug
		}
		attributes := []any{"kind", event.Kind}
		if event.From != "" || event.To != "" {
			attributes = append(attributes, "from", event.From, "to", event.To)
		}
		if event.Job != nil {
			attributes = append(attributes, "task_id", event.Job.TaskID, "filename", event.Job.Filename,
				"layer", event.Job.CurrentLayer, "outcome", event.Job.Outcome)
		}
		service.config.Logger.Log(ctx, level, "printer event", attributes...)
	}
	if _, err := service.config.Store.Append(ctx, events); err != nil {
		service.instruments.countStoreFailure(ctx)
		service.config.Logger.ErrorContext(ctx, "events were not stored", "error", err, "events", len(events))
	}
}
