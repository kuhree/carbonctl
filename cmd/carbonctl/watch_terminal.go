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

type keyDecoder byte

func (d *keyDecoder) decode(k byte) byte {
	if k == 27 {
		*d = 27
		return 0
	}
	if *d == 27 && (k == '[' || k == 'O') {
		*d = keyDecoder(k)
		return 0
	}
	if *d == '[' || *d == 'O' {
		if k >= ' ' && k < '@' {
			return 0
		}
		*d = 0
		if k >= 'A' && k <= 'D' {
			return upKey + k - 'A'
		}
		return 0
	}
	*d = 0
	if k >= 128 {
		return 0
	}
	return k
}
func keyboard(ctx context.Context, keys chan<- byte) func() {
	fd := int(os.Stdin.Fd())
	original, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return func() {}
	}
	mode := *original
	mode.Lflag &^= unix.ECHO | unix.ICANON | unix.IEXTEN
	mode.Iflag &^= unix.IXON
	mode.Cc[unix.VMIN] = 1
	mode.Cc[unix.VTIME] = 0
	mode.Cc[unix.VSUSP] = 0
	if unix.IoctlSetTermios(fd, unix.TCSETS, &mode) != nil {
		return func() {}
	}
	go func() {
		descriptors := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		var key [1]byte
		var decoder keyDecoder
		for ctx.Err() == nil {
			wait := keyPollMilliseconds
			if decoder == 27 {
				wait = escapeWaitMilliseconds
			}
			n, err := unix.Poll(descriptors, wait)
			if err == nil && n == 0 && decoder == 27 {
				decoder = 0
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
			select {
			case keys <- decoder.decode(key[0]):
			case <-ctx.Done():
				return
			}
		}
	}()
	return func() { unix.IoctlSetTermios(fd, unix.TCSETS, original) }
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
	restore := keyboard(ctx, keys)
	defer restore()
	defer cancel()
	defer fmt.Fprint(file, escapeLeaveScreen)
	fmt.Fprint(file, escapeEnterScreen)
	updates := make(chan watchView)
	watcher.publish = func(view watchView) {
		select {
		case updates <- view:
		case <-ctx.Done():
		}
	}
	go watcher.run(ctx, true)
	return watcher.display(ctx, file, keys, resize, updates)
}

func (watcher *watcher) display(ctx context.Context, file *os.File, keys <-chan byte, resize <-chan os.Signal, updates <-chan watchView) error {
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
		lines := renderView(view, width, height, &model)
		if changes := renderChanges(previous, lines, color); changes != "" {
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
		case <-resize:
			var ok bool
			width, height, ok = dimensions(file)
			if !ok {
				return nil
			}
			previous = nil
			clear = "\x1b[H\x1b[2J"
		case key, ok := <-keys:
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
