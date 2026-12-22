package toolpath

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
)

const (
	HeaderMaximumBytes     = 256 << 10
	thumbnailPixels        = 256
	embeddedMaximumPixels  = 512
	projectionMarginPixels = 10
	projectionDepth        = 0.42
	projectionRise         = 0.55
)

// Embedded accepts only a small, decodable PNG from the slicer's header.
func Embedded(header []byte) image.Image {
	_, body, ok := bytes.Cut(header, []byte("; thumbnail begin "))
	if !ok {
		return nil
	}
	_, body, ok = bytes.Cut(body, []byte("\n"))
	if !ok {
		return nil
	}
	data, _, ok := bytes.Cut(body, []byte("; thumbnail end"))
	if !ok {
		return nil
	}
	encoded := bytes.ReplaceAll(data, []byte("; "), nil)
	decoded := make([]byte, base64.StdEncoding.DecodedLen(len(encoded)))
	n, err := base64.StdEncoding.Decode(decoded, encoded)
	if err != nil {
		return nil
	}
	config, err := png.DecodeConfig(bytes.NewReader(decoded[:n]))
	if err != nil || config.Width > embeddedMaximumPixels || config.Height > embeddedMaximumPixels {
		return nil
	}
	picture, err := png.Decode(bytes.NewReader(decoded[:n]))
	if err != nil {
		return nil
	}
	return picture
}

// Project stacks the paths from the bed up. At each height the front
// edges are darker than the top, so a cutout stays visible at list size.
func Project(layers Layers) image.Image {
	if len(layers.Paths) == 0 || !isHeight(layers.HeightMillimetres) {
		return nil
	}
	width, depth := layers.High.X-layers.Low.X, layers.High.Y-layers.Low.Y
	across, down := width+projectionDepth*depth, projectionRise*depth+layers.HeightMillimetres
	scale := (thumbnailPixels - 2*projectionMarginPixels) / max(across, down, 1)
	picture := image.NewRGBA(image.Rect(0, 0, thumbnailPixels, thumbnailPixels))
	previous := 0
	for index, path := range layers.Paths {
		height := int(math.Round(float64(index+1) / float64(len(layers.Paths)) * layers.HeightMillimetres * scale))
		project := func(p Point) (int, int) {
			x, y := p.X-layers.Low.X, p.Y-layers.Low.Y
			return int(thumbnailPixels/2 + (x+projectionDepth*y-across/2)*scale), int(thumbnailPixels/2+(down/2-projectionRise*y)*scale) - height
		}
		for _, segment := range path {
			x, y := project(segment.From)
			endX, endY := project(segment.To)
			dx, dy := endX-x, endY-y
			steps := max(1, dx, -dx, dy, -dy)
			side := color.RGBA{32, 103, 95, 255}
			if math.Abs(segment.To.Y-segment.From.Y) > math.Abs(segment.To.X-segment.From.X) {
				side = color.RGBA{26, 78, 78, 255}
			}
			for step := 0; step <= steps; step++ {
				a, b := x+dx*step/steps, y+dy*step/steps
				for row := height - previous + 1; row > 0; row-- {
					picture.SetRGBA(a, b+row, side)
				}
				picture.SetRGBA(a, b, color.RGBA{95, 187, 160, 255})
			}
		}
		previous = height
	}
	return picture
}

func isHeight(mm float64) bool { return mm >= 0 && mm <= maximumCoordinateMillimetres }
