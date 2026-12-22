package gcode

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

const (
	bedMillimetres     = 256
	cutterXMillimetres = 246
	cutterYMillimetres = 20
	maximumLineBytes   = 1 << 20
)

type point struct{ x, y, z float64 }
type toolpath struct {
	point
	relative           bool
	relativeExtrusion  bool
	extruder           float64
	number, unloadLine int
	extruded           bool
	layers             bool
	tools              map[int]bool
	materials          []string
	highestTool        int
}

// Check reads the kept Orca path, not the header's claimed bounding box.
func Check(input io.Reader) ([]string, error) {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(nil, maximumLineBytes)
	var path toolpath
	for number := 1; scanner.Scan(); number++ {
		path.number = number
		if err := path.line(strings.TrimSpace(scanner.Text())); err != nil {
			return nil, fmt.Errorf("line %d: %w", number, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if path.unloadLine != 0 {
		return nil, FinalUnload(path.unloadLine)
	}
	if !path.layers || !path.extruded {
		return nil, errors.New("no extrusion in Orca layers; re-slice with the Centauri Carbon profile")
	}
	if len(path.materials) <= path.highestTool {
		return nil, errors.New("missing filament_type for a tool; re-slice")
	}
	// Slicers retain unused filament profiles, even for a single T1 job.
	if len(path.tools) == 1 {
		return []string{path.materials[path.highestTool]}, nil
	}
	return path.materials, nil
}

// FinalUnload is a precaution since 2026-12-14, not a diagnosis. Earlier
// prints with this command finished and were followed by normal starts.
type FinalUnload int

func (line FinalUnload) Error() string { return fmt.Sprintf("line %d: final CANVAS unload M749", line) }

// WithoutUnload preserves every other byte, including CRLF and comments.
func (line FinalUnload) WithoutUnload(content []byte) []byte {
	rest := content
	for i := 1; i < int(line); i++ {
		_, rest, _ = bytes.Cut(rest, []byte{'\n'})
	}
	before := content[:len(content)-len(rest)]
	_, after, _ := bytes.Cut(rest, []byte{'\n'})
	return append(before[:len(before):len(before)], after...)
}

func (p *toolpath) line(line string) error {
	if line == "" {
		return nil
	}
	if line[0] == ';' {
		switch {
		case line == ";LAYER_CHANGE":
			p.layers = true
		case strings.HasPrefix(line, "; filament_type ="):
			if p.materials != nil {
				return errors.New("ambiguous filament list; re-slice")
			}
			p.materials = strings.Split(strings.TrimPrefix(line, "; filament_type ="), ";")
		}
		return nil
	}
	code, _, _ := strings.Cut(line, ";")
	fields := strings.Fields(strings.ToUpper(code))
	if len(fields) == 0 {
		return nil
	}
	command := fields[0]
	if strings.HasPrefix(command, "N") {
		return errors.New("numbered commands not supported; re-slice")
	}
	switch command {
	case "M82":
		p.relativeExtrusion = false
	case "M83":
		p.relativeExtrusion = true
	case "M749":
		p.unloadLine = p.number
	default:
		if strings.HasPrefix(command, "M749") {
			return errors.New("unknown unload command; re-slice")
		}
	}
	if command[0] == 'T' {
		tool, err := strconv.Atoi(command[1:])
		if err != nil || tool < 0 {
			return errors.New("unknown tool; re-slice")
		}
		if p.tools == nil {
			p.tools = map[int]bool{}
		}
		p.tools[tool] = true
		p.highestTool = max(p.highestTool, tool)
	}
	if command[0] != 'G' {
		return nil
	}
	switch command {
	case "G90":
		p.relative = false
	case "G91":
		p.relative = true
	case "G17", "G21":
	case "G28":
		if p.layers {
			return errors.New("homing during print; re-slice")
		}
		p.point = point{}
	case "G92":
		if len(fields) != 2 || fields[1][0] != 'E' {
			return errors.New("cannot verify a shifted origin; re-slice")
		}
		value, err := parameter(fields[1])
		if err != nil {
			return err
		}
		p.extruder = value
	case "G0", "G1", "G2", "G3":
		return p.move(command, fields[1:])
	default:
		return fmt.Errorf("cannot verify %.32s; re-slice", command)
	}
	return nil
}

func parameter(field string) (float64, error) {
	value, err := strconv.ParseFloat(field[1:], 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || strings.ContainsAny(field[1:], "Ee") {
		return 0, fmt.Errorf("invalid move parameter %.32s; re-slice", field)
	}
	return value, nil
}

func (p *toolpath) move(command string, fields []string) error {
	start := p.point
	var i, j float64
	moved, extruding := false, false
	for _, field := range fields {
		value, err := parameter(field)
		if err != nil {
			return err
		}
		var axis *float64
		switch field[0] {
		case 'X':
			axis = &p.x
		case 'Y':
			axis = &p.y
		case 'Z':
			axis = &p.z
		case 'I':
			i = value
			continue
		case 'J':
			j = value
			continue
		case 'P':
			if value != 1 {
				return errors.New("cannot verify multiple turns; re-slice")
			}
			continue
		case 'E':
			if p.relativeExtrusion {
				value += p.extruder
			}
			extruding = extruding || value > p.extruder
			p.extruder = value
			continue
		case 'F':
			continue
		default:
			return fmt.Errorf("cannot verify move parameter %.32s; re-slice", field)
		}
		moved = true
		if p.relative {
			*axis += value
		} else {
			*axis = value
		}
	}
	if !moved && command != "G2" && command != "G3" {
		return nil
	}
	return p.checkMove(start, i, j, command, extruding)
}

type limits struct {
	minimum, maximum point
	name             string
}

// The current Centauri Carbon profile's printable_area, printable_height
// and bed_exclude_area govern deposition. Older slices claimed 257 mm.
var bed = limits{point{}, point{bedMillimetres, bedMillimetres, bedMillimetres}, "bed"}

// /board-resource/printer.cfg, position_min/max in stepper_x/y/z,
// observed 2026-12-22. Travel includes the park behind the plate.
var travel = limits{point{-2.01, -2.51, -5}, point{256.5, 270, 258}, "travel limits"}

func (l limits) contains(a point) bool {
	return a.x >= l.minimum.x && a.y >= l.minimum.y && a.z >= l.minimum.z && a.x <= l.maximum.x && a.y <= l.maximum.y && a.z <= l.maximum.z
}

func (p *toolpath) checkMove(start point, i, j float64, command string, extruding bool) error {
	bounds := travel
	if extruding {
		bounds = bed
		// Elegoo's purge strip runs just below and to the left of the plate.
		if !p.layers && command == "G1" {
			bounds = limits{point{-1.2, -1.2, 0}, point{218, 100, 0.3}, "purge strip"}
		}
		if p.layers {
			p.extruded = true
			p.unloadLine = 0
		}
	}
	for _, at := range []point{start, p.point} {
		if !bounds.contains(at) {
			return bounds.outside("move", at, at)
		}
	}
	if command == "G2" || command == "G3" {
		return bounds.arc(start, p.point, i, j, command == "G2")
	}
	if crossesCutter(start, p.point) {
		return errors.New("move crosses the cutter corner X>246 Y<20. Reposition and re-slice.")
	}
	return nil
}

func (l limits) outside(kind string, low, high point) error {
	for _, axis := range []struct {
		name                string
		low, high, min, max float64
	}{
		{"X", low.x, high.x, l.minimum.x, l.maximum.x}, {"Y", low.y, high.y, l.minimum.y, l.maximum.y}, {"Z", low.z, high.z, l.minimum.z, l.maximum.z},
	} {
		if axis.low < axis.min || axis.high > axis.max {
			v := axis.high
			limit := axis.max
			if axis.low < axis.min {
				v, limit = axis.low, axis.min
			}
			return fmt.Errorf("%s outside %s at %s%.3f mm (limit %g mm). Reposition and re-slice.", kind, l.name, axis.name, v, limit)
		}
	}
	return errors.New("invalid coordinate; re-slice")
}

func crossesCutter(a, b point) bool {
	if a.x > b.x {
		a, b = b, a
	}
	if b.x <= cutterXMillimetres {
		return false
	}
	if b.y < cutterYMillimetres {
		return true
	}
	if a.y >= cutterYMillimetres {
		return false
	}
	if a.x >= cutterXMillimetres {
		return true
	}
	return a.y+(b.y-a.y)*(cutterXMillimetres-a.x)/(b.x-a.x) < cutterYMillimetres
}

// The extrema of a circular arc occur at its ends or a cardinal
// direction. Refuse a bounding box touching the cutter if uncertain.
func (l limits) arc(a, b point, i, j float64, clockwise bool) error {
	x, y := a.x+i, a.y+j
	r := math.Hypot(i, j)
	const toleranceMillimetres = 0.05
	if r == 0 || math.Abs(math.Hypot(b.x-x, b.y-y)-r) > toleranceMillimetres {
		return errors.New("cannot verify arc radius; re-slice")
	}
	first := math.Atan2(-j, -i)
	sweep := func(angle float64) float64 {
		delta := angle - first
		if clockwise {
			delta = -delta
		}
		return math.Mod(delta+2*math.Pi, 2*math.Pi)
	}
	end := sweep(math.Atan2(b.y-y, b.x-x))
	if end == 0 || a.x == b.x && a.y == b.y {
		end = 2 * math.Pi
	}
	left, right, low, high := min(a.x, b.x), max(a.x, b.x), min(a.y, b.y), max(a.y, b.y)
	if sweep(0) <= end {
		right = max(right, x+r)
	}
	if sweep(math.Pi/2) <= end {
		high = max(high, y+r)
	}
	if sweep(math.Pi) <= end {
		left = min(left, x-r)
	}
	if sweep(-math.Pi/2) <= end {
		low = min(low, y-r)
	}
	if left < l.minimum.x || right > l.maximum.x || low < l.minimum.y || high > l.maximum.y {
		return l.outside("arc", point{left, low, a.z}, point{right, high, b.z})
	}
	if right > cutterXMillimetres && low < cutterYMillimetres {
		return errors.New("arc may cross cutter corner. Reposition and re-slice.")
	}
	return nil
}
