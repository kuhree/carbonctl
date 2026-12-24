package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/camera"
	"git.kuhree.com/kuhree.com/carbonctl/client"
	"git.kuhree.com/kuhree.com/carbonctl/gcode"
	"git.kuhree.com/kuhree.com/carbonctl/mcp"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/service"
	"git.kuhree.com/kuhree.com/carbonctl/session"
	"git.kuhree.com/kuhree.com/carbonctl/store"
	"git.kuhree.com/kuhree.com/carbonctl/telemetry"
	"git.kuhree.com/kuhree.com/carbonctl/upload"
	"git.kuhree.com/kuhree.com/carbonctl/web"
)

const (
	// headerTimeout is how long a client may take to send a request's
	// headers. There is no limit on writing: the event stream stays open.
	headerTimeout = 5 * time.Second
	// shutdownTimeout is how long the server waits for requests to finish
	// and telemetry to flush once it is told to stop.
	shutdownTimeout = 5 * time.Second
	eventsFilename  = "events.jsonl"
	gcodeDirectory  = "gcode"
)

var errNotLoopback = errors.New("the listen address must be a loopback address: the API has no sign-in of its own")

type serveConfig struct {
	listenAddress  string
	printerAddress string
	websocketURL   string
	uploadURL      string
	stateDirectory string
	// allowedHosts are the names, besides loopback, that requests may use.
	allowedHosts []string
}

func serve(ctx context.Context, words []string, journal io.Writer) error {
	var config serveConfig
	flags := flag.NewFlagSet("carbonctl serve", flag.ContinueOnError)
	flags.SetOutput(journal)
	flags.StringVar(&config.listenAddress, "listen", "127.0.0.1:9086", "the loopback address the API listens on")
	flags.StringVar(&config.printerAddress, "printer", "", "the printer's address")
	flags.StringVar(&config.websocketURL, "printer-websocket", "", "the printer's websocket, when it is not ws://<printer>:3030/websocket")
	flags.StringVar(&config.uploadURL, "printer-upload", "", "where the printer takes uploads, when it is not http://<printer>")
	flags.StringVar(&config.stateDirectory, "state-directory", ".", "where the event log and the G-code are kept")
	flags.Func("allowed-host", "a host name, besides loopback, that the API answers to, such as the one a proxy serves it under; may be repeated", func(name string) error {
		if name == "" || strings.ContainsAny(name, "/:") {
			return errors.New("a host name alone, with no scheme, port or path")
		}
		config.allowedHosts = append(config.allowedHosts, name)
		return nil
	})
	if err := flags.Parse(words); err != nil {
		return err
	}
	if config.printerAddress == "" {
		return errors.New("serve needs --printer, the printer's address")
	}
	if config.websocketURL == "" {
		config.websocketURL = "ws://" + net.JoinHostPort(config.printerAddress, strconv.Itoa(sdcp.WebsocketPort)) + "/websocket"
	}
	if config.uploadURL == "" {
		config.uploadURL = "http://" + config.printerAddress
	}
	listener, err := listenOnLoopback(config.listenAddress)
	if err != nil {
		return err
	}
	defer listener.Close()

	shutdownTelemetry, err := telemetry.Setup(ctx, version, journal)
	if err != nil {
		return err
	}
	defer func() {
		flushing, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		_ = shutdownTelemetry(flushing)
	}()
	return serveOn(ctx, listener, config)
}

func listenOnLoopback(address string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, errNotLoopback
	}
	return net.Listen("tcp", address)
}

// serveOn joins the parts and runs until the context ends: the store, the
// service, the session to the printer, and the API with MCP and the page beside it.
func serveOn(ctx context.Context, listener net.Listener, config serveConfig) error {
	events, err := store.OpenFile(filepath.Join(config.stateDirectory, eventsFilename))
	if err != nil {
		return err
	}
	defer events.Close()
	printerService, err := service.New(ctx, service.Config{Store: events, HomePath: filepath.Join(config.stateDirectory, "home.json")})
	if err != nil {
		return err
	}
	printerSession, err := session.New(session.Config{
		URL:          config.websocketURL,
		OnMessage:    printerService.HandleMessage,
		OnDisconnect: printerService.HandleDisconnect,
	})
	if err != nil {
		return err
	}
	printerService.SetRequester(printerSession)

	library, err := openLibrary(config, printerService)
	if err != nil {
		return err
	}
	followJobs := library.FollowJobs(printerService)

	operations, err := client.Operations(api.Document)
	if err != nil {
		return err
	}
	printerAPI := api.New(api.Config{
		Source:     printerService,
		Connection: printerSession,
		GCode:      library,
		Camera:     camera.Camera{Requester: printerService, HTTP: &http.Client{}, MeterProvider: otel.GetMeterProvider()},
		Uploader:   upload.Uploader{BaseURL: config.uploadURL, HTTP: &http.Client{}, MeterProvider: otel.GetMeterProvider()},
	})
	mux := http.NewServeMux()
	mux.Handle("/", otelhttp.RouteMiddleware(printerAPI))
	mux.Handle("GET /{$}", web.Handler())
	mux.Handle("GET "+web.AssetPrefix, web.Handler())
	mux.Handle("/mcp", mcp.NewHandler(mcp.NewServer(version, operations, client.Client{
		BaseURL: "http://carbonctl", HTTP: client.Through(printerAPI),
	})))
	server := &http.Server{
		Handler:           measured(guarded(config.allowedHosts, mux)),
		ReadHeaderTimeout: headerTimeout,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	var workers sync.WaitGroup
	workers.Go(func() { printerSession.Run(ctx) })
	workers.Go(func() { printerService.KeepFresh(ctx) })
	workers.Go(func() { followJobs(ctx) })
	workers.Go(func() {
		<-ctx.Done()
		stopping, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if server.Shutdown(stopping) != nil {
			_ = server.Close()
		}
	})
	slog.InfoContext(ctx, "carbonctl is serving", "listen", listener.Addr().String(), "printer", config.websocketURL, "version", version)
	err = server.Serve(listener)
	workers.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// openLibrary is the G-code kept in the state directory, read from the
// printer's HTTP side.
func openLibrary(config serveConfig, printerService *service.Service) (*gcode.Library, error) {
	kept, err := gcode.OpenStore(filepath.Join(config.stateDirectory, gcodeDirectory), time.Now())
	if err != nil {
		return nil, err
	}
	return gcode.New(gcode.Config{Store: kept, Printer: printerService, BaseURL: config.uploadURL, HTTP: &http.Client{}})
}

// measured wraps the server's routes so each request's span and metrics carry
// the route that answered it. The API's routes sit in a mux of their own
// inside the outer one, and the outer pattern for all of them is "/": the
// route middleware around each mux reports the innermost match.
func measured(routes http.Handler, options ...otelhttp.Option) http.Handler {
	options = append([]otelhttp.Option{otelhttp.WithSpanNameFormatter(spanName), otelhttp.WithRouteTracking()}, options...)
	return otelhttp.NewHandler(otelhttp.RouteMiddleware(routes), "carbonctl", options...)
}

// spanName names a span by the route's pattern, which already begins with
// the method, and by the method alone before a route has matched: a path
// can hold a file's name, and a span's name should not.
func spanName(_ string, request *http.Request) string {
	if request.Pattern == "" {
		return request.Method
	}
	if strings.HasPrefix(request.Pattern, request.Method+" ") {
		return request.Pattern
	}
	return request.Method + " " + request.Pattern
}
