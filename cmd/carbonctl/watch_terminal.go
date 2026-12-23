package main

import (
	"context"
	"encoding/json"
	"fmt"
	"git.kuhree.com/kuhree.com/carbonctl/api"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
	"golang.org/x/sys/unix"
)

const (
	escapeWaitMilliseconds = 80
	keyPollMilliseconds    = 500
	refreshAgeInterval     = time.Second
	copyRetryInterval      = 15 * time.Second
	copyAttempts           = 5
)

// cellPixels is a character cell's size as the window reports it, zero when
// it does not.
func cellPixels(file *os.File) cellSize {
	size, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	if err != nil || size.Col == 0 || size.Row == 0 {
		return cellSize{}
	}
	cell := cellSize{width: int(size.Xpixel / size.Col), height: int(size.Ypixel / size.Row)}
	if cell.width == 0 || cell.height == 0 {
		return cellSize{}
	}
	return cell
}

// picturesWanted is whether to ask the terminal for pictures at all. A picture
// is in color, and tmux does not pass the protocol through as it is.
func picturesWanted(braille bool) bool {
	return !braille && os.Getenv("NO_COLOR") == "" && os.Getenv("TMUX") == ""
}

func dimensions(file *os.File) (int, int, bool) {
	size, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, false
	}
	if size.Col == 0 || size.Row == 0 {
		return watchWidthDefault, watchHeightDefault, true
	}
	return min(maximumColumns, int(size.Col)), min(maximumRows, int(size.Row)), true
}

// keyDecoder turns input bytes into keys, and keeps a terminal's answers from
// being read as keys.
type keyDecoder struct {
	// state is 0, ESC, '[' or 'O' inside a sequence, '_' inside a string and
	// '\\' at the ESC that may end it.
	state byte
	held  []byte
}

// A terminal's answer is held up to this many bytes.
const replyMaximumBytes = 64

func (d *keyDecoder) hold(k byte) {
	if len(d.held) < replyMaximumBytes {
		d.held = append(d.held, k)
	}
}

// decode returns the key a byte completes, and the answer it completes: "_..."
// for a string, "[..." for a control sequence.
func (d *keyDecoder) decode(k byte) (byte, string) {
	switch d.state {
	case '_':
		if k == 27 {
			d.state = '\\'
		} else {
			d.hold(k)
		}
		return 0, ""
	case '\\':
		d.state = 0
		if k == '\\' {
			return 0, "_" + string(d.held)
		}
		return 0, ""
	}
	if k == 27 {
		d.state = 27
		return 0, ""
	}
	if d.state == 27 && (k == '[' || k == 'O' || k == '_') {
		d.state, d.held = k, d.held[:0]
		return 0, ""
	}
	if d.state == '[' || d.state == 'O' {
		if k >= ' ' && k < '@' {
			d.hold(k)
			return 0, ""
		}
		d.state = 0
		if k >= 'A' && k <= 'D' {
			return upKey + k - 'A', ""
		}
		return 0, "[" + string(d.held) + string(k)
	}
	d.state = 0
	if k >= 128 {
		return 0, ""
	}
	return k, ""
}

// keyboard reads keys and the terminal's answers until the context ends. It
// reports whether it could: only then may the terminal be asked anything.
func keyboard(ctx context.Context, keys chan<- byte, replies chan<- string) (func(), bool) {
	fd := int(os.Stdin.Fd())
	original, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return func() {}, false
	}
	mode := *original
	mode.Lflag &^= unix.ECHO | unix.ICANON | unix.IEXTEN
	mode.Iflag &^= unix.IXON
	mode.Cc[unix.VMIN] = 1
	mode.Cc[unix.VTIME] = 0
	mode.Cc[unix.VSUSP] = 0
	if unix.IoctlSetTermios(fd, unix.TCSETS, &mode) != nil {
		return func() {}, false
	}
	go func() {
		descriptors := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		var key [1]byte
		var decoder keyDecoder
		for ctx.Err() == nil {
			wait := keyPollMilliseconds
			if decoder.state == 27 {
				wait = escapeWaitMilliseconds
			}
			n, err := unix.Poll(descriptors, wait)
			if err == nil && n == 0 && decoder.state != 0 && decoder.state != 27 {
				// A sequence that stopped halfway is dropped.
				decoder.state = 0
			}
			if err == nil && n == 0 && decoder.state == 27 {
				decoder.state = 0
				select {
				case keys <- 27:
				case <-ctx.Done():
					return
				}
			}
			if err == unix.EINTR || err == nil && n == 0 {
				continue
			}
			if err != nil || ctx.Err() != nil {
				return
			}
			if n, err := unix.Read(fd, key[:]); n != 1 || err != nil {
				close(keys)
				return
			}
			pressed, reply := decoder.decode(key[0])
			if reply != "" {
				select {
				case replies <- reply:
				case <-ctx.Done():
					return
				}
			}
			select {
			case keys <- pressed:
			case <-ctx.Done():
				return
			}
		}
	}()
	return func() { unix.IoctlSetTermios(fd, unix.TCSETS, original) }, true
}

