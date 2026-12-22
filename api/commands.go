package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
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
		Summary:     "Send an SDCP command to the printer",
		Description: "The whole protocol, for what no other operation covers. The answer is the printer's own, refusals included. Use start, pause, resume and stop for print control.",
	}, func(ctx context.Context, input *commandInput) (*commandOutput, error) {
		command := sdcp.Command(input.Command)
		if printer.Control(command) {
			return api.control(ctx, command)
		}
		if command == sdcp.CommandStartPrint {
			return nil, huma.Error409Conflict("refused: use start; raw print control skips safety checks")
		}
		if command == sdcp.CommandRenameFile || command == sdcp.CommandDeleteFiles {
			if !api.files.TryLock() {
				return nil, huma.Error409Conflict("file operation underway")
			}
			defer api.files.Unlock()
		}
		var parameters any
		if input.Body.Parameters != nil {
			parameters = input.Body.Parameters
		}
		response, err := api.send(ctx, sdcp.Command(input.Command), parameters)
		result := resultOf(response)
		if err == nil && command == sdcp.CommandSetStatus {
			result.Note = api.config.Source.State().HeldNote
		}
		return &commandOutput{Body: result}, err
	})
}
