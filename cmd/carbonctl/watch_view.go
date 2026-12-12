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
	watchWidthDefault      = 80
	watchWidthMinimum      = 20
	watchBarWidthMaximum   = 40
)

type lineStyle int

const (
	stylePlain lineStyle = iota
	styleBold
	styleDim
)

// watchView is everything the terminal page shows.
type watchView struct {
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
	case view.Status.AgeSeconds > watchStaleAfterSeconds:
		return "no word for " + formatDuration(int(view.Status.AgeSeconds))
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
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func temperatureText(name string, temperature api.Temperature) string {
	if temperature.Target > 0 {
		return fmt.Sprintf("%s %.0f of %.0f °C", name, temperature.Current, temperature.Target)
	}
	return fmt.Sprintf("%s %.0f °C", name, temperature.Current)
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
		return jobName + " ended: " + string(event.Job.Outcome)
	default:
		return string(event.Kind)
	}
}

func statusLines(status api.Status, width int) []watchLine {
	lines := []watchLine{}
	if status.Phase == printer.PhaseFailed && status.ErrorNumber != 0 {
		lines = append(lines, watchLine{Text: fmt.Sprintf("The printer reports error %d.", status.ErrorNumber)})
	}
	if status.Job != nil {
		name := status.Job.Filename
		if !jobUnderway(status) {
			name = "Last job: " + name
		}
		lines = append(lines, watchLine{Text: name})
	}
	if jobUnderway(status) {
		job := *status.Job
		figures := fmt.Sprintf(" %3.0f%%  layer %d of %d", job.Progress, job.CurrentLayer, job.TotalLayers)
		barWidth := min(max(width-len(figures), 0), watchBarWidthMaximum)
		lines = append(lines, watchLine{Text: progressBar(job.Progress, barWidth) + figures})
		times := "elapsed " + formatDuration(status.ElapsedSeconds)
		if status.RemainingSeconds > 0 {
			times += "   remaining " + formatDuration(status.RemainingSeconds)
		}
		lines = append(lines, watchLine{Text: times})
	}
	temperatures := status.Temperatures
	return append(lines, watchLine{}, watchLine{Text: strings.Join([]string{
		temperatureText("nozzle", temperatures.Nozzle), temperatureText("bed", temperatures.Bed), temperatureText("chamber", temperatures.Chamber),
	}, "   ")})
}

// watchLines lays the view out for a terminal of the given width. No line is
// wider than it.
func watchLines(view watchView, width int) []watchLine {
	width = max(width, watchWidthMinimum)
	title := "Waiting"
	if view.Status != nil {
		title = phaseTitle(view.Status.Phase)
	}
	connection := connectionText(view)
	gap := max(width-len([]rune(title))-len([]rune(connection)), 2)
	lines := []watchLine{{Text: title + strings.Repeat(" ", gap) + connection, Style: styleBold}}
	if view.Problem != "" {
		lines = append(lines, watchLine{Text: view.Problem})
	}
	if view.Status != nil {
		lines = append(lines, statusLines(*view.Status, width)...)
	}
	location := view.Location
	if location == nil {
		location = time.UTC
	}
	shown := []watchLine{}
	for index := len(view.Records) - 1; index >= 0 && len(shown) < watchEventsShown; index-- {
		event := view.Records[index].Event
		if event.Kind == printer.EventLayerChanged {
			continue
		}
		shown = append(shown, watchLine{Text: event.At.In(location).Format("15:04") + "  " + describeEvent(event), Style: styleDim})
	}
	if len(shown) > 0 {
		lines = append(lines, watchLine{})
		lines = append(lines, shown...)
	}
	for index := range lines {
		if text := []rune(lines[index].Text); len(text) > width {
			lines[index].Text = string(text[:width])
		}
	}
	return lines
}

const (
	escapeReset       = "\x1b[0m"
	escapeBold        = "\x1b[1m"
	escapeDim         = "\x1b[2m"
	escapeHome        = "\x1b[H"
	escapeClearLine   = "\x1b[K"
	escapeClearBelow  = "\x1b[J"
	escapeEnterScreen = "\x1b[?1049h\x1b[?25l"
	escapeLeaveScreen = "\x1b[?25h\x1b[?1049l"
)

// renderWatch is the whole screen as one string of text and ANSI escape
// sequences: it redraws from the top left and clears what the last drawing
// left over.
func renderWatch(view watchView, width int) string {
	var screen strings.Builder
	screen.WriteString(escapeHome)
	for _, line := range watchLines(view, width) {
		switch line.Style {
		case styleBold:
			screen.WriteString(escapeBold + line.Text + escapeReset)
		case styleDim:
			screen.WriteString(escapeDim + line.Text + escapeReset)
		default:
			screen.WriteString(line.Text)
		}
		screen.WriteString(escapeClearLine + "\r\n")
	}
	screen.WriteString(escapeClearBelow)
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
	if status.Job != nil {
		line += fmt.Sprintf(": %s, layer %d of %d, %.0f%%", status.Job.Filename, status.Job.CurrentLayer, status.Job.TotalLayers, status.Job.Progress)
	}
	return line
}
