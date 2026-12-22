package main

import (
	"math"
	"strings"

	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
)

type angle struct{ yaw, pitch float64 }

const turnRadians = math.Pi / 12

var initialAngle = angle{2 * turnRadians, 2 * turnRadians}

type projection struct {
	width, height int
	depth         []float64
}

// Keep only the nearest extrusion at each braille dot. Depth is in dot units.
func projectModel(part toolpath.Layers, rotation angle, width, height int) projection {
	p := projection{width, height, make([]float64, width*height)}
	for i := range p.depth {
		p.depth[i] = math.Inf(-1)
	}
	s, c := math.Sincos(rotation.yaw)
	up, front := math.Sincos(rotation.pitch)
	w, d, h := part.High.X-part.Low.X, part.High.Y-part.Low.Y, part.HeightMillimetres
	across := math.Abs(c)*w + math.Abs(s)*d
	down := (math.Abs(s)*w+math.Abs(c)*d)*math.Abs(up) + h*math.Abs(front)
	scale := min(float64(width-3)/max(across, 1), float64(height-3)/max(down, 1))
	project := func(point toolpath.Point, z float64) (float64, float64, float64) {
		x, y := point.X-part.Low.X-w/2, point.Y-part.Low.Y-d/2
		towards := s*x - c*y
		return float64(width-1)/2 + scale*(c*x+s*y), float64(height-1)/2 + scale*(up*towards-front*z), scale * (front*towards + up*z)
	}
	for layer, path := range part.Paths {
		if len(path) == 0 {
			continue
		}
		z := part.Elevations[layer] - h/2
		for _, seg := range path {
			x, y, a := project(seg.From, z)
			u, v, b := project(seg.To, z)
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
	return p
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
func modelLines(part toolpath.Layers, rotation angle, width, height int) []watchLine {
	p := projectModel(part, rotation, width*dotsAcross, height*dotsDown)
	rows := make([]watchLine, height)
	for y := range height {
		var line strings.Builder
		for x := range width {
			var bits rune
			for dy := range dotsDown {
				for dx := range dotsAcross {
					if p.dot(x*dotsAcross+dx, y*dotsDown+dy) {
						bits |= dotBits[dy][dx]
					}
				}
			}
			if bits == 0 {
				line.WriteByte(' ')
			} else {
				line.WriteRune(brailleBase + bits)
			}
		}
		rows[y] = watchLine{strings.TrimRight(line.String(), " "), stylePath}
	}
	return rows
}
