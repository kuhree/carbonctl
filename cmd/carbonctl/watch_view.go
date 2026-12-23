package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/store"
	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
)

const (
	// watchStaleAfterSeconds is how old a status may be before the page says
	// the printer has gone quiet. The server refreshes it every few seconds.
	watchStaleAfterSeconds = 15
	watchWidthDefault      = 80
	wideColumns            = 110
	heatingMarginCelsius   = 2
)

type lineStyle int

const (
	stylePlain lineStyle = iota
	styleBold
	styleDim
	stylePath
	styleGood
	styleActive
	styleWarn
	styleError
	styleRule
	styleFooter
)

// watchView is everything the terminal page shows.
type watchView struct {
	preview
	SilentSeconds float64
	Received      time.Time
	// Status is nil until the server has sent one.
	Status  *api.Status
	Records []store.Record
	// LastSequence is where the stream resumes.
	LastSequence int64
	// Cell is a character cell's pixels when the terminal shows pictures, and
	// zero when it is drawn on in braille.
	Cell cellSize
	// Problem is why the server's stream is not open, empty when it is.
	Problem string
	// Location is the time zone the events' hours are written in.
	Location *time.Location
}

type watchLine struct {
	Text       string
	Style      lineStyle
	SplitAt    int
	RightStyle lineStyle
	// Picture is set on the first of the blank rows a picture covers.
	Picture pictureArea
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

func phaseStyle(phase printer.Phase) lineStyle {
	switch phase {
	case printer.PhasePrinting, printer.PhasePreparing, printer.PhaseBusy, printer.PhaseFeeding, printer.PhaseResuming:
		return styleActive
	case printer.PhaseComplete:
		return styleGood
	case printer.PhasePaused, printer.PhasePausing, printer.PhaseStopping:
		return styleWarn
	case printer.PhaseFailed:
		return styleError
	default:
		return styleBold
	}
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
	return strings.Repeat("━", filled) + strings.Repeat("┄", max(0, width-filled))
}

func temperatureText(name string, temperature api.Temperature) string {
	if temperature.Target > 0 {
		arrow := ""
		if temperature.Current < temperature.Target-heatingMarginCelsius {
			arrow = "↑"
		}
		return fmt.Sprintf("%s %.0f/%.0f°C%s", name, temperature.Current, temperature.Target, arrow)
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
	// Guards against a nonsense window size, far above a real screen.
	maximumColumns = 2000
	maximumRows    = 1000
	// Below these the page is only the status and what is left of the print.
	usableColumns = 32
	usableRows    = 8
	// The list beside the part, in the wide layout.
	sideColumnsMinimum = 40
	sideColumnsMaximum = 72
	listingRowsMinimum = 6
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

func rule(width int) string {
	return strings.Repeat("─", max(0, width))
}

// Only printable single-column characters from the wire enter the terminal.
func safeText(text string) string {
	return strings.Map(func(r rune) rune {
		if r >= ' ' && r <= '~' {
			return r
		}
		switch r {
		case '°', '·', '×', '—', '–', '…':
			return r
		default:
			return '?'
		}
	}, text)
}

func capitalizeFirst(text string) string {
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

func pair(left, right string, width int) string {
	gap := width - len([]rune(right)) - len([]rune(left))
	if gap < 1 {
		return fit(left+"  "+right, width)
	}
	return left + strings.Repeat(" ", gap) + right
}

func isFinishingHome(status *api.Status) bool {
	return status != nil && strings.HasPrefix(status.HomeNote, "Finishing")
}

func statusNotes(status *api.Status) []watchLine {
	var notes []watchLine
	if status.RestartReason != "" {
		notes = append(notes, watchLine{Text: "! " + capitalizeFirst(safeText(status.RestartReason)), Style: styleError})
	}
	if status.PreparationStalled {
		notes = append(notes, watchLine{Text: "! Preparation stalled; the printer may need a restart", Style: styleError})
	}
	if status.HomeNote != "" {
		notes = append(notes, watchLine{Text: "! " + safeText(status.HomeNote), Style: styleWarn})
		if isFinishingHome(status) {
			notes = append(notes, watchLine{Text: "  carbonctl stop cancels the waiting start", Style: styleDim})
		}
	}
	if status.StopNote != "" {
		notes = append(notes, watchLine{Text: "! " + safeText(status.StopNote), Style: styleWarn})
	}
	if status.HeldNote != "" {
		notes = append(notes, watchLine{Text: "! " + safeText(status.HeldNote), Style: styleWarn})
	}
	return notes
}

// wrap breaks a warning between words, so a narrow window keeps all of it.
func wrap(line watchLine, width int) []watchLine {
	words := strings.Fields(line.Text)
	if len([]rune(line.Text)) <= width || len(words) == 0 {
		return []watchLine{line}
	}
	var lines []watchLine
	text := words[0]
	for _, word := range words[1:] {
		if len([]rune(text))+1+len([]rune(word)) <= width {
			text += " " + word
			continue
		}
		lines = append(lines, watchLine{Text: text, Style: line.Style})
		text = "  " + word
	}
	return append(lines, watchLine{Text: text, Style: line.Style})
}

func headerIncludesFilename(view watchView, width int) bool {
	if view.Status == nil || connectionText(view) != "live" || !jobUnderway(*view.Status) {
		return false
	}
	job := view.Status.Job
	name := safeText(job.Filename)
	if name == "" {
		return false
	}
	title := safeText(phaseTitle(view.Status.Phase))
	if view.Status.ErrorNumber != 0 {
		title += fmt.Sprintf(" · error %d", view.Status.ErrorNumber)
	}
	right := fmt.Sprintf("%.0f%% · layer %d/%d", job.Progress, job.CurrentLayer, job.TotalLayers)
	return len([]rune("● "+title))+len([]rune(right))+len([]rune(name))+6 <= width
}

func telemetryLine(status *api.Status, width int, live bool) watchLine {
	t := status.Temperatures
	readings := temperatureText("Nozzle", t.Nozzle) + "   " + temperatureText("Bed", t.Bed) + "   " + temperatureText("Chamber", t.Chamber)
	if width < compactColumns {
		readings = strings.NewReplacer("Nozzle", "N", "Bed", "B", "Chamber", "C", "   ", "  ").Replace(readings)
	} else if width >= 96 && status.SpeedPercent > 0 {
		f := status.FansPercent
		extra := fmt.Sprintf("Speed %d%%   Fans %d/%d/%d%%", status.SpeedPercent, f.Model, f.Auxiliary, f.Chamber)
		readings = pair(readings, extra, width)
	}
	style := stylePlain
	if !live {
		style = styleDim
	}
	return watchLine{Text: readings, Style: style}
}

func summary(view watchView, width int) []watchLine {
	status := view.Status
	if view.Problem != "" {
		return []watchLine{{Text: "● Server offline · retrying", Style: styleError}, {Text: safeText(view.Problem), Style: styleDim}}
	}
	if status == nil {
		return []watchLine{{Text: "● Connecting to carbonctl…", Style: styleDim}}
	}
	title := safeText(phaseTitle(status.Phase))
	if status.ErrorNumber != 0 {
		title += fmt.Sprintf(" · error %d", status.ErrorNumber)
	}
	connection := connectionText(view)
	isLive := connection == "live"
	var lines []watchLine
	if !isLive {
		connLabel := connection
		style := styleWarn
		if !status.IsConnected {
			connLabel = "Printer offline"
			style = styleError
		}
		lines = append(lines, watchLine{Text: pair("● "+connLabel, "last: "+title, width), Style: style})
	} else {
		headerStyle := phaseStyle(status.Phase)
		right := "● live"
		left := "● " + title
		if isFinishingHome(status) && !status.Phase.Underway() {
			headerStyle = styleWarn
			left = "● Finishing home"
		}
		if jobUnderway(*status) {
			job := status.Job
			right = fmt.Sprintf("%.0f%% · layer %d/%d", job.Progress, job.CurrentLayer, job.TotalLayers)
			name := safeText(job.Filename)
			if name != "" && len([]rune(left))+len([]rune(right))+len([]rune(name))+6 <= width {
				left += " · " + name
			}
		}
		lines = append(lines, watchLine{Text: pair(left, right, width), Style: headerStyle})
	}
	for _, note := range statusNotes(status) {
		lines = append(lines, wrap(note, width)...)
	}
	if status.StartingFilename != "" {
		lines = append(lines, watchLine{Text: "Starting · " + safeText(status.StartingFilename), Style: styleActive})
	}
	if status.StartingFilename == "" && status.Phase.Underway() && !jobUnderway(*status) {
		lines = append(lines, watchLine{Text: "Waiting for the printer to name the job", Style: styleDim})
	}
	if jobUnderway(*status) {
		job := status.Job
		barStyle := stylePath
		if !isLive {
			barStyle = styleDim
		} else if status.Phase == printer.PhasePaused || status.Phase == printer.PhasePausing || status.Phase == printer.PhaseStopping {
			barStyle = styleWarn
		}
		lines = append(lines, watchLine{Text: progressBar(job.Progress, width), Style: barStyle})
		times := formatDuration(status.ElapsedSeconds) + " elapsed"
		if status.RemainingSeconds > 0 {
			left := "Est. " + formatDuration(status.RemainingSeconds) + " left"
			if isLive && width >= compactColumns {
				base := view.Received
				if base.IsZero() {
					base = status.ObservedAt
				}
				if !base.IsZero() {
					loc := view.Location
					if loc == nil {
						loc = time.UTC
					}
					left += " · done " + base.Add(time.Duration(status.RemainingSeconds)*time.Second).In(loc).Format("15:04")
				}
			}
			times = pair(left, times, width)
		}
		timeStyle := stylePlain
		if !isLive {
			timeStyle = styleDim
		}
		lines = append(lines, watchLine{Text: times, Style: timeStyle})
		if view.Offset > 0 {
			lines = append(lines, watchLine{Text: "Active: " + safeText(job.Filename), Style: styleActive})
		}
	}
	return append(lines, telemetryLine(status, width, isLive))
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
		if event.Kind == printer.EventLayerChanged {
			continue
		}
		style := styleDim
		switch {
		case event.Kind == printer.EventDisconnected || event.Kind == printer.EventUnexpectedTransition:
			style = styleWarn
		case event.Kind == printer.EventJobEnded && event.Job != nil && event.Job.Outcome == printer.OutcomeFailed:
			style = styleError
		}
		lines = append(lines, watchLine{Text: event.At.In(location).Format(stamp) + "  " + safeText(describeEvent(event)), Style: style})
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
	var lines []watchLine
	omitHeading := view.page == jobsPage && job.Active() && view.Offset == 0 && headerIncludesFilename(view, width)
	if !omitHeading {
		lines = append(lines, watchLine{Text: name, Style: styleBold})
	}
	total := len(view.Layers.Paths)
	if total == 0 {
		return append(lines, watchLine{Text: view.Message, Style: styleDim})
	}
	// A heading and a caption with no drawing under them say nothing.
	if height-len(lines)-1 < minimumDrawingRows {
		return nil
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
	rows := height - len(lines) - 1
	if view.Cell.width > 0 {
		drawing = pictureRows(layerArea(view.Layers, layer, view.Cell, width, rows, head))
	} else {
		drawing = drawLayer(view.Layers, layer, width, rows, head)
	}
	if head != nil {
		label += nozzleLabel(drawing)
	}
	caption := fmt.Sprintf("%s · layer %d/%d", label, layer, total)
	if width >= compactColumns {
		caption = pair(caption, size, width)
	}
	lines = append(lines, watchLine{Text: caption, Style: styleDim})
	lines = append(lines, drawing...)
	return lines
}

// pictureRows are the blank rows a picture covers.
func pictureRows(area pictureArea) []watchLine {
	rows := make([]watchLine, area.spec.rows)
	rows[0].Picture = area
	return rows
}

func nozzleLabel(drawing []watchLine) string {
	if len(drawing) == 0 {
		return ""
	}
	for _, line := range drawing {
		if strings.ContainsRune(line.Text, '◆') || line.Picture.nozzle.on {
			return " · ◆ nozzle"
		}
	}
	return " · nozzle out of view"
}

// sidePane lists the events and the jobs, as many of each as the height holds.
// When both are long they share it, and the job list follows the selected one.
func sidePane(view watchView, width, height int) []watchLine {
	recent := events(view, height, width)
	if len(recent) == 0 {
		recent = []watchLine{{Text: "Nothing yet", Style: styleDim}}
	}
	const jobHeadingRows = 2
	rows, jobRows := height-1, 0
	if len(view.Jobs) > 0 && height >= listingRowsMinimum {
		rows -= jobHeadingRows
		jobRows = min(len(view.Jobs), max(rows/2, rows-len(recent)))
		rows -= jobRows
	}
	lines := append([]watchLine{{Text: "Recent events", Style: styleBold}}, recent[:max(0, min(rows, len(recent)))]...)
	if jobRows == 0 {
		return lines
	}
	lines = append(lines, watchLine{}, watchLine{Text: "Jobs · k/j to inspect", Style: styleBold})
	first := max(0, min(view.Offset-jobRows/2, len(view.Jobs)-jobRows))
	for offset := first; offset < first+jobRows; offset++ {
		job := view.Jobs[len(view.Jobs)-1-offset]
		marker, style := "  ", stylePlain
		if offset == view.Offset {
			marker, style = "> ", styleActive
		}
		outcome := string(job.Outcome)
		if outcome == "" {
			outcome = "active"
		}
		lines = append(lines, watchLine{Text: pair(marker+fit(safeText(job.Filename), max(6, width-len(outcome)-4)), outcome, width), Style: style})
	}
	return lines
}

func mergeColumns(left, right []watchLine, leftWidth, rightWidth, rows int) []watchLine {
	out := make([]watchLine, 0, rows)
	for i := range rows {
		var l, r watchLine
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		lText := fit(l.Text, leftWidth)
		pad := strings.Repeat(" ", max(0, leftWidth-len([]rune(lText))))
		rText := fit(r.Text, rightWidth)
		combined := lText + pad + " │ " + rText
		out = append(out, watchLine{Text: combined, Style: l.Style, SplitAt: leftWidth, RightStyle: r.Style, Picture: l.Picture})
	}
	return out
}

func watchLines(view watchView, width, height int) []watchLine {
	return renderView(view, width, height, &modelCache{})
}

func renderModelPage(view watchView, width, height int, cache *modelCache) []watchLine {
	job := view.job()
	live := view.page == jobModel && job.Active()
	var lines []watchLine
	if live {
		lines = append(summary(view, width), watchLine{Text: rule(width), Style: styleRule})
	}
	title := "3D · " + safeText(job.Filename)
	if view.page == jobModel && !live {
		title += " · " + safeText(string(job.Outcome))
	}
	lines = append(lines, watchLine{Text: title, Style: styleBold})
	p := view.Layers
	if len(p.Paths) == 0 {
		lines = append(lines, watchLine{Text: view.Message, Style: styleDim})
	} else {
		size := fmt.Sprintf("%.1f × %.1f × %.1f mm · %d layers", p.High.X-p.Low.X, p.High.Y-p.Low.Y, p.HeightMillimetres, len(p.Paths))
		finished := len(p.Paths)
		var head *api.Position
		if view.page == jobModel && job.Outcome != printer.OutcomeComplete {
			finished = min(finished, max(0, job.CurrentLayer-1))
			plan := "dotted plan"
			if view.Cell.width > 0 {
				plan = "faint plan"
			}
			caption := fmt.Sprintf("%d layers done · %s", finished, plan)
			if finished == 1 {
				caption = "1 layer done · " + plan
			}
			if live && connectionText(view) == "live" && view.Status.Job != nil && view.Status.Job.TaskID == job.TaskID && job.CurrentLayer > 0 {
				head = &view.Status.Position
			}
			lines = append(lines, watchLine{Text: caption, Style: styleDim})
		} else {
			lines = append(lines, watchLine{Text: size, Style: styleDim}, watchLine{Text: view.estimate, Style: styleDim})
		}
		if rows := height - len(lines) - 1; rows >= minimumDrawingRows {
			var drawing []watchLine
			if view.Cell.width > 0 {
				drawing = pictureRows(modelArea(p, view.rotation, finished, view.Cell, width, rows, head))
			} else {
				cache.update(p, view.rotation, width*dotsAcross, rows*dotsDown, finished)
				drawing = cache.lines(head)
			}
			if head != nil {
				lines[len(lines)-1].Text += nozzleLabel(drawing)
			}
			lines = append(lines, drawing...)
		}
	}
	return pageLines(lines, "←/→ turn   ↑/↓ tilt   0 reset   m layers   Esc back   f follow   q quit", width, height)
}

func renderView(view watchView, width, height int, cache *modelCache) []watchLine {
	listing := view.page == filesPage || view.page == filterPage
	if !listing && (width < usableColumns || height < usableRows) {
		return compactLines(view, width, height)
	}
	switch view.page {
	case filterPage:
		return pageLines(view.directory(width, height), "Esc clear   Backspace erase   ↑/↓ move   Enter open 3D", width, height)
	case filesPage:
		help := "/ filter   ↑/↓ move   Enter open 3D   r refresh   Esc back   f follow   q quit"
		if len(view.allFiles) == 0 {
			help = "r refresh   Esc back   f follow   q quit"
		}
		return pageLines(view.directory(width, height), help, width, height)
	case fileModel, jobModel:
		return renderModelPage(view, width, height, cache)
	case fileLayer:
		return pageLines(previewLines(view, width, height-1), "h/l layer   m 3D   Esc files   f follow   q quit", width, height)
	}
	lines := summary(view, width)
	if height >= watchHeightDefault {
		lines = append(lines, watchLine{Text: rule(width), Style: styleRule})
	}
	space := max(0, height-len(lines)-1)
	if width >= wideColumns && space >= usableRows {
		lines = append(lines, wideBody(view, width, space)...)
	} else {
		lines = append(lines, stackedBody(view, width, space)...)
	}
	help := "b files   m 3D   h/l layer   k/j older/newer   f follow   q quit"
	if width < compactColumns {
		help = "q quit  b files  m 3D  h/l layer  k/j job  f follow"
	}
	return pageLines(lines, help, width, height)
}

// wideBody puts the part beside the lists, and gives it every column the lists
// do not need.
func wideBody(view watchView, width, height int) []watchLine {
	rightWidth := min(sideColumnsMaximum, max(sideColumnsMinimum, width*38/100))
	leftWidth := width - rightWidth - 3
	left := []watchLine{{Text: "No active print", Style: styleDim}}
	if view.job().Exists() {
		left = previewLines(view, leftWidth, height)
	}
	return mergeColumns(left, sidePane(view, rightWidth, height), leftWidth, rightWidth, height)
}

// partRows is how many rows the layer's drawing takes at this width before
// more rows would only add space around it.
func partRows(layers toolpath.Layers, width int) int {
	spanX := max(minimumSpanMillimetres, layers.High.X-layers.Low.X)
	dots := float64(width*dotsAcross-1) * (layers.High.Y - layers.Low.Y) / spanX
	return int(math.Ceil(dots/dotsDown)) + 2
}

// stackedBody puts the part above the lists. The part has what its shape can
// use, and the lists have the rest.
func stackedBody(view watchView, width, height int) []watchLine {
	recent := events(view, height, width)
	reserved := min(len(recent), max(0, (height-watchHeightDefault/2)/rowsPerEvent))
	var lines []watchLine
	if view.job().Exists() {
		space := height - reserved - 2
		if len(view.Layers.Paths) > 0 {
			const headingRows = 2
			space = min(space, headingRows+partRows(view.Layers, width))
		}
		lines = previewLines(view, width, space)
	}
	rest := height - len(lines) - 1
	if rest < 1 || len(recent) == 0 && (len(view.Jobs) == 0 || rest < listingRowsMinimum) {
		return lines
	}
	lines = append(lines, watchLine{Text: rule(width), Style: styleRule})
	if rest < listingRowsMinimum {
		return append(lines, recent[:min(rest, len(recent))]...)
	}
	return append(lines, sidePane(view, width, rest)...)
}

// compactLines is the page of a window too small for the rest: the status, the
// warnings, the time left and the progress, in that order.
func compactLines(view watchView, width, height int) []watchLine {
	status := view.Status
	header := summary(view, width)[0]
	var left string
	underway := status != nil && view.Problem == "" && jobUnderway(*status)
	if status != nil && view.Problem == "" {
		title := phaseTitle(status.Phase)
		switch connection := connectionText(view); {
		case !status.IsConnected:
			title = "Printer offline"
		case connection != "live":
			title = capitalizeFirst(connection)
		}
		header.Text = "● " + safeText(title)
		if underway {
			header.Text += fmt.Sprintf(" %.0f%%", status.Job.Progress)
			left = formatDuration(status.ElapsedSeconds) + " elapsed"
			if status.RemainingSeconds > 0 {
				left = formatDuration(status.RemainingSeconds) + " left"
			}
		}
	}
	if height == 1 && left != "" {
		header.Text += " · " + left
	}
	lines := []watchLine{header}
	if status != nil && view.Problem == "" {
		for _, note := range statusNotes(status) {
			lines = append(lines, wrap(note, width)...)
		}
		if underway {
			lines = append(lines, watchLine{Text: left}, watchLine{Text: progressBar(status.Job.Progress, width), Style: stylePath})
		}
		lines = append(lines, telemetryLine(status, width, connectionText(view) == "live"))
	}
	return pageLines(lines, "", width, height)
}

// fitHelp drops whole keys that do not fit, and keeps the one that quits.
func fitHelp(help string, width int) string {
	if len([]rune(help)) <= width {
		return help
	}
	keys := strings.FieldsFunc(strings.ReplaceAll(help, "   ", "\n"), func(r rune) bool { return r == '\n' })
	if len(keys) == 1 {
		keys = strings.Split(help, "  ")
	}
	if at := slices.Index(keys, "q quit"); at > 0 {
		keys = append([]string{"q quit"}, slices.Delete(keys, at, at+1)...)
	}
	fitted := keys[0]
	for _, key := range keys[1:] {
		if len([]rune(fitted))+2+len([]rune(key)) <= width {
			fitted += "  " + key
		}
	}
	return fitted
}

func pageLines(lines []watchLine, help string, width, height int) []watchLine {
	lines = lines[:min(len(lines), height)]
	for len(lines) < height {
		lines = append(lines, watchLine{})
	}
	if height > 1 && help != "" {
		lines[height-1] = watchLine{Text: fitHelp(help, width), Style: styleFooter}
	}
	for i := range lines {
		lines[i].Text = fit(lines[i].Text, width)
	}
	return lines
}

const (
	escapeReset       = "\x1b[0m"
	escapeEnterScreen = "\x1b[?1049h\x1b[?25l\x1b[?7l"
	escapeLeaveScreen = "\x1b[0m\x1b[?7h\x1b[?25h\x1b[?1049l"
)

func formatFooter(text string, color bool) string {
	parts := strings.Split(text, "  ")
	var out strings.Builder
	for i, part := range parts {
		if i > 0 {
			out.WriteString("  ")
		}
		trimmed := strings.TrimLeft(part, " ")
		lead := part[:len(part)-len(trimmed)]
		out.WriteString(lead)
		key, label, ok := strings.Cut(trimmed, " ")
		if !ok {
			out.WriteString(trimmed)
			continue
		}
		if color {
			out.WriteString("\x1b[1;37m" + key + "\x1b[0;2m " + label + "\x1b[0m")
		} else {
			out.WriteString("\x1b[1m" + key + "\x1b[0;2m " + label + "\x1b[0m")
		}
	}
	return out.String()
}

func stylePrefix(style lineStyle, color bool) string {
	switch style {
	case styleBold:
		return "\x1b[1m"
	case styleDim, styleRule:
		return "\x1b[2m"
	case stylePath:
		if color {
			return "\x1b[36m"
		}
	case styleGood:
		if color {
			return "\x1b[1;32m"
		}
		return "\x1b[1m"
	case styleActive:
		if color {
			return "\x1b[1;36m"
		}
		return "\x1b[1m"
	case styleWarn:
		if color {
			return "\x1b[1;33m"
		}
		return "\x1b[1m"
	case styleError:
		if color {
			return "\x1b[1;31m"
		}
		return "\x1b[1m"
	}
	return ""
}

func formatSegment(text string, style lineStyle, color bool) string {
	if style == stylePath {
		text = strings.ReplaceAll(text, "·", "\x1b[2m·\x1b[22m")
		text = strings.ReplaceAll(text, "┄", "\x1b[2m┄\x1b[22m")
		text = strings.ReplaceAll(text, "◆", "\x1b[7m◆\x1b[27m")
	}
	return stylePrefix(style, color) + text + escapeReset
}

func renderChanges(previous, current []watchLine, color bool) string {
	var screen strings.Builder
	for i, line := range current {
		if i < len(previous) && previous[i] == line {
			continue
		}
		fmt.Fprintf(&screen, "\x1b[%d;1H\x1b[K", i+1)
		if line.Style == styleFooter {
			screen.WriteString(formatFooter(line.Text, color) + escapeReset)
			continue
		}
		if line.SplitAt > 0 {
			runes := []rune(line.Text)
			if line.SplitAt+3 <= len(runes) {
				left := string(runes[:line.SplitAt])
				sep := string(runes[line.SplitAt : line.SplitAt+3])
				right := string(runes[line.SplitAt+3:])
				screen.WriteString(formatSegment(left, line.Style, color))
				screen.WriteString(formatSegment(sep, styleRule, color))
				screen.WriteString(formatSegment(right, line.RightStyle, color))
				continue
			}
		}
		screen.WriteString(formatSegment(line.Text, line.Style, color))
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
