package main

import (
	"fmt"
	"strings"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/store"
)

const (
	// watchStaleAfterSeconds is how old a status may be before the page says
	// the printer has gone quiet. The server refreshes it every few seconds.
	watchStaleAfterSeconds = 15
	watchEventsShown       = 6
	recentJobsMaximum      = 6
	watchWidthDefault      = 80
)

type lineStyle int

const (
	stylePlain lineStyle = iota
	styleBold
	styleDim
	stylePath
)

// watchView is everything the terminal page shows.
type watchView struct {
	preview
	SilentSeconds float64
	Received      time.Time
	// Status is nil until the server has sent one.
	Status  *api.Status
	Records []store.Record
	// Problem is why the server's stream is not open, empty when it is.
	Problem string
	// Location is the time zone the events' hours are written in.
	Location *time.Location
}

type watchLine struct {
	Text  string
	Style lineStyle
}

var phaseTitles = map[printer.Phase]string{
	printer.PhaseUnknown: "Unknown", printer.PhaseIdle: "Idle", printer.PhaseBusy: "Busy",
	printer.PhasePreparing: "Preparing", printer.PhasePrinting: "Printing", printer.PhaseFeeding: "Changing filament",
	printer.PhasePausing: "Pausing", printer.PhasePaused: "Paused", printer.PhaseResuming: "Resuming",
	printer.PhaseStopping: "Stopping", printer.PhaseStopped: "Stopped", printer.PhaseComplete: "Complete",
	printer.PhaseFailed: "Failed",
}

func phaseTitle(phase printer.Phase) string {
	if title, known := phaseTitles[phase]; known {
		return title
	}
	return string(phase)
}

func formatDuration(seconds int) string {
	seconds = max(seconds, 0)
	minutes := seconds / 60
	switch {
	case seconds < 60:
		return fmt.Sprintf("%d s", seconds)
	case minutes < 60:
		return fmt.Sprintf("%d min", minutes)
	default:
		return fmt.Sprintf("%d h %02d min", minutes/60, minutes%60)
	}
}

func connectionText(view watchView) string {
	switch {
	case view.Problem != "":
		return "carbonctl is not answering"
	case view.Status == nil:
		return "waiting for the printer"
	case !view.Status.IsConnected:
		return "printer not connected"
	case view.Status.AgeSeconds+view.SilentSeconds > watchStaleAfterSeconds:
		return "no word for " + formatDuration(int(view.Status.AgeSeconds+view.SilentSeconds))
	default:
		return "live"
	}
}

func jobUnderway(status api.Status) bool {
	return status.Job != nil && status.Job.Active()
}

func progressBar(percent float64, width int) string {
	percent = min(max(percent, 0), 100)
	filled := int(percent * float64(width) / 100)
	return strings.Repeat("━", filled) + strings.Repeat("┄", width-filled)
}

func temperatureText(name string, temperature api.Temperature) string {
	if temperature.Target > 0 {
		return fmt.Sprintf("%s %.0f/%.0f°C", name, temperature.Current, temperature.Target)
	}
	return fmt.Sprintf("%s %.0f°C", name, temperature.Current)
}

func describeEvent(event printer.Event) string {
	jobName := "a job"
	if event.Job != nil && event.Job.Filename != "" {
		jobName = event.Job.Filename
	}
	switch event.Kind {
	case printer.EventConnected:
		return "Connected to the printer"
	case printer.EventDisconnected:
		return "Disconnected from the printer"
	case printer.EventPhaseChanged:
		if event.From == "" {
			return phaseTitle(event.To)
		}
		return phaseTitle(event.To) + ", after " + strings.ToLower(phaseTitle(event.From))
	case printer.EventUnexpectedTransition:
		return "Unexpected change from " + strings.ToLower(phaseTitle(event.From)) + " to " + strings.ToLower(phaseTitle(event.To))
	case printer.EventJobStarted:
		return "Started " + jobName
	case printer.EventJobEnded:
		if event.Job == nil {
			return "Job ended"
		}
		return jobName + " ended: " + string(event.Job.Outcome)
	default:
		return string(event.Kind)
	}
}

