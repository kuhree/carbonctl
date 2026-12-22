package gcode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/upload"
)

var (
	ErrBusy = errors.New("file reads need a connected, idle printer")
	// ErrPath says the path is not a file in the printer's own storage.
	ErrPath = errors.New("only files under " + sdcp.LocalDirectory + "/ are read")
	// ErrNotKept says no copy is kept and the printer does not have the file.
	ErrNotKept = errors.New("no copy of the file is kept and the printer does not have it")
	// ErrUnreachable says the printer could not be asked and no copy serves.
	ErrUnreachable = errors.New("the printer is unreachable and no copy of the file is kept")
)

// noTime is Choose's "now".
var noTime time.Time

// Requester sends a command to the printer: the service.
type Requester interface {
	State() printer.State
	Send(ctx context.Context, command sdcp.Command, parameters any) (sdcp.Response, error)
}

type Config struct {
	Store   *Store
	Printer Requester
	// BaseURL is the printer's HTTP side, such as http://192.0.2.10.
	BaseURL string
	// HTTP reads the files. ReadTimeout bounds each read.
	HTTP *http.Client
	// Now and Sleep are the clock; a test passes its own.
	Now            func() time.Time
	Sleep          func(ctx context.Context, duration time.Duration)
	Logger         *slog.Logger
	MeterProvider  metric.MeterProvider
	TracerProvider trace.TracerProvider
}

// Library keeps the G-code of the files on the printer and gives it back.
type Library struct {
	config      Config
	instruments instruments
	// reading holds the one read of the printer that may run.
	reading chan struct{}
}

func New(config Config) (*Library, error) {
	if config.HTTP == nil {
		config.HTTP = http.DefaultClient
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Sleep == nil {
		config.Sleep = sleep
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	instruments, err := newInstruments(config)
	return &Library{config: config, instruments: instruments, reading: make(chan struct{}, 1)}, err
}

func sleep(ctx context.Context, duration time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(duration):
	}
}

// Content is one kept file, open.
type Content struct {
	Copy Copy
	// Compressed is the content gzipped. The caller closes it.
	Compressed *os.File
}

func (content Content) Close() error { return content.Compressed.Close() }

// Keep keeps a copy of a file the printer has just taken. A failure is logged
// and counted here: the caller's own work does not fail for it.
func (library *Library) Keep(ctx context.Context, name string, content io.Reader) error {
	ctx, span := library.instruments.tracer.Start(ctx, "gcode.keep")
	defer span.End()
	now := library.config.Now()
	_, err := library.config.Store.Add(name, content, -1, now, now)
	library.instruments.countKept(ctx, sourceUpload, err)
	if err != nil {
		span.RecordError(err)
		library.config.Logger.WarnContext(ctx, "a copy of an uploaded file was not kept", "file", name, "error", err)
	}
	return err
}

// Get is the file at the path as it stood at the time (the zero time is now):
// the kept copy, or one read from the printer and kept.
func (library *Library) Get(ctx context.Context, filePath string, at time.Time) (Content, error) {
	name, ok := NameOf(filePath)
	if !ok {
		return Content{}, ErrPath
	}
	listed, listErr := library.listed(ctx, name)
	chosen, verdict, err := library.choose(name, listed, at)
	switch {
	case err != nil:
		return Content{}, err
	case verdict == ReadFromPrinter:
		return library.readOnce(ctx, name, *listed, at, false)
	case verdict == Kept:
		return library.open(chosen)
	case listErr != nil:
		return Content{}, fmt.Errorf("%w: %w", ErrUnreachable, listErr)
	default:
		return Content{}, ErrNotKept
	}
}

func (library *Library) choose(name string, listed *Listed, at time.Time) (Copy, Verdict, error) {
	copies, err := library.config.Store.Copies()
	if err != nil {
		return Copy{}, NotKept, err
	}
	chosen, verdict := Choose(copies, name, listed, at)
	return chosen, verdict, nil
}

func (library *Library) open(kept Copy) (Content, error) {
	compressed, err := library.config.Store.Content(kept)
	return Content{Copy: kept, Compressed: compressed}, err
}

// listed is the printer's entry for the file, nil when it has none.
func (library *Library) listed(ctx context.Context, name string) (*Listed, error) {
	filePath := sdcp.LocalDirectory + "/" + name
	response, err := library.config.Printer.Send(ctx, sdcp.CommandListFiles, sdcp.InDirectory{Path: path.Dir(filePath)})
	if err != nil {
		return nil, err
	}
	if response.Acknowledgement != sdcp.Accepted {
		return nil, nil
	}
	files, err := response.Files()
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if file.Path == filePath && file.Kind == sdcp.KindFile {
			return &Listed{Bytes: file.Bytes, CreatedAt: time.Unix(file.CreatedAt, 0).UTC()}, nil
		}
	}
	return nil, nil
}

