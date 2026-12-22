package toolpath

import "math"

const (
	maximumCoordinateMillimetres = 10000
	maximumSegmentsPerLayer      = 100000
	maximumLayers                = 20000
	maximumSegments              = 2000000
	maximumArcPieces             = 128
	arcToleranceMillimetres      = 0.04
)

type Point struct{ X, Y float64 }
type Segment struct{ From, To Point }
type Layers struct {
	Paths             [][]Segment
	Elevations        []float64
	Low, High         Point
	Overview          int
	HeightMillimetres float64
}

// Slice keeps only extrusion after the first layer marker, not startup or travel.
func Slice(text []byte) Layers {
	var layers Layers
	count := 0
	total := scan(text, func(step move) bool {
		if step.layer == 0 || !step.extrudes {
			return true
		}
		if step.layer > maximumLayers {
			return false
		}
		for len(layers.Paths) < step.layer {
			layers.Paths = append(layers.Paths, nil)
			layers.Elevations = append(layers.Elevations, 0)
		}
		if !isHeight(step.to.Z) {
			return false
		}
		layers.Elevations[step.layer-1] = step.to.Z
		pieces := 1
		if step.sweep != 0 {
			// Limit chord error, not length: nearly straight arcs can span the bed.
			angle := 2 * math.Acos(max(0, 1-arcToleranceMillimetres/step.radius))
			pieces = max(1, int(min(maximumArcPieces, math.Ceil(math.Abs(step.sweep)/angle))))
		}
		layers.HeightMillimetres = max(layers.HeightMillimetres, step.to.Z)
		from := Point{step.from.X, step.from.Y}
		for piece := 1; piece <= pieces; piece++ {
			position := step.position(float64(piece) / float64(pieces))
			to := Point{position.X, position.Y}
			if count == 0 {
				layers.Low, layers.High = from, from
			}
			for _, p := range []Point{from, to} {
				if math.IsNaN(p.X+p.Y) || math.Abs(p.X) > maximumCoordinateMillimetres || math.Abs(p.Y) > maximumCoordinateMillimetres {
					return false
				}
				layers.Low = Point{min(layers.Low.X, p.X), min(layers.Low.Y, p.Y)}
				layers.High = Point{max(layers.High.X, p.X), max(layers.High.Y, p.Y)}
			}
			layers.Paths[step.layer-1] = append(layers.Paths[step.layer-1], Segment{from, to})
			count++
			if count > maximumSegments || len(layers.Paths[step.layer-1]) > maximumSegmentsPerLayer {
				return false
			}
			from = to
		}
		return true
	})
	if total == 0 || total > maximumLayers || count == 0 {
		return Layers{}
	}
	for len(layers.Paths) < total {
		layers.Elevations = append(layers.Elevations, 0)
		layers.Paths = append(layers.Paths, nil)
	}
	longest := 0.0
	for index, path := range layers.Paths {
		length := 0.0
		for _, segment := range path {
			length += math.Hypot(segment.From.X-segment.To.X, segment.From.Y-segment.To.Y)
		}
		if length > longest {
			longest, layers.Overview = length, index+1
		}
	}
	return layers
}
