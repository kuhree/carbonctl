package main

// The layer and the part as shaded color pictures, for a terminal that shows
// images. Pure: a picture is decided by its spec and the part.

import (
	"math"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
)

const (
	// A picture above this many pixels is drawn smaller, and the terminal
	// scales it to its cells.
	picturePixelsMaximum = 600_000
	// Above this many segments the part is drawn without smoothing.
	smoothSegmentsMaximum = 100_000
	smoothing             = 2
	// beadMillimetres is half the width an extrusion is drawn with in the
	// part; a little over the real one, so that walls close up.
	beadMillimetres   = 0.35
	layerBeadDiameter = 0.42
	beadPixelsMaximum = 14
)

// The web page's filament color, and gray for what is still to be printed.
var (
	filamentColor = [3]float64{0xf2, 0x75, 0x4e}
	planColor     = [3]float64{0x9a, 0xa4, 0xad}
)

const (
	planAlpha     = 60
	previousAlpha = 55
)

type cellSize struct{ width, height int }

type pictureKind int

const (
	noPicture pictureKind = iota
	layerPicture
	modelPicture
)

// pictureSpec is everything a picture is made of. Two equal specs are the same
// picture, so it is sent again only when the spec changes.
type pictureSpec struct {
	kind          pictureKind
	source        *[]toolpath.Segment
	layer         int
	rotation      angle
	finished      int
	columns, rows int
	cell          cellSize
}

// nozzleMark is where the nozzle is, as fractions of the picture. It is a
// picture of its own, so that the part is not sent again when the head moves.
type nozzleMark struct {
	on   bool
	x, y float64
}

type pictureArea struct {
	spec   pictureSpec
	nozzle nozzleMark
}

// size is the picture's pixels: its cells', or fewer of the same shape.
func (spec pictureSpec) size() (int, int) {
	width, height := spec.columns*spec.cell.width, spec.rows*spec.cell.height
	if pixels := width * height; pixels > picturePixelsMaximum {
		shrink := math.Sqrt(picturePixelsMaximum / float64(pixels))
		width, height = int(float64(width)*shrink), int(float64(height)*shrink)
	}
	return max(1, width), max(1, height)
}

// layerFit places a layer seen from above: the whole part, centered, with the
// front of the bed below.
func layerFit(part toolpath.Layers, width, height int) (func(toolpath.Point) (float64, float64), float64) {
	spanX := max(minimumSpanMillimetres, part.High.X-part.Low.X)
	spanY := max(minimumSpanMillimetres, part.High.Y-part.Low.Y)
	margin := float64(min(width, height))/50 + 3
	scale := max(0, min((float64(width)-2*margin)/spanX, (float64(height)-2*margin)/spanY))
	return func(p toolpath.Point) (float64, float64) {
		return float64(width)/2 + (p.X-part.Low.X-spanX/2)*scale, float64(height)/2 + (part.High.Y-p.Y-spanY/2)*scale
	}, scale
}

func mark(x, y float64, width, height int) nozzleMark {
	if x < 0 || y < 0 || x >= float64(width) || y >= float64(height) {
		return nozzleMark{}
	}
	return nozzleMark{on: true, x: x / float64(width), y: y / float64(height)}
}

func layerArea(part toolpath.Layers, layer int, cell cellSize, columns, rows int, head *api.Position) pictureArea {
	area := pictureArea{spec: pictureSpec{kind: layerPicture, source: &part.Paths[0], layer: layer, columns: columns, rows: rows, cell: cell}}
	if head != nil {
		width, height := area.spec.size()
		project, _ := layerFit(part, width, height)
		x, y := project(toolpath.Point{X: head.X, Y: head.Y})
		area.nozzle = mark(x, y, width, height)
	}
	return area
}

func modelArea(part toolpath.Layers, rotation angle, finished int, cell cellSize, columns, rows int, head *api.Position) pictureArea {
	area := pictureArea{spec: pictureSpec{kind: modelPicture, source: &part.Paths[0], rotation: rotation, finished: finished, columns: columns, rows: rows, cell: cell}}
	if head != nil {
		width, height := area.spec.size()
		x, y, _ := fitProjection(part, rotation, width, height).project(toolpath.Point{X: head.X, Y: head.Y}, head.Z)
		area.nozzle = mark(x, y, width, height)
	}
	return area
}

// stroke lays a round bead along a line into a depth buffer: the nearest
// surface at each pixel wins.
func stroke(depth []float64, width, height int, x, y, z, u, v, w, radius float64) {
	dx, dy := u-x, v-y
	length := dx*dx + dy*dy
	// Each row is searched only as far as the slanted line's band reaches.
	band := math.Inf(1)
	if math.Abs(dy) > 1e-9 {
		band = radius * math.Sqrt(length) / math.Abs(dy)
	}
	for row := max(0, int(math.Ceil(min(y, v)-radius))); row <= min(height-1, int(max(y, v)+radius)); row++ {
		from, to := min(x, u)-radius, max(x, u)+radius
		if !math.IsInf(band, 1) {
			middle := x + dx*(float64(row)-y)/dy
			from, to = max(from, middle-band), min(to, middle+band)
		}
		for col := max(0, int(math.Ceil(from))); col <= min(width-1, int(to)); col++ {
			t := 0.0
			if length > 0 {
				t = min(1, max(0, ((float64(col)-x)*dx+(float64(row)-y)*dy)/length))
			}
			at := row*width + col
			near := z + (w-z)*t
			a, b := float64(col)-x-dx*t, float64(row)-y-dy*t
			if rise := radius*radius - a*a - b*b; rise >= 0 && near+radius > depth[at] {
				depth[at] = max(depth[at], near+math.Sqrt(rise))
			}
		}
	}
}

