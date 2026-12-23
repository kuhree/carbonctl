package main

import (
	"math"
	"strings"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/printer"
	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
)

// Offset counts back from the latest job. Layer zero follows the report.
type selection struct{ Offset, Layer int }

func (s selection) press(key byte, jobs, layer, total int) selection {
	switch key {
	case 'f':
		return selection{}
	case 'k':
		if s.Offset+1 < jobs {
			return selection{Offset: s.Offset + 1}
		}
	case 'j':
		if s.Offset > 0 {
			return selection{Offset: s.Offset - 1}
		}
	case 'h', 'l':
		if total > 0 {
			delta := 1
			if key == 'h' {
				delta = -1
			}
			s.Layer = max(1, min(total, layer+delta))
		}
	}
	return s
}

type preview struct {
	browser
	selection
	Jobs    []printer.Job
	Layers  toolpath.Layers
	Message string
}

func (p preview) job() printer.Job {
	if p.page == fileModel || p.page == fileLayer {
		return p.fileJob()
	}
	if p.Offset >= len(p.Jobs) {
		return printer.Job{}
	}
	return p.Jobs[len(p.Jobs)-1-p.Offset]
}

func (p preview) layer() int {
	if p.Layer != 0 {
		return p.Layer
	}
	job := p.job()
	if (p.page == fileLayer || !job.Active()) && p.Layers.Overview > 0 {
		return p.Layers.Overview
	}
	return max(1, min(job.CurrentLayer, len(p.Layers.Paths)))
}

const (
	dotsAcross             = 2
	dotsDown               = 4
	brailleBase            = 0x2800
	minimumSpanMillimetres = 0.01
)

var dotBits = [dotsDown][dotsAcross]rune{{1, 8}, {2, 16}, {4, 32}, {64, 128}}

// Fit all layers in one coordinate system, with the front of the bed below.
func drawLayer(layers toolpath.Layers, layer, width, height int, head *api.Position) []watchLine {
	columns, rows := width*dotsAcross, height*dotsDown
	spanX, spanY := layers.High.X-layers.Low.X, layers.High.Y-layers.Low.Y
	scale := min(float64(columns-1)/max(minimumSpanMillimetres, spanX), float64(rows-1)/max(minimumSpanMillimetres, spanY))
	project := func(p toolpath.Point) (int, int) {
		x := (p.X-layers.Low.X-spanX/2)*scale + float64(columns-1)/2
		y := (layers.High.Y-p.Y-spanY/2)*scale + float64(rows-1)/2
		return int(math.Round(x)), int(math.Round(y))
	}
	cells := []rune(strings.Repeat(" ", width*height))
	for _, segment := range layers.Paths[layer-1] {
		x, y := project(segment.From)
		endX, endY := project(segment.To)
		dx, dy := endX-x, endY-y
		steps := max(1, dx, -dx, dy, -dy)
		for i := 0; i <= steps; i++ {
			a, b := x+dx*i/steps, y+dy*i/steps
			index := b/dotsDown*width + a/dotsAcross
			if cells[index] == ' ' {
				cells[index] = brailleBase
			}
			cells[index] |= dotBits[b%dotsDown][a%dotsAcross]
		}
	}
	if head != nil {
		x, y := project(toolpath.Point{X: head.X, Y: head.Y})
		if x >= 0 && x < columns && y >= 0 && y < rows {
			cells[y/dotsDown*width+x/dotsAcross] = '◆'
		}
	}
	lines := make([]watchLine, height)
	for i := range lines {
		lines[i] = watchLine{Text: strings.TrimRight(string(cells[i*width:(i+1)*width]), " "), Style: stylePath}
	}
	return lines
}
