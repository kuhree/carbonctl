package toolpath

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
	LayerMarker = ";LAYER_CHANGE"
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
	extrudes       bool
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
	seconds           float64
	layers            int
	extrusion         float64
	relativeExtrusion bool
	visit             func(move) bool
	position          sdcp.Position
	feed              float64
	isRelative        bool
}

// Plan reads the G0, G1, G2 and G3 moves of the text, with G90, G91
// and G92. Arcs are read with I and J.
func Plan(text []byte) Toolpath {
	var path Toolpath
	path.layers = scan(text, func(step move) bool {
		path.moves = append(path.moves, step)
		path.seconds = step.start + step.seconds
		return true
	})
	return path
}

func scan(text []byte, visit func(move) bool) int {
	walk := walker{feed: defaultFeed, visit: visit}
	lines := bufio.NewScanner(bytes.NewReader(text))
	lines.Buffer(nil, len(text)+1)
	for lines.Scan() {
		line := lines.Text()
		if strings.HasPrefix(line, LayerMarker) {
			walk.layers++
			continue
		}
		if strings.HasPrefix(line, "EXCLUDE_OBJECT_DEFINE ") {
			continue
		}
		command, _, _ := strings.Cut(line, ";")
		const maximumCommandBytes = 4096
		if len(command) > maximumCommandBytes {
			return 0
		}
		walk.line(strings.Fields(command))
		if walk.visit == nil {
			return 0
		}
	}
	return walk.layers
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
	case "M82":
		walk.relativeExtrusion = false
	case "M83":
		walk.relativeExtrusion = true
	case "G90":
		walk.isRelative = false
	case "G91":
		walk.isRelative = true
	case "G92":
		if e, ok := values['E']; ok {
			walk.extrusion = e
		}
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
		start: walk.seconds, from: walk.position, layer: walk.layers,
		to: target(walk.position, values, walk.isRelative),
	}
	if e, ok := values['E']; ok {
		if walk.relativeExtrusion {
			e += walk.extrusion
		}
		next.extrudes = e > walk.extrusion
		walk.extrusion = e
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
	walk.seconds += next.seconds
	if !walk.visit(next) {
		walk.visit = nil
	}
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
	moment.Position = current.position(part)
	moment.Layer = current.layer
	moment.Progress = math.Floor(100 * moment.ElapsedSeconds / toolpath.seconds)
	if moment.IsDone {
		moment.Layer, moment.Progress = toolpath.layers, 100
	}
	return moment
}

func (current move) position(part float64) sdcp.Position {
	between := func(from, to float64) float64 { return from + (to-from)*part }
	position := sdcp.Position{X: between(current.from.X, current.to.X), Y: between(current.from.Y, current.to.Y), Z: between(current.from.Z, current.to.Z)}
	if current.sweep != 0 {
		angle := current.angle + current.sweep*part
		position.X = current.centreX + current.radius*math.Cos(angle)
		position.Y = current.centreY + current.radius*math.Sin(angle)
	}
	return position
}