const (
	watchHeightDefault = 24
	maximumColumns     = 240
	maximumRows        = 100
	minimumDrawingRows = 3
	compactColumns     = 55
	rowsPerEvent       = 3
)

func fit(text string, width int) string {
	runes := []rune(text)
	if len(runes) <= width {
		return text
	}
	if width <= 0 {
		return ""
	}
	return string(runes[:width-1]) + "…"
}

// Only printable single-column characters from the wire enter the terminal.
func safeText(text string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return '?'
		}
		return r
	}, text)
}
func pair(left, right string, width int) string {
	gap := width - len([]rune(right)) - len([]rune(left))
	if gap < 1 {
		return fit(left+"  "+right, width)
	}
	return left + strings.Repeat(" ", gap) + right
}
func summary(view watchView, width int) []watchLine {
	status := view.Status
	if view.Problem != "" {
		return []watchLine{{"Server offline · retrying", styleBold}, {safeText(view.Problem), styleDim}}
	}
	if status == nil {
		return []watchLine{{"Connecting to carbonctl…", styleBold}}
	}
	title := safeText(phaseTitle(status.Phase))
	if status.ErrorNumber != 0 {
		title += fmt.Sprintf(" · error %d", status.ErrorNumber)
	}
	connection := connectionText(view)
	if !status.IsConnected {
		connection = "Printer offline"
	}
	if connection != "live" {
		return []watchLine{{pair(connection, "last: "+title, width), styleBold}}
	}
	t := status.Temperatures
	readings := temperatureText("Nozzle", t.Nozzle) + "  " + temperatureText("Bed", t.Bed) + "  " + temperatureText("Chamber", t.Chamber)
	lines := []watchLine{{pair(title, "live", width), styleBold}}
	for _, note := range []string{status.RestartReason, status.HomeNote, status.StopNote, status.HeldNote} {
		if note != "" {
			lines = append(lines, watchLine{safeText(note), styleBold})
		}
	}
	if status.StartingFilename != "" {
		lines = append(lines, watchLine{"Starting · " + safeText(status.StartingFilename), styleBold})
	}
	if status.StartingFilename == "" && status.Phase.Underway() && !jobUnderway(*status) {
		lines = append(lines, watchLine{"Waiting for the printer to name the job", styleDim})
	}
	if jobUnderway(*status) {
		job := status.Job
		lines[0].Text = pair(title, fmt.Sprintf("%.0f%% · layer %d/%d", job.Progress, job.CurrentLayer, job.TotalLayers), width)
		lines = append(lines, watchLine{progressBar(job.Progress, width), stylePath})
		times := formatDuration(status.ElapsedSeconds) + " elapsed"
		if status.RemainingSeconds > 0 {
			times = pair("Est. "+formatDuration(status.RemainingSeconds)+" left", times, width)
		}
		lines = append(lines, watchLine{times, stylePlain})
		if view.Offset > 0 {
			lines = append(lines, watchLine{title + ": " + safeText(job.Filename), styleBold})
		}
	}
	if width < compactColumns {
		readings = strings.NewReplacer("Nozzle", "N", "Bed", "B", "Chamber", "C").Replace(readings)
	}
	return append(lines, watchLine{readings, stylePlain})
}

func events(view watchView, maximum, width int) []watchLine {
	location := view.Location
	if location == nil {
		location = time.UTC
	}
	stamp := "Jan 02 15:04"
	if width < compactColumns {
		stamp = "15:04"
	}
	var lines []watchLine
	for i := len(view.Records) - 1; i >= 0 && len(lines) < maximum; i-- {
		event := view.Records[i].Event
		if event.Kind != printer.EventLayerChanged {
			lines = append(lines, watchLine{event.At.In(location).Format(stamp) + "  " + safeText(describeEvent(event)), styleDim})
		}
	}
	return lines
}