type drawing struct {
	task     string
	layers   toolpath.Layers
	message  string
	estimate string
}

func (watcher *watcher) fetch(ctx context.Context, job printer.Job, file api.File) drawing {
	result := drawing{task: job.TaskID, message: "Could not load saved G-code"}
	identity, timeout := "get_kept_gcode", watchRequestTimeout
	arguments := map[string]any{"path": job.Filename, "at": job.StartedAt.Format(time.RFC3339Nano)}
	if file.Path != "" {
		const fileTimeout = 10 * time.Minute
		identity, timeout = "get_gcode", fileTimeout
		arguments = map[string]any{"path": file.Path, "created_at": file.CreatedAt.Format(time.RFC3339Nano), "size_bytes": file.Bytes}
	}
	operation, err := watcher.operation(identity)
	if err != nil {
		return result
	}
	request, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	response, err := watcher.caller.Call(request, operation, arguments, nil)
	if err != nil {
		return result
	}
	if response.StatusCode == http.StatusNotFound {
		result.message = "No saved G-code"
		return result
	}
	if response.StatusCode == http.StatusConflict {
		result.message = "Not saved · reopen when the printer is idle"
		return result
	}
	if response.IsError() || ctx.Err() != nil {
		return result
	}
	result.estimate = slicerEstimate(response.Body)
	result.layers = toolpath.Slice(response.Body)
	result.message = "No supported layers in saved G-code"
	if job.Active() && job.TotalLayers > 0 && len(result.layers.Paths) != 0 && job.TotalLayers != len(result.layers.Paths) {
		return drawing{task: job.TaskID, message: "Saved layer count differs from printer"}
	}
	return result
}

func (watcher *watcher) listFiles(ctx context.Context, out chan<- []api.File) {
	request, cancel := context.WithTimeout(ctx, watchRequestTimeout)
	defer cancel()
	operation, err := watcher.operation("list_files")
	var list struct{ Files []api.File }
	if err == nil {
		result, err := watcher.caller.Call(request, operation, nil, nil)
		if err == nil && !result.IsError() && json.Unmarshal(result.Body, &list) == nil {
			out <- list.Files
			return
		}
	}
	out <- nil
}
func (watcher *watcher) terminal(ctx context.Context, file *os.File) error {
	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGHUP, syscall.SIGQUIT)
	resize := make(chan os.Signal, 1)
	signal.Notify(resize, syscall.SIGWINCH)
	defer signal.Stop(resize)
	keys := make(chan byte)
	replies := make(chan string)
	restore, raw := keyboard(ctx, keys, replies)
	defer restore()
	defer cancel()
	defer fmt.Fprint(file, escapeLeaveScreen)
	fmt.Fprint(file, escapeEnterScreen)
	var asked time.Time
	if raw && picturesWanted(watcher.braille) {
		fmt.Fprint(file, graphicsQuery)
		asked = time.Now()
	}
	updates := make(chan watchView)
	watcher.publish = func(view watchView) {
		select {
		case updates <- view:
		case <-ctx.Done():
		}
	}
	go watcher.run(ctx, true)
	return watcher.display(ctx, file, input{keys: keys, replies: replies, resize: resize, asked: asked}, updates)
}

// input is what the terminal sends.
type input struct {
	keys    <-chan byte
	replies <-chan string
	resize  <-chan os.Signal
	// asked is when the terminal was asked for pictures, zero if it was not.
	asked time.Time
}

