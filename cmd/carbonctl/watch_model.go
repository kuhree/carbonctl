package main

import (
	"math"
	"strings"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
)

type angle struct{ yaw, pitch float64 }

const turnRadians = math.Pi / 12

var initialAngle = angle{2 * turnRadians, 2 * turnRadians}

type projection struct {
	width, height int
	depth         []float64
	// radius is the bead's, in pixels; zero draws one dot wide.
	radius  float64
	project func(toolpath.Point, float64) (float64, float64, float64)
}

// Keep only the nearest extrusion at each dot or pixel. Depth is in their units.
func newProjection(part toolpath.Layers, rotation angle, width, height int, bead float64) projection {
	p := fitProjection(part, rotation, width, height)
	p.depth = make([]float64, width*height)
	for i := range p.depth {
		p.depth[i] = math.Inf(-1)
	}
	if bead > 0 {
		// The scale is what a millimetre to the right covers.
		x, _, _ := p.project(part.Low, 0)
		u, _, _ := p.project(toolpath.Point{X: part.Low.X + math.Cos(rotation.yaw), Y: part.Low.Y + math.Sin(rotation.yaw)}, 0)
		p.radius = min(beadPixelsMaximum, max(1, bead*math.Abs(u-x)))
	}
	return p
}

func fitProjection(part toolpath.Layers, rotation angle, width, height int) projection {
	p := projection{width: width, height: height}
	s, c := math.Sincos(rotation.yaw)
	up, front := math.Sincos(rotation.pitch)
	w, d, h := part.High.X-part.Low.X, part.High.Y-part.Low.Y, part.HeightMillimetres
	across := math.Abs(c)*w + math.Abs(s)*d
	down := (math.Abs(s)*w+math.Abs(c)*d)*math.Abs(up) + h*math.Abs(front)
	scale := min(float64(width-3)/max(across, 1), float64(height-3)/max(down, 1))
	p.project = func(point toolpath.Point, z float64) (float64, float64, float64) {
		x, y := point.X-part.Low.X-w/2, point.Y-part.Low.Y-d/2
		towards := s*x - c*y
		return float64(width-1)/2 + scale*(c*x+s*y), float64(height-1)/2 + scale*(up*towards-front*(z-h/2)), scale * (front*towards + up*(z-h/2))
	}
	return p
}

func (p projection) draw(part toolpath.Layers, first, end int) {
	width, height := p.width, p.height
	for layer := first; layer < end; layer++ {
		path := part.Paths[layer]
		if len(path) == 0 {
			continue
		}
		z := part.Elevations[layer]
		for _, seg := range path {
			x, y, a := p.project(seg.From, z)
			u, v, b := p.project(seg.To, z)
			if p.radius > 0 {
				stroke(p.depth, width, height, x, y, a, u, v, b, p.radius)
				continue
			}
			steps := max(1, int(math.Ceil(max(math.Abs(x-u), math.Abs(y-v)))))
			for i := 0; i <= steps; i++ {
				t := float64(i) / float64(steps)
				col, row := int(x+(u-x)*t+.5), int(y+(v-y)*t+.5)
				if col < 0 || col >= width || row < 0 || row >= height {
					continue
				}
				at := row*width + col
				p.depth[at] = max(p.depth[at], a+(b-a)*t)
			}
		}
	}
}

func projectModel(part toolpath.Layers, rotation angle, width, height int, bead float64) projection {
	p := newProjection(part, rotation, width, height, bead)
	p.draw(part, 0, len(part.Paths))
	return p
}

// Keep the whole part for the outline; add only newly finished layers to the solid.
type modelCache struct {
	source       *[]toolpath.Segment
	rotation     angle
	whole, solid projection
	finished     int
	bead         float64
}

func (cache *modelCache) update(part toolpath.Layers, rotation angle, width, height, finished int) {
	if cache.source != &part.Paths[0] || rotation != cache.rotation || cache.whole.width != width || cache.whole.height != height {
		*cache = modelCache{source: &part.Paths[0], rotation: rotation, bead: cache.bead, whole: projectModel(part, rotation, width, height, cache.bead)}
	}
	if finished == len(part.Paths) {
		cache.solid = cache.whole
	} else {
		if cache.solid.depth == nil || finished < cache.finished {
			cache.solid = newProjection(part, rotation, width, height, cache.bead)
			cache.finished = 0
		}
		cache.solid.draw(part, cache.finished, finished)
	}
	cache.finished = finished
}

// Trace exposed edges, then shade the depth gradient with ordered dot patterns.
func (p projection) dot(x, y int) bool {
	i := y*p.width + x
	z := p.depth[i]
	if math.IsInf(z, -1) {
		return false
	}
	if x == 0 || y == 0 || x == p.width-1 || y == p.height-1 {
		return true
	}
	for _, j := range []int{i - 1, i + 1, i - p.width, i + p.width} {
		const edgeDepthDots = 3
		if z-p.depth[j] > edgeDepthDots {
			return true
		}
	}
	slope := p.depth[i+1] - p.depth[i-1]
	rise := p.depth[i+p.width] - p.depth[i-p.width]
	light := (slope + rise + 2) / math.Sqrt(4+slope*slope+rise*rise)
	switch {
	case light > 1.35:
		return (x+y)%2 == 0
	case light > .5:
		return x%2 == 0 && y%2 == 0
	case light > 0:
		return x%2 == 0 && y%4 == 0
	default:
		return false
	}
}
func (cache *modelCache) lines(head *api.Position) []watchLine {
	p := cache.solid
	width, height := p.width/dotsAcross, p.height/dotsDown
	hx, hy := -1, -1
	if head != nil {
		x, y, _ := p.project(toolpath.Point{X: head.X, Y: head.Y}, head.Z)
		if x >= -.5 && y >= -.5 {
			hx, hy = int(x+.5)/dotsAcross, int(y+.5)/dotsDown
		}
	}
	rows := make([]watchLine, height)
	for y := range height {
		var line strings.Builder
		for x := range width {
			if x == hx && y == hy {
				line.WriteRune('◆')
				continue
			}
			var bits rune
			ghost := false
			for dy := range dotsDown {
				for dx := range dotsAcross {
					u, v := x*dotsAcross+dx, y*dotsDown+dy
					if math.IsInf(p.depth[v*p.width+u], -1) && cache.whole.dot(u, v) {
						ghost = true
					}
					if p.dot(u, v) {
						bits |= dotBits[dy][dx]
					}
				}
			}
			if bits == 0 && ghost {
				line.WriteRune('·')
			} else if bits == 0 {
				line.WriteByte(' ')
			} else {
				line.WriteRune(brailleBase + bits)
			}
		}
		rows[y] = watchLine{Text: strings.TrimRight(line.String(), " "), Style: stylePath}
	}
	return rows
}
