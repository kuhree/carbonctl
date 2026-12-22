package simulation

import (
	"bufio"
	"bytes"
	"math"
	"sort"
	"strconv"
	"strings"

	"git.kuhree.com/kuhree.com/carbonctl/sdcp"
)

const (
	layerMarker = ";LAYER_CHANGE"
	// defaultFeed is the speed of a move before the file names one, in
	// millimetres per minute.
	defaultFeed = 1500
)

// Toolpath is the moves of a G-code file laid out in time, by distance and
// feed rate alone: no acceleration.
type Toolpath struct {
	moves   []move
	seconds float64
	layers  int
}

type move struct {
	start, seconds float64
	from, to       sdcp.Position
	layer          int
	// An arc turns by sweep radians from angle about the centre; a straight
	// move has no sweep.
	centreX, centreY, radius, angle, sweep float64
}

// Moment is where a print of the file is after some time.
type Moment struct {
	Position       sdcp.Position
	Layer          int
	ElapsedSeconds float64
	TotalSeconds   float64
	Progress       float64
	IsDone         bool
}

type walker struct {
	toolpath   Toolpath
	position   sdcp.Position
	feed       float64
	isRelative bool
}

// PlanToolpath reads the G0, G1, G2 and G3 moves of the text, with G90, G91
// and G92. Arcs are read with I and J.
func PlanToolpath(text []byte) Toolpath {
	walk := walker{feed: defaultFeed}
	lines := bufio.NewScanner(bytes.NewReader(text))
	lines.Buffer(nil, len(text)+1)
	for lines.Scan() {
		line := lines.Text()
		if strings.HasPrefix(line, layerMarker) {
			walk.toolpath.layers++
			continue
		}
		command, _, _ := strings.Cut(line, ";")
		walk.line(strings.Fields(command))
	}
	return walk.toolpath
}

func (walk *walker) line(words []string) {
	if len(words) == 0 {
		return
	}
	values := map[byte]float64{}
	for _, word := range words[1:] {
		if value, err := strconv.ParseFloat(word[1:], 64); err == nil {
			values[word[0]] = value
		}
	}
	switch words[0] {
	case "G90":
		walk.isRelative = false
	case "G91":
		walk.isRelative = true
	case "G92":
		walk.position = target(walk.position, values, false)
	case "G0", "G1", "G2", "G3":
		if feed, given := values['F']; given && feed > 0 {
			walk.feed = feed
		}
		walk.move(words[0], values)
	}
}

func target(from sdcp.Position, values map[byte]float64, isRelative bool) sdcp.Position {
	axis := func(current float64, name byte) float64 {
		value, given := values[name]
		switch {
		case !given:
			return current
		case isRelative:
			return current + value
		}
		return value
	}
	return sdcp.Position{X: axis(from.X, 'X'), Y: axis(from.Y, 'Y'), Z: axis(from.Z, 'Z')}
}

func (walk *walker) move(command string, values map[byte]float64) {
	next := move{
		start: walk.toolpath.seconds, from: walk.position, layer: walk.toolpath.layers,
		to: target(walk.position, values, walk.isRelative),
	}
	length := math.Hypot(next.to.X-next.from.X, next.to.Y-next.from.Y)
	if command == "G2" || command == "G3" {
		next.centreX, next.centreY = next.from.X+values['I'], next.from.Y+values['J']
		next.radius = math.Hypot(values['I'], values['J'])
		next.angle = math.Atan2(next.from.Y-next.centreY, next.from.X-next.centreX)
		next.sweep = math.Atan2(next.to.Y-next.centreY, next.to.X-next.centreX) - next.angle
		// G2 turns clockwise, G3 the other way; an end at the start is a
		// full turn.
		if command == "G2" && next.sweep >= 0 {
			next.sweep -= 2 * math.Pi
		}
		if command == "G3" && next.sweep <= 0 {
			next.sweep += 2 * math.Pi
		}
		length = math.Abs(next.sweep) * next.radius
	}
	walk.position = next.to
	length = math.Hypot(length, next.to.Z-next.from.Z)
	if length == 0 {
		return
	}
	next.seconds = length / walk.feed * 60
	walk.toolpath.seconds += next.seconds
	walk.toolpath.moves = append(walk.toolpath.moves, next)
}

// At is the print after the given seconds of printing.
func (toolpath Toolpath) At(seconds float64) Moment {
	moment := Moment{ElapsedSeconds: max(0, min(seconds, toolpath.seconds)), TotalSeconds: toolpath.seconds}
	moment.IsDone = seconds >= toolpath.seconds
	if len(toolpath.moves) == 0 {
		moment.Layer, moment.Progress = toolpath.layers, 100
		return moment
	}
	index := sort.Search(len(toolpath.moves), func(index int) bool {
		return toolpath.moves[index].start+toolpath.moves[index].seconds >= moment.ElapsedSeconds
	})
	current := toolpath.moves[min(index, len(toolpath.moves)-1)]
	part := max(0, min(1, (moment.ElapsedSeconds-current.start)/current.seconds))
	between := func(from, to float64) float64 { return from + (to-from)*part }
	moment.Position = sdcp.Position{X: between(current.from.X, current.to.X), Y: between(current.from.Y, current.to.Y), Z: between(current.from.Z, current.to.Z)}
	if current.sweep != 0 {
		angle := current.angle + current.sweep*part
		moment.Position.X = current.centreX + current.radius*math.Cos(angle)
		moment.Position.Y = current.centreY + current.radius*math.Sin(angle)
	}
	moment.Layer = current.layer
	moment.Progress = math.Floor(100 * moment.ElapsedSeconds / toolpath.seconds)
	if moment.IsDone {
		moment.Layer, moment.Progress = toolpath.layers, 100
	}
	return moment
}

// Show puts a printing printer where the moment says, and ends the print when
// the file is done.
func (printer *Printer) Show(moment Moment) {
	if printer.status.Print.Status != sdcp.PrintPrinting {
		return
	}
	print := &printer.status.Print
	printer.status.Position = moment.Position
	print.CurrentLayer = moment.Layer
	print.ElapsedSeconds, print.TotalSeconds = moment.ElapsedSeconds, moment.TotalSeconds
	print.Progress = moment.Progress
	if moment.IsDone {
		printer.end(sdcp.PrintComplete)
	}
}
