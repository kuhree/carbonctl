package main

import (
	"context"
	"fmt"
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
	keyPollMilliseconds = 500
	refreshAgeInterval  = time.Second
	copyRetryInterval   = 15 * time.Second
	copyAttempts        = 5
)

func dimensions(file *os.File) (int, int, bool) {
	size, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, false
	}
	if size.Col == 0 || size.Row == 0 {
		return watchWidthDefault, watchHeightDefault, true
	}
	// Stay short of the right margin: erase-to-end there erases the last cell.
	return min(maximumColumns, max(1, int(size.Col)-1)), min(maximumRows, int(size.Row)), true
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
		for ctx.Err() == nil {
			n, err := unix.Poll(descriptors, keyPollMilliseconds)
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
			case keys <- key[0]:
			case <-ctx.Done():
				return
			}
		}
	}()
	return func() { unix.IoctlSetTermios(fd, unix.TCSETS, original) }
}

type drawing struct {
	task    string
	layers  toolpath.Layers
	message string
}

func (watcher *watcher) fetch(ctx context.Context, job printer.Job) drawing {
	result := drawing{task: job.TaskID, message: "Could not load saved G-code"}
	operation, err := watcher.operation("get_kept_gcode")
	if err != nil {
		return result
	}
	request, cancel := context.WithTimeout(ctx, watchRequestTimeout)
	defer cancel()
	response, err := watcher.caller.Call(request, operation, map[string]any{"path": job.Filename, "at": job.StartedAt.Format(time.RFC3339Nano)}, nil)
	if err != nil {
		return result
	}
	if response.StatusCode == http.StatusNotFound {
		result.message = "No saved G-code"
		return result
	}
	if response.IsError() {
		return result
	}
	result.layers = toolpath.Slice(response.Body)
	result.message = "No supported layers in saved G-code"
	if job.TotalLayers > 0 && len(result.layers.Paths) != 0 && job.TotalLayers != len(result.layers.Paths) {
		return drawing{task: job.TaskID, message: "Saved layer count differs from printer"}
	}
	return result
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
	var request copyRequest
	for {
		job := view.job()
		if request.selectJob(job) {
			view.Layers = toolpath.Layers{}
			view.Message = "Loading saved G-code…"
			view.Layer = 0
		}
		if request.ready(job, time.Now(), len(view.Layers.Paths) > 0) {
			request.attempts++
			request.loading = true
			go watcher.loadDrawing(ctx, job, drawings)
		}
		view.SilentSeconds = time.Since(view.Received).Seconds()
		lines := watchLines(view, width, height)
		if changes := renderChanges(previous, lines, color); changes != "" {
			if _, err := fmt.Fprint(file, changes); err != nil {
				return err
			}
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
			fmt.Fprint(file, "\x1b[H\x1b[2J")
		case key, ok := <-keys:
			if !ok || key == 'q' || key == 3 {
				return nil
			}
			view.selection = view.press(key, len(view.Jobs), view.layer(), len(view.Layers.Paths))
		case update := <-updates:
			update.selection, update.Message, update.Layers = view.selection, view.Message, view.Layers
			if view.job().TaskID != update.job().TaskID {
				update.selection = selection{}
			}
			if view.Problem != "" && update.Problem == "" && len(view.Layers.Paths) == 0 {
				request.attempts = 0
				request.retry = time.Time{}
			}
			view = update
		case result := <-drawings:
			request.loading = false
			if result.task == job.TaskID {
				view.Layers, view.Message = result.layers, result.message
				request.retry = time.Now().Add(copyRetryInterval)
			}
		case <-ticker.C:
		}
	}
}

type copyRequest struct {
	job      printer.Job
	attempts int
	loading  bool
	retry    time.Time
}

func (request *copyRequest) selectJob(job printer.Job) bool {
	if request.job.TaskID == job.TaskID && request.job.Filename == job.Filename {
		return false
	}
	*request = copyRequest{job: job, loading: request.loading}
	return true
}

func (request copyRequest) ready(job printer.Job, now time.Time, hasLayers bool) bool {
	if request.loading || job.Filename == "" || hasLayers {
		return false
	}
	return request.attempts == 0 || job.Active() && request.attempts < copyAttempts && now.After(request.retry)
}

func (watcher *watcher) loadDrawing(ctx context.Context, job printer.Job, drawings chan<- drawing) {
	result := watcher.fetch(ctx, job)
	select {
	case drawings <- result:
	case <-ctx.Done():
	}
}
