// Package api is carbonctl's HTTP API: plain JSON over HTTP, described by an
// OpenAPI document that is generated from the operations registered here.
// Every client (MCP, the command line, the pages) goes through it, and it
// holds no rule of its own: it reads the service and sends commands to it.
package api

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/service"
	"git.kuhree.com/kuhree.com/carbonctl/session"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

// Version is the API's version, as the OpenAPI document states it.
const Version = "1.0.0"

// Document is the OpenAPI document as it is committed. A test fails when it
// differs from what the code generates; `go test ./api -update` rewrites it.
//
//go:embed openapi.json
var Document []byte

// Source is the printer as the API reads and commands it: the service.
type Source interface {
	State() printer.State
	Attributes() sdcp.Attributes
	Send(ctx context.Context, command sdcp.Command, parameters any) (sdcp.Response, error)
	Records(ctx context.Context, query store.Query) ([]store.Record, error)
	Jobs(ctx context.Context) ([]printer.Job, error)
	Subscribe() (<-chan service.Update, func())
}

type Config struct {
	Source Source
	Now    func() time.Time
}

type API struct {
	config Config
	mux    *http.ServeMux
	huma   huma.API
}

func New(config Config) *API {
	if config.Now == nil {
		config.Now = time.Now
	}
	description := huma.DefaultConfig("carbonctl", Version)
	description.Info.Description = "The Elegoo Centauri Carbon as carbonctl serves it: its status, its events and jobs, and every command the printer takes."
	description.CreateHooks = nil
	description.SchemasPath = ""
	api := &API{config: config, mux: http.NewServeMux()}
	api.huma = humago.New(api.mux, description)
	api.registerReading()
	api.registerStream()
	api.registerPrint()
	api.registerCommands()
	return api
}

func (api *API) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	api.mux.ServeHTTP(writer, request)
}

// Describe generates the OpenAPI document from the registered operations.
func (api *API) Describe() ([]byte, error) {
	compact, err := json.Marshal(api.huma.OpenAPI())
	if err != nil {
		return nil, err
	}
	var document bytes.Buffer
	if err := json.Indent(&document, compact, "", "  "); err != nil {
		return nil, err
	}
	document.WriteByte('\n')
	return document.Bytes(), nil
}

// send sends a command and turns what went wrong on the way into the HTTP
// error that says whose fault it was.
func (api *API) send(ctx context.Context, command sdcp.Command, parameters any) (sdcp.Response, error) {
	response, err := api.config.Source.Send(ctx, command, parameters)
	var refusal printer.Refusal
	switch {
	case err == nil:
		return response, nil
	case errors.As(err, &refusal):
		return response, huma.Error409Conflict(refusal.Error())
	case errors.Is(err, session.ErrNotConnected), errors.Is(err, session.ErrDisconnected), errors.Is(err, session.ErrTooManyPending):
		return response, huma.Error503ServiceUnavailable(err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return response, huma.Error504GatewayTimeout("the printer did not answer " + command.Name() + " in time")
	default:
		return response, huma.Error502BadGateway(err.Error())
	}
}

// sendAccepted is send for an operation that is only done when the printer
// accepts the command: a refusal by the printer is a conflict.
func (api *API) sendAccepted(ctx context.Context, command sdcp.Command, parameters any) (CommandResult, error) {
	response, err := api.send(ctx, command, parameters)
	if err != nil {
		return CommandResult{}, err
	}
	result := resultOf(response)
	if !result.IsAccepted {
		return result, huma.Error409Conflict("the printer refused " + command.Name() + ": " + result.Refusal)
	}
	return result, nil
}

type commandOutput struct {
	Body CommandResult
}