func (watcher *watcher) display(ctx context.Context, file *os.File, terminal input, updates <-chan watchView) error {
	ticker := time.NewTicker(refreshAgeInterval)
	defer ticker.Stop()
	width, height, _ := dimensions(file)
	color := os.Getenv("NO_COLOR") == ""
	drawings := make(chan drawing)
	var view watchView
	var previous []watchLine
	clear := ""
	var request copyRequest
	var listing chan []api.File
	var model modelCache
	var pictures screenPictures
	graphics, cell, answered := false, cellPixels(file), cellSize{}
	// Deferred so that an interrupt or an error leaves no picture behind.
	defer func() {
		if graphics {
			fmt.Fprint(file, pictures.leave())
		}
	}()
	for {
		if request.prepare(&view) {
			next, cancel := context.WithCancel(ctx)
			request.cancel = cancel
			go watcher.loadDrawing(ctx, next, request.job, request.file, drawings)
		}
		view.SilentSeconds = time.Since(view.Received).Seconds()
		if view.page != fileModel && view.page != jobModel {
			model = modelCache{}
		}
		view.Cell = cellSize{}
		if graphics {
			view.Cell = cell
			if view.Cell.width == 0 {
				view.Cell = answered
			}
		}
		lines := renderView(view, width, height, &model)
		changes := renderChanges(previous, lines, color)
		if graphics {
			changes += pictures.changes(lines, view.Layers)
		}
		if changes != "" {
			// Synchronized output: the terminal shows the frame whole.
			if _, err := fmt.Fprint(file, "\x1b[?2026h"+clear+changes+"\x1b[?2026l"); err != nil {
				return err
			}
			clear = ""
		}
		previous = lines
		select {
		case <-ctx.Done():
			return nil
		case <-terminal.resize:
			var ok bool
			width, height, ok = dimensions(file)
			if !ok {
				return nil
			}
			cell = cellPixels(file)
			// The clear drops what was placed; delete it and send it anew.
			if graphics {
				clear = pictures.leave()
			}
			previous = nil
			clear += "\x1b[H\x1b[2J"
		case reply := <-terminal.replies:
			if size, ok := cellAnswer(reply); ok {
				answered = size
			}
			if !terminal.asked.IsZero() && time.Since(terminal.asked) < graphicsAnswerLimit && isGraphicsAnswer(reply) {
				graphics = true
			}
		case key, ok := <-terminal.keys:
			if !ok || key == 'q' && view.page != filterPage || key == 3 {
				return nil
			}
			if view.navigate(key) && listing == nil {
				listing = make(chan []api.File, 1)
				go watcher.listFiles(ctx, listing)
			}
		case files := <-listing:
			listing = nil
			view.listed(files)
		case update := <-updates:
			update.acceptPreview(view.preview)
			if view.Problem != "" && update.Problem == "" && len(view.Layers.Paths) == 0 {
				request.attempts = 0
				request.retry = time.Time{}
			}
			view = update
		case result := <-drawings:
			request.loading = false
			if result.task == request.job.TaskID {
				previous = nil
				view.estimate = result.estimate
				view.Layers, view.Message = result.layers, result.message
				request.retry = time.Now().Add(copyRetryInterval)
			}
		case <-ticker.C:
		}
	}
}

func (v *watchView) acceptPreview(p preview) {
	jobs := v.Jobs
	v.preview = p
	v.Jobs = jobs
	if p.job().TaskID != v.job().TaskID {
		v.selection = selection{}
		if v.page == jobModel {
			v.page = jobsPage
		}
	}
}

type copyRequest struct {
	file     api.File
	cancel   context.CancelFunc
	job      printer.Job
	attempts int
	loading  bool
	retry    time.Time
}

func (request *copyRequest) prepare(view *watchView) bool {
	job := view.job()
	if view.page == filesPage || view.page == filterPage {
		if request.file.Path == "" {
			return false
		}
		job = printer.Job{}
	}
	if request.selectJob(job, view.opened()) {
		view.Layers = toolpath.Layers{}
		view.Message = "Loading saved G-code…"
		view.Layer = 0
	}
	if !request.ready(job, time.Now(), len(view.Layers.Paths) > 0) {
		return false
	}
	request.attempts++
	request.loading = true
	return true
}
func (request *copyRequest) selectJob(job printer.Job, file api.File) bool {
	if request.job.TaskID == job.TaskID && request.job.Filename == job.Filename {
		return false
	}
	if request.cancel != nil {
		request.cancel()
	}
	*request = copyRequest{job: job, file: file, loading: request.loading}
	return true
}

func (request copyRequest) ready(job printer.Job, now time.Time, hasLayers bool) bool {
	if request.loading || job.Filename == "" || hasLayers {
		return false
	}
	return request.attempts == 0 || request.file.Path == "" && job.Active() && request.attempts < copyAttempts && now.After(request.retry)
}

func (watcher *watcher) loadDrawing(ctx, request context.Context, job printer.Job, file api.File, drawings chan<- drawing) {
	result := watcher.fetch(request, job, file)
	if request.Err() != nil {
		result = drawing{}
	}
	select {
	case drawings <- result:
	case <-ctx.Done():
	}
}
