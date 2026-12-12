package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

type statusOutput struct {
	Body Status
}

type printerOutput struct {
	Body Printer
}

type eventsInput struct {
	After  int64  `query:"after" minimum:"0" doc:"Only records with a sequence above this."`
	TaskID string `query:"task_id" doc:"Only records of this job."`
	Limit  int    `query:"limit" minimum:"0" maximum:"1000" doc:"At most this many records; 0 is the most the server gives."`
	Newest bool   `query:"newest" doc:"Take the last records that match instead of the first. They still come oldest first."`
}

type eventsOutput struct {
	Body struct {
		Records []store.Record `json:"records"`
	}
}

type jobsOutput struct {
	Body struct {
		Jobs []printer.Job `json:"jobs"`
	}
}

func (api *API) registerReading() {
	huma.Register(api.huma, huma.Operation{
		OperationID: "get_status", Method: http.MethodGet, Path: "/status", Tags: []string{"reading"},
		Summary:     "Read the printer's status",
		Description: "The status as the printer last sent it, with carbonctl's reading of it (the phase and the job). Check age_seconds and is_connected before trusting it.",
	}, func(context.Context, *struct{}) (*statusOutput, error) {
		return &statusOutput{Body: statusOf(api.config.Source.State(), api.config.Now())}, nil
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "get_printer", Method: http.MethodGet, Path: "/printer", Tags: []string{"reading"},
		Summary: "Read what the printer says of itself: name, firmware, storage, camera",
	}, func(context.Context, *struct{}) (*printerOutput, error) {
		return &printerOutput{Body: printerOf(api.config.Source.Attributes())}, nil
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "list_events", Method: http.MethodGet, Path: "/events", Tags: []string{"reading"},
		Summary:     "List the events carbonctl recorded",
		Description: "Every change carbonctl saw on the printer, oldest first: connections, phase changes, jobs starting and ending, layers. An unexpected-transition event is the printer doing something carbonctl's table does not hold.",
	}, func(ctx context.Context, input *eventsInput) (*eventsOutput, error) {
		records, err := api.config.Source.Records(ctx, store.Query{After: input.After, TaskID: input.TaskID, Limit: input.Limit, Newest: input.Newest})
		if err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}
		output := &eventsOutput{}
		output.Body.Records = records
		return output, nil
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "list_jobs", Method: http.MethodGet, Path: "/jobs", Tags: []string{"reading"},
		Summary:     "List the jobs carbonctl recorded",
		Description: "Each print carbonctl watched, as it last stood, oldest first. The printer's own history is a separate list.",
	}, func(ctx context.Context, _ *struct{}) (*jobsOutput, error) {
		jobs, err := api.config.Source.Jobs(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}
		output := &jobsOutput{}
		output.Body.Jobs = jobs
		return output, nil
	})
}