func previewLines(view watchView, width, height int) []watchLine {
	job := view.job()
	if !job.Exists() {
		return nil
	}
	name := safeText(job.Filename)
	if !job.Active() {
		name = safeText(string(job.Outcome)) + " · " + name
		location := view.Location
		if location == nil {
			location = time.UTC
		}
		date := job.StartedAt.In(location).Format("Jan 02 15:04")
		if width >= compactColumns {
			name = pair(fit(name, width-len(date)-2), date, width)
		} else {
			name = job.StartedAt.In(location).Format("Jan 02 ") + name
		}
	}
	lines := []watchLine{{name, styleBold}}
	total := len(view.Layers.Paths)
	if total == 0 {
		lines = append(lines, watchLine{view.Message, styleDim})
		if view.page == jobsPage && !job.Active() && len(view.Jobs) > 1 {
			lines = append(lines, watchLine{"Recent jobs · k/j to inspect", styleBold})
			for offset := 0; offset < min(len(view.Jobs), recentJobsMaximum); offset++ {
				other := view.Jobs[len(view.Jobs)-1-offset]
				if offset != view.Offset {
					lines = append(lines, watchLine{safeText(string(other.Outcome)) + " · " + safeText(other.Filename), stylePlain})
				}
			}
		}
		return lines
	}
	layer := view.layer()
	label := "Plan"
	var head *api.Position
	if view.Layer == 0 && (view.page == fileLayer || !job.Active()) {
		label = "Longest extrusion path"
		if width < compactColumns {
			label = "Longest path"
		}
	} else if view.Layer != 0 || view.Offset > 0 {
		label = "Inspect"
	} else if job.Active() && job.CurrentLayer == layer && view.Status != nil && view.Status.Job != nil && view.Status.Job.TaskID == job.TaskID && connectionText(view) == "live" {
		head = &view.Status.Position
	}
	size := fmt.Sprintf("%.1f × %.1f mm", view.Layers.High.X-view.Layers.Low.X, view.Layers.High.Y-view.Layers.Low.Y)
	var drawing []watchLine
	if rows := height - len(lines) - 1; rows >= minimumDrawingRows {
		drawing = drawLayer(view.Layers, layer, width, rows, head)
	}
	if head != nil {
		label += nozzleLabel(drawing)
	}
	caption := fmt.Sprintf("%s · layer %d/%d", label, layer, total)
	if width >= compactColumns {
		caption = pair(caption, size, width)
	}
	lines = append(lines, watchLine{caption, stylePlain})
	lines = append(lines, drawing...)
	return lines
}

func nozzleLabel(drawing []watchLine) string {
	if len(drawing) == 0 {
		return ""
	}
	for _, line := range drawing {
		if strings.ContainsRune(line.Text, '◆') {
			return " · ◆ nozzle"
		}
	}
	return " · nozzle out of view"
}