func paintPixel(pixels []byte, at int, color [3]float64, light float64, alpha byte) {
	for i, channel := range color {
		pixels[4*at+i] = byte(min(255, max(0, channel*light)))
	}
	pixels[4*at+3] = alpha
}

// shrink averages blocks of factor × factor pixels, weighting color by alpha,
// which smooths the edges.
func shrink(pixels []byte, width, height, factor int) []byte {
	if factor == 1 {
		return pixels
	}
	out := make([]byte, 4*(width/factor)*(height/factor))
	for y := range height / factor {
		for x := range width / factor {
			var sum [3]int
			alpha := 0
			for dy := range factor {
				for dx := range factor {
					at := 4 * ((y*factor+dy)*width + x*factor + dx)
					a := int(pixels[at+3])
					alpha += a
					for i := range sum {
						sum[i] += a * int(pixels[at+i])
					}
				}
			}
			if alpha == 0 {
				continue
			}
			at := 4 * (y*(width/factor) + x)
			for i := range sum {
				out[at+i] = byte(sum[i] / alpha)
			}
			out[at+3] = byte(alpha / (factor * factor))
		}
	}
	return out
}

// renderLayer draws the layer's beads lit from their middle, over a faint
// trace of the layer under it.
func renderLayer(part toolpath.Layers, layer, width, height int) []byte {
	w, h := width*smoothing, height*smoothing
	project, scale := layerFit(part, w, h)
	radius := min(beadPixelsMaximum*smoothing, max(1.3*smoothing, layerBeadDiameter/2*scale))
	trace := func(index int) []float64 {
		depth := make([]float64, w*h)
		if index >= 0 {
			for _, segment := range part.Paths[index] {
				x, y := project(segment.From)
				u, v := project(segment.To)
				stroke(depth, w, h, x, y, 0, u, v, 0, radius)
			}
		}
		return depth
	}
	top, under := trace(layer-1), trace(layer-2)
	pixels := make([]byte, 4*w*h)
	for at, rise := range top {
		switch {
		case rise > 0:
			paintPixel(pixels, at, filamentColor, .65+.45*rise/radius, 255)
		case under[at] > 0:
			paintPixel(pixels, at, planColor, 1, previousAlpha)
		}
	}
	return shrink(pixels, w, h, smoothing)
}

// shade colors the nearest surface by the way it faces, from the slope of the
// depth around it, and what only the whole part covers as a faint plan.
func shade(solid, whole []float64, width, height, reach int) []byte {
	pixels := make([]byte, 4*width*height)
	// Light from above and to the left, toward the viewer.
	const lightX, lightY, lightZ = -.37, -.55, .75
	// A step deeper than this many pixels is an edge, not a slope.
	edge := 6 * float64(reach)
	for y := range height {
		for x := range width {
			at := y*width + x
			z := solid[at]
			if math.IsInf(z, -1) {
				if !math.IsInf(whole[at], -1) {
					paintPixel(pixels, at, planColor, 1, planAlpha)
				}
				continue
			}
			behind := false
			slope := func(before, after int, has, hasAfter bool) float64 {
				sum, count := 0.0, 0.0
				if has {
					if d := z - solid[before]; math.Abs(d) < edge {
						sum, count = sum+d, count+1
					} else if d > 0 {
						behind = true
					}
				}
				if hasAfter {
					if d := solid[after] - z; math.Abs(d) < edge {
						sum, count = sum+d, count+1
					} else if d < 0 {
						behind = true
					}
				}
				return sum / max(1, count) / float64(reach)
			}
			dx := slope(at-reach, at+reach, x >= reach, x+reach < width)
			dy := slope(at-reach*width, at+reach*width, y >= reach, y+reach < height)
			facing := max(0, (-dx*lightX-dy*lightY+lightZ)/math.Sqrt(dx*dx+dy*dy+1))
			light := .3 + .85*facing
			if behind {
				light *= .7
			}
			paintPixel(pixels, at, filamentColor, light, 255)
		}
	}
	return pixels
}

// pictureCache keeps the part's depth between pictures, so that a finished
// layer adds only itself.
type pictureCache struct {
	model modelCache
}

// render is the picture as RGBA pixels, row by row, and its size.
func (cache *pictureCache) render(part toolpath.Layers, spec pictureSpec) ([]byte, int, int) {
	width, height := spec.size()
	if spec.kind == layerPicture {
		return renderLayer(part, spec.layer, width, height), width, height
	}
	factor := smoothing
	segments := 0
	for _, path := range part.Paths {
		segments += len(path)
	}
	if segments > smoothSegmentsMaximum {
		factor = 1
	}
	cache.model.bead = beadMillimetres
	cache.model.update(part, spec.rotation, width*factor, height*factor, spec.finished)
	pixels := shade(cache.model.solid.depth, cache.model.whole.depth, width*factor, height*factor, factor)
	return shrink(pixels, width*factor, height*factor, factor), width, height
}

// nozzlePicture is the diamond that marks the nozzle, edged to show on the part.
func nozzlePicture(size int) []byte {
	pixels := make([]byte, 4*size*size)
	half := float64(size-1) / 2
	for y := range size {
		for x := range size {
			switch from := (math.Abs(float64(x)-half) + math.Abs(float64(y)-half)) / max(1, half); {
			case from <= .65:
				paintPixel(pixels, y*size+x, [3]float64{255, 255, 255}, 1, 255)
			case from <= 1:
				paintPixel(pixels, y*size+x, [3]float64{13, 17, 23}, 1, 255)
			}
		}
	}
	return pixels
}
