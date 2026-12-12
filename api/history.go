package api

import (
	"context"
	"net/http"
	"path"
	"sort"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

// Task is one print in the printer's own history.
type Task struct {
	TaskID        string    `json:"task_id"`
	Filename      string    `json:"filename"`
	FilePath      string    `json:"file_path"`
	Outcome       string    `json:"outcome" doc:"complete, failed, stopped or other: the words a job's outcome uses."`
	BeganAt       time.Time `json:"began_at"`
	EndedAt       time.Time `json:"ended_at"`
	PrintedLayers int       `json:"printed_layers"`
	TotalLayers   int       `json:"total_layers"`
	ErrorReason   int       `json:"error_reason" doc:"The printer's code for why the print failed, 0 when it has none."`
	HasTimeLapse  bool      `json:"has_time_lapse"`
	TimeLapsePath string    `json:"time_lapse_path,omitempty"`
}

var taskOutcomes = map[sdcp.TaskStatus]string{
	sdcp.TaskCompleted: "complete", sdcp.TaskFailed: "failed", sdcp.TaskStopped: "stopped",
}

// tasksOf is the printer's tasks as the API gives them, newest first.
func tasksOf(tasks []sdcp.Task) []Task {
	views := make([]Task, 0, len(tasks))
	for _, task := range tasks {
		view := Task{
			TaskID: task.ID, Filename: path.Base(task.FilePath), FilePath: task.FilePath, Outcome: "other",
			BeganAt: time.Unix(task.BeganAt, 0).UTC(), EndedAt: time.Unix(task.EndedAt, 0).UTC(),
			PrintedLayers: task.PrintedLayers, TotalLayers: task.Slice.TotalLayers, ErrorReason: task.ErrorReason,
			HasTimeLapse: task.TimeLapseStatus == sdcp.TimeLapseRecorded,
		}
		if outcome, known := taskOutcomes[task.Status]; known {
			view.Outcome = outcome
		}
		if view.HasTimeLapse {
			view.TimeLapsePath = task.TimeLapsePath
		}
		views = append(views, view)
	}
	sort.SliceStable(views, func(first, second int) bool { return views[first].BeganAt.After(views[second].BeganAt) })
	return views
}

type historyInput struct {
	Limit int `query:"limit" default:"20" minimum:"1" maximum:"100" doc:"At most this many tasks, newest first."`
}

type historyOutput struct {
	Body struct {
		Tasks []Task `json:"tasks"`
	}
}

type deleteHistoryInput struct {
	Body struct {
		TaskIDs []string `json:"task_ids" minItems:"1"`
	}
}

func (api *API) registerHistory() {
	tags := []string{"history"}
	huma.Register(api.huma, huma.Operation{
		OperationID: "get_history", Method: http.MethodGet, Path: "/history", Tags: tags,
		Summary:     "Read the printer's own print history",
		Description: "What the printer remembers of its prints, whoever started them. list_jobs is what carbonctl itself watched.",
	}, func(ctx context.Context, input *historyInput) (*historyOutput, error) {
		listed, err := api.ask(ctx, sdcp.CommandListHistory, nil)
		if err != nil {
			return nil, err
		}
		ids, err := listed.HistoryTaskIDs()
		if err != nil {
			return nil, huma.Error502BadGateway(err.Error())
		}
		output := &historyOutput{}
		output.Body.Tasks = []Task{}
		if len(ids) == 0 {
			return output, nil
		}
		ids = ids[:min(len(ids), input.Limit)]
		detailed, err := api.ask(ctx, sdcp.CommandTaskDetails, sdcp.TaskIDs{IDs: ids})
		if err != nil {
			return nil, err
		}
		tasks, err := detailed.Tasks()
		if err != nil {
			return nil, huma.Error502BadGateway(err.Error())
		}
		output.Body.Tasks = tasksOf(tasks)
		return output, nil
	})
	huma.Register(api.huma, huma.Operation{
		OperationID: "delete_history", Method: http.MethodPost, Path: "/history/delete", Tags: tags,
		Summary: "Delete tasks from the printer's history",
	}, func(ctx context.Context, input *deleteHistoryInput) (*commandOutput, error) {
		result, err := api.sendAccepted(ctx, sdcp.CommandDeleteHistory, sdcp.TaskIDs{IDs: input.Body.TaskIDs})
		return &commandOutput{Body: result}, err
	})
}
