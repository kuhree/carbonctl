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
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/service"
	"git.kuhree.com/kuhree.com/carbonctl/session"
	"git.kuhree.com/kuhree.com/carbonctl/store"
	"git.kuhree.com/kuhree.com/carbonctl/upload"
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
	StartPrint(ctx context.Context, parameters sdcp.StartPrint) (printer.State, error)
	CancelWaiting() bool
}

// Connection is the session to the printer, asked why it is down.
type Connection interface {
	LastError() error
}

// Camera is the printer's camera.
type Camera interface {
	Snapshot(ctx context.Context) ([]byte, error)
	Open(ctx context.Context) (stream io.ReadCloser, contentType string, err error)
}

// Uploader sends a file to the printer.
type Uploader interface {
	Upload(ctx context.Context, name string, content io.Reader) (upload.Result, error)
}

type Config struct {
	Source Source
	// Connection may be nil: the status then gives no reason for a missing
	// connection.
	Connection Connection
	Camera     Camera
	Uploader   Uploader
	// GCode may be nil: the server then keeps none.
	GCode GCode
	Now   func() time.Time
}

type API struct {
	files               sync.Mutex
	controls            sync.Mutex
	interrupts          atomic.Uint64
	confirmationTimeout time.Duration
	config              Config
	mux                 *http.ServeMux
	huma                huma.API
}

func New(config Config) *API {
	if config.Now == nil {
		config.Now = time.Now
	}
	description := huma.DefaultConfig("carbonctl", Version)
	description.Info.Description = "The Elegoo Centauri Carbon as carbonctl serves it: its status, its events and jobs, and every command the printer takes."
	description.CreateHooks = nil
	description.SchemasPath = ""
	api := &API{config: config, confirmationTimeout: printer.StartConfirmationTimeout, mux: http.NewServeMux()}
	api.huma = humago.New(api.mux, description)
	api.registerReading()
	api.registerStream()
	api.registerPrint()
	api.registerFiles()
	api.registerGCode()
	api.registerHistory()
	api.registerMachine()
	api.registerCamera()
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
	return response, problem(err, "the printer did not answer "+command.Name()+" in time")
}

// problem is the HTTP error for what went wrong between the API and the
// printer, nil for nil.
func problem(err error, onTimeout string) error {
	var guarded printer.Refusal
	var startRefused service.StartRefused
	var uploadRefused upload.Refused
	switch {
	case err == nil:
		return nil
	case errors.As(err, &guarded):
		return huma.Error409Conflict(guarded.Error())
	case errors.As(err, &startRefused):
		return huma.Error409Conflict(startRefused.Error())
	case errors.As(err, &uploadRefused):
		return huma.Error409Conflict(uploadRefused.Error())
	case errors.Is(err, upload.ErrTooLarge):
		return huma.Error413RequestEntityTooLarge(err.Error())
	case errors.Is(err, session.ErrNotConnected), errors.Is(err, session.ErrDisconnected), errors.Is(err, session.ErrTooManyPending):
		return huma.Error503ServiceUnavailable(err.Error())
	case errors.Is(err, service.ErrHomeCancelled), errors.Is(err, service.ErrHomeAbandoned):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, service.ErrStartNotConfirmed):
		return huma.Error504GatewayTimeout(err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return huma.Error504GatewayTimeout(onTimeout)
	default:
		return huma.Error502BadGateway(err.Error())
	}
}

// ask is send for a command whose answer is only of use when the printer
// accepted it.
func (api *API) ask(ctx context.Context, command sdcp.Command, parameters any) (sdcp.Response, error) {
	response, err := api.send(ctx, command, parameters)
	if err != nil {
		return response, err
	}
	if response.Acknowledgement != sdcp.Accepted {
		return response, huma.Error409Conflict("the printer refused " + command.Name() + ": " + sdcp.Refusal(command, response.Acknowledgement))
	}
	return response, nil
}

// sendAccepted is send for an operation that is only done when the printer
// accepts the command: a refusal by the printer is a conflict.
func (api *API) sendAccepted(ctx context.Context, command sdcp.Command, parameters any) (CommandResult, error) {
	response, err := api.ask(ctx, command, parameters)
	return resultOf(response), err
}

type commandOutput struct {
	Body CommandResult
}

// status is the state as the API gives it, with the reason for a missing
// connection when the session is known.
func (api *API) status(state printer.State) Status {
	status := statusOf(state, api.config.Now())
	if api.config.Connection == nil {
		return status
	}
	return withDisconnection(status, api.config.Connection.LastError())
}
