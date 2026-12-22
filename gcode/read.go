package gcode

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
	"git.kuhree.com/kuhree.com/carbonctl/upload"
)

const (
	// ReadBytesPerSecondMaximum is how fast a file is read from the printer:
	// its one small board runs both the web server and the motion.
	ReadBytesPerSecondMaximum = 512 << 10
	// ReadTimeout is how long one read may take. At the rate above a file of
	// upload.FileMaximumBytes takes under 9 minutes.
	ReadTimeout = 15 * time.Minute
	// pieceBytes is how much is read between two pauses.
	pieceBytes = 64 << 10
	// sniffBytes is how much of an answer is looked at for HTML.
	sniffBytes = 512
)

var errHTML = errors.New("gcode: the printer answered with a web page, not the file")

func canRead(state printer.State, now time.Time) bool {
	return state.Connected && state.Phase == printer.PhaseIdle && !state.Job.Active() && now.Sub(state.ObservedAt) <= printer.StatusMaximumAge
}

func (library *Library) idle() bool {
	return canRead(library.config.Printer.State(), library.config.Now())
}

// paced reads no faster than ReadBytesPerSecondMaximum: each piece takes at
// least its share of a second, so a slow stretch earns no later burst.
type paced struct {
	ctx     context.Context
	source  io.Reader
	library *Library
	total   int64
}

func (reader *paced) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if !reader.library.idle() {
		return 0, ErrBusy
	}
	now := reader.library.config.Now
	started := now()
	count, err := reader.source.Read(buffer[:min(len(buffer), pieceBytes)])
	reader.total += int64(count)
	share := time.Duration(count) * time.Second / ReadBytesPerSecondMaximum
	if wait := share - now().Sub(started); wait > 0 {
		reader.library.config.Sleep(reader.ctx, wait)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		err = fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	return count, err
}

// read streams the file from the printer into the store.
func (library *Library) read(ctx context.Context, name string, listed Listed) (kept Copy, err error) {
	ctx, span := library.instruments.tracer.Start(ctx, "gcode.read")
	defer span.End()
	body := &paced{library: library}
	defer func() {
		library.instruments.countRead(ctx, err, body.total)
		if err != nil {
			span.RecordError(err)
		}
	}()
	if listed.Bytes > upload.FileMaximumBytes {
		return Copy{}, upload.ErrTooLarge
	}
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	if !library.idle() {
		return Copy{}, ErrBusy
	}
	response, err := library.fetch(ctx, name)
	if err != nil {
		return Copy{}, err
	}
	defer response.Body.Close()
	body.ctx, body.source = ctx, response.Body
	content := bufio.NewReaderSize(body, sniffBytes)
	start, err := content.Peek(sniffBytes)
	if err != nil && !errors.Is(err, io.EOF) {
		return Copy{}, err
	}
	if len(start) > 0 && strings.HasPrefix(http.DetectContentType(start), "text/html") {
		return Copy{}, errHTML
	}
	kept, err = library.config.Store.Add(name, content, listed.Bytes, listed.CreatedAt, library.config.Now())
	library.instruments.countKept(ctx, sourcePrinter, err)
	return kept, err
}

// fetch asks the printer's web server for a file in its storage.
func (library *Library) fetch(ctx context.Context, name string) (*http.Response, error) {
	segments := strings.Split(name, "/")
	for index, segment := range segments {
		segments[index] = url.PathEscape(segment)
	}
	address := strings.TrimSuffix(library.config.BaseURL, "/") + sdcp.LocalDirectory + "/" + strings.Join(segments, "/")
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	// Compressing would be more work for the printer's board.
	request.Header.Set("Accept-Encoding", "identity")
	response, err := library.config.HTTP.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	switch {
	case response.StatusCode == http.StatusNotFound:
		err = ErrNotKept
	case response.StatusCode != http.StatusOK:
		err = fmt.Errorf("gcode: the printer answered %s", response.Status)
	case strings.HasPrefix(response.Header.Get("Content-Type"), "text/html"):
		err = errHTML
	default:
		return response, nil
	}
	response.Body.Close()
	return nil, err
}