// readOnce waits for its turn, and reads only if the read before it did not
// keep this file. When the printer cannot give it, an older copy serves.
func (library *Library) readOnce(ctx context.Context, name string, listed Listed, at time.Time, exact bool) (Content, error) {
	select {
	case library.reading <- struct{}{}:
	case <-ctx.Done():
		return Content{}, ctx.Err()
	}
	defer func() { <-library.reading }()
	chosen, verdict, err := library.choose(name, &listed, at)
	if err != nil {
		return Content{}, err
	}
	if verdict == Kept {
		return library.open(chosen)
	}
	read, err := library.read(ctx, name, listed)
	if err == nil {
		return library.open(read)
	}
	if exact || !errors.Is(err, ErrUnreachable) && !errors.Is(err, ErrNotKept) {
		return Content{}, err
	}
	if chosen, verdict, chooseErr := library.choose(name, nil, at); chooseErr == nil && verdict == Kept {
		return library.open(chosen)
	}
	return Content{}, err
}

// Preview uses a matching saved version without asking the printer to list
// the directory again. A historical picture never substitutes today's file.
func (library *Library) Preview(ctx context.Context, filePath string, listed Listed, at time.Time) (Content, error) {
	name, ok := NameOf(filePath)
	if !ok || !IsGCode(name) {
		return Content{}, ErrPath
	}
	if !at.IsZero() {
		return library.KeptCopy(filePath, at)
	}
	if !listed.CreatedAt.IsZero() {
		chosen, verdict, err := library.choose(name, &listed, noTime)
		if err != nil {
			return Content{}, err
		}
		if verdict == Kept {
			return library.open(chosen)
		}
	}
	if !library.idle() {
		return Content{}, ErrBusy
	}
	entry, err := library.listed(ctx, name)
	if err != nil {
		return Content{}, ErrUnreachable
	}
	if entry == nil || !listed.CreatedAt.IsZero() && (entry.Bytes != listed.Bytes || !entry.CreatedAt.Equal(listed.CreatedAt)) {
		return Content{}, ErrNotKept
	}
	return library.readOnce(ctx, name, *entry, noTime, true)
}

// KeptCopy never lists or reads files on the printer.
func (library *Library) KeptCopy(filePath string, at time.Time) (Content, error) {
	name, ok := NameOf(filePath)
	if !ok {
		return Content{}, ErrPath
	}
	chosen, verdict, err := library.choose(name, nil, at)
	if err != nil {
		return Content{}, err
	}
	if verdict != Kept {
		return Content{}, ErrNotKept
	}
	return library.open(chosen)
}

// Fresh reads the bytes currently on the printer. A cached name and size
// cannot establish that an existing corrected copy is safe to reuse.
func (library *Library) Fresh(ctx context.Context, name string, listed Listed) (Content, error) {
	if !upload.ValidName(name) || !IsGCode(name) {
		return Content{}, ErrPath
	}
	select {
	case library.reading <- struct{}{}:
	case <-ctx.Done():
		return Content{}, ctx.Err()
	}
	defer func() { <-library.reading }()
	copy, err := library.read(ctx, name, listed)
	if err != nil {
		return Content{}, err
	}
	return library.open(copy)
}