func watchLines(view watchView, width, height int) []watchLine {
	return renderView(view, width, height, &modelCache{})
}
func renderView(view watchView, width, height int, cache *modelCache) []watchLine {
	switch view.page {
	case filterPage:
		return pageLines(view.directory(width, height), "Esc clear & exit   Backspace erase   ↑/↓ move   Enter open 3D", width, height)
	case filesPage:
		return pageLines(view.directory(width, height), "/ filter   ↑/↓ move   Enter open 3D   Backspace back   f follow   q quit", width, height)
	case fileModel, jobModel:
		job := view.job()
		live := view.page == jobModel && job.Active()
		lines := []watchLine{}
		if live {
			lines = summary(view, width)
		}
		title := "3D · " + safeText(job.Filename)
		if view.page == jobModel && !live {
			title += " · " + safeText(string(job.Outcome))
		}
		lines = append(lines, watchLine{title, styleBold})
		p := view.Layers
		if len(p.Paths) == 0 {
			lines = append(lines, watchLine{view.Message, styleDim})
		} else {
			size := fmt.Sprintf("%.1f × %.1f × %.1f mm · %d layers", p.High.X-p.Low.X, p.High.Y-p.Low.Y, p.HeightMillimetres, len(p.Paths))
			finished := len(p.Paths)
			var head *api.Position
			if view.page == jobModel && job.Outcome != printer.OutcomeComplete {
				finished = min(finished, max(0, job.CurrentLayer-1))
				caption := fmt.Sprintf("%d layers done · dotted plan", finished)
				if finished == 1 {
					caption = "1 layer done · dotted plan"
				}
				if live && connectionText(view) == "live" && view.Status.Job != nil && view.Status.Job.TaskID == job.TaskID && job.CurrentLayer > 0 {
					head = &view.Status.Position
				}
				lines = append(lines, watchLine{caption, stylePlain})
			} else {
				lines = append(lines, watchLine{size, stylePlain}, watchLine{view.estimate, stylePlain})
			}
			if rows := height - len(lines) - 1; rows >= minimumDrawingRows {
				cache.update(p, view.rotation, width*dotsAcross, rows*dotsDown, finished)
				drawing := cache.lines(head)
				if head != nil {
					lines[len(lines)-1].Text += nozzleLabel(drawing)
				}
				lines = append(lines, drawing...)
			}
		}
		return pageLines(lines, "←/→ turn   ↑/↓ tilt   m layers   Backspace back   f follow   q quit", width, height)
	case fileLayer:
		return pageLines(previewLines(view, width, height-1), "h/l layer   m 3D   Backspace files   f follow   q quit", width, height)
	}
	lines := summary(view, width)
	recent := events(view, watchEventsShown, width)
	if height >= watchHeightDefault {
		lines = append(lines, watchLine{})
	}
	space := height - len(lines) - 1
	if view.job().Exists() {
		reserved := min(len(recent), max(0, (space-watchHeightDefault/2)/rowsPerEvent))
		lines = append(lines, previewLines(view, width, space-reserved-2)...)
	}
	if len(lines) < height-1 {
		lines = append(lines, watchLine{})
		lines = append(lines, recent...)
	}
	help := "b files   m 3D   h/l layer   k/j older/newer   f follow   q quit"
	if width < compactColumns {
		help = "q quit  b files  m 3D  h/l layer  k/j job  f follow"
	}
	return pageLines(lines, help, width, height)
}
func pageLines(lines []watchLine, help string, width, height int) []watchLine {
	lines = lines[:min(len(lines), height)]
	if height > 1 {
		for len(lines) < height {
			lines = append(lines, watchLine{})
		}
		lines[height-1] = watchLine{help, styleBold}
	}
	for i := range lines {
		lines[i].Text = fit(lines[i].Text, width)
	}
	return lines
}

const (
	escapeReset       = "\x1b[0m"
	escapeEnterScreen = "\x1b[?1049h\x1b[?25l"
	escapeLeaveScreen = "\x1b[0m\x1b[?25h\x1b[?1049l"
)

func renderChanges(previous, current []watchLine, color bool) string {
	var screen strings.Builder
	for i, line := range current {
		if i < len(previous) && previous[i] == line {
			continue
		}
		fmt.Fprintf(&screen, "\x1b[%d;1H", i+1)
		switch line.Style {
		case styleBold:
			screen.WriteString("\x1b[1m")
		case styleDim:
			screen.WriteString("\x1b[2m")
		case stylePath:
			if color {
				screen.WriteString("\x1b[36m")
			}
		}
		text := line.Text
		if line.Style == stylePath {
			text = strings.ReplaceAll(text, "·", "\x1b[2m·\x1b[22m")
			text = strings.ReplaceAll(text, "◆", "\x1b[7m◆\x1b[27m")
		}
		screen.WriteString(text + escapeReset + "\x1b[K")
	}
	return screen.String()
}

// plainLine is the view as one line, for an output that is not a terminal.
// It leaves out what changes every second, so a new line is a change worth
// reading.
func plainLine(view watchView) string {
	switch {
	case view.Problem != "":
		return "carbonctl is not answering: " + view.Problem
	case view.Status == nil:
		return "waiting for the printer"
	}
	status := *view.Status
	line := string(status.Phase)
	if !status.IsConnected {
		line = "printer not connected, last seen " + line
	}
	if status.StartingFilename != "" {
		return line + ": starting " + safeText(status.StartingFilename)
	}
	if status.Phase.Underway() && !jobUnderway(status) {
		return line
	}
	if job := status.Job; job != nil && job.Outcome != printer.OutcomeNone {
		line += ": " + job.Filename + ", " + string(job.Outcome)
	} else if status.Job != nil {
		line += fmt.Sprintf(": %s, layer %d of %d, %.0f%%", status.Job.Filename, status.Job.CurrentLayer, status.Job.TotalLayers, status.Job.Progress)
	}
	return line
}
