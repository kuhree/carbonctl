package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

func (api *API) registerPrint() {
	simple := func(id, path, summary, description string, command sdcp.Command) {
		huma.Register(api.huma, huma.Operation{
			OperationID: id, Method: http.MethodPost, Path: path, Tags: []string{"print"},
			Summary: summary, Description: description,
		}, func(ctx context.Context, _ *struct{}) (*commandOutput, error) {
			result, err := api.sendAccepted(ctx, command, nil)
			return &commandOutput{Body: result}, err
		})
	}
	simple("pause", "/print/pause", "Pause the print",
		"The printer finishes its move, parks and keeps its temperatures. The phase goes pausing, then paused.", sdcp.CommandPausePrint)
	simple("resume", "/print/resume", "Resume the paused print",
		"The phase goes resuming, then printing.", sdcp.CommandResumePrint)
	simple("stop", "/print/stop", "Stop the print for good",
		"The job ends as stopped and cannot be resumed.", sdcp.CommandStopPrint)
}
