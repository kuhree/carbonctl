package main

// The kitty graphics protocol: what is asked of the terminal, what it answers
// and what puts a picture on it. Pure: the shell writes it.

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/toolpath"
)

const (
	graphicsQueryIdentity = 31
	partImage             = 7301
	nozzleImage           = 7302
	// The protocol's limit for one escape sequence's payload.
	chunkBytes = 4096
	// An answer later than this is ignored, and the page stays in braille.
	graphicsAnswerLimit = 2 * time.Second
)

// graphicsQuery asks whether pictures can be shown, then the pixels of a cell,
// then the device attributes, which every terminal answers. Each answer is
// read as input and never as keys.
var graphicsQuery = fmt.Sprintf("\x1b_Gi=%d,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\\x1b[16t\x1b[c", graphicsQueryIdentity)

func isGraphicsAnswer(reply string) bool {
	body, found := strings.CutPrefix(reply, "_G")
	control, message, _ := strings.Cut(body, ";")
	return found && control == "i="+strconv.Itoa(graphicsQueryIdentity) && message == "OK"
}

// cellAnswer reads the answer to the cell-size question: CSI 6;height;width t.
func cellAnswer(reply string) (cellSize, bool) {
	var height, width int
	if n, _ := fmt.Sscanf(reply, "[6;%d;%dt", &height, &width); n != 2 || height <= 0 || width <= 0 {
		return cellSize{}, false
	}
	return cellSize{width: width, height: height}, true
}

// coarse keeps one shade in eight, which the eye does not tell apart and the
// compression makes a third of the bytes of.
func coarse(pixels []byte) []byte {
	out := make([]byte, len(pixels))
	for i, value := range pixels {
		out[i] = value
		if value != 255 {
			out[i] = value &^ 7
		}
	}
	return out
}

// imageSequence sends pixels, compressed, under an identity. q=2 asks the terminal to
// answer nothing, so nothing arrives among the keys.
func imageSequence(control string, pixels []byte, width, height int) string {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	writer.Write(coarse(pixels))
	writer.Close()
	data := base64.StdEncoding.EncodeToString(compressed.Bytes())
	var out strings.Builder
	control = fmt.Sprintf("%s,q=2,f=32,o=z,s=%d,v=%d,", control, width, height)
	for first := true; first || data != ""; first = false {
		chunk := data[:min(len(data), chunkBytes)]
		data = data[len(chunk):]
		more := 0
		if data != "" {
			more = 1
		}
		if !first {
			control = "q=2,"
		}
		fmt.Fprintf(&out, "\x1b_G%sm=%d;%s\x1b\\", control, more, chunk)
	}
	return out.String()
}

// deleteImage removes an image and frees what the terminal holds of it.
func deleteImage(identity int) string {
	return fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", identity)
}

// screenPictures is what the terminal holds, so only a change is sent.
type screenPictures struct {
	cache  pictureCache
	spec   pictureSpec
	row    int
	nozzle nozzleMark
	placed bool
}

// forget is for a cleared screen: the terminal dropped what was placed.
func (screen *screenPictures) forget() {
	screen.spec, screen.nozzle, screen.placed = pictureSpec{}, nozzleMark{}, false
}

// leave removes every picture.
func (screen *screenPictures) leave() string {
	screen.forget()
	return deleteImage(partImage) + deleteImage(nozzleImage)
}

func findPicture(lines []watchLine) (pictureArea, int) {
	for row, line := range lines {
		if line.Picture.spec.kind != noPicture {
			return line.Picture, row
		}
	}
	return pictureArea{}, 0
}

// changes brings the terminal's pictures to what the lines show.
func (screen *screenPictures) changes(lines []watchLine, part toolpath.Layers) string {
	area, row := findPicture(lines)
	if area.spec.kind == noPicture {
		if !screen.placed {
			return ""
		}
		return screen.leave()
	}
	var out strings.Builder
	spec := area.spec
	moved := !screen.placed || spec != screen.spec || row != screen.row
	if moved {
		pixels, width, height := screen.cache.render(part, spec)
		out.WriteString(deleteImage(partImage))
		fmt.Fprintf(&out, "\x1b[%d;1H", row+1)
		out.WriteString(imageSequence(fmt.Sprintf("a=T,i=%d,p=1,c=%d,r=%d,C=1", partImage, spec.columns, spec.rows), pixels, width, height))
	}
	if moved || area.nozzle != screen.nozzle {
		out.WriteString(deleteImage(nozzleImage))
		if area.nozzle.on {
			out.WriteString(placeNozzle(area, row))
		}
	}
	screen.spec, screen.row, screen.nozzle, screen.placed = spec, row, area.nozzle, true
	return out.String()
}

// placeNozzle puts the diamond's middle on the head, inside its cell.
func placeNozzle(area pictureArea, row int) string {
	cell := area.spec.cell
	size := max(5, cell.height*3/4) | 1
	x := max(0, int(area.nozzle.x*float64(area.spec.columns*cell.width))-size/2)
	y := max(0, int(area.nozzle.y*float64(area.spec.rows*cell.height))-size/2)
	control := fmt.Sprintf("a=T,i=%d,p=1,z=1,C=1,X=%d,Y=%d", nozzleImage, x%cell.width, y%cell.height)
	return fmt.Sprintf("\x1b[%d;%dH", row+1+y/cell.height, 1+x/cell.width) + imageSequence(control, nozzlePicture(size), size, size)
}
