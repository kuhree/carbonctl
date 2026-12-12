package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

type commandInput struct {
	Command int `path:"command" minimum:"0" doc:"The SDCP command number, such as 258 to list files."`
	Body    struct {
		Parameters map[string]any `json:"parameters,omitempty" doc:"The command's Data object, in the printer's own field names."`
	}
}

func (api *API) registerCommands() {
	huma.Register(api.huma, huma.Operation{
		OperationID: "send_command", Method: http.MethodPost, Path: "/commands/{command}", Tags: []string{"commands"},
		Summary:     "Send any SDCP command to the printer",
		Description: "The whole protocol, for what no other operation covers. The answer is the printer's own, refusals included. Only a command that would wreck a running print (moving or homing an axis, starting another print) is refused before it is sent.",
	}, func(ctx context.Context, input *commandInput) (*commandOutput, error) {
		var parameters any
		if input.Body.Parameters != nil {
			parameters = input.Body.Parameters
		}
		response, err := api.send(ctx, sdcp.Command(input.Command), parameters)
		return &commandOutput{Body: resultOf(response)}, err
	})
}
