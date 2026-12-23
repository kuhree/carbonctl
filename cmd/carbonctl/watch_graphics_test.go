package main

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"io"
	"regexp"
	"strings"
	"testing"

	"git.kuhree.com/kuhree.com/carbonctl/api"
)

// The terminal's answers are read as answers, byte by byte, and none as a key.
func TestAnswersAreNotKeys(t *testing.T) {
	var decoder keyDecoder
	var keys []byte
	var replies []string
	for _, b := range []byte("\x1b_Gi=31;OK\x1b\\\x1b[6;17;8t\x1b[?62;22cq\x1b[A") {
		key, reply := decoder.decode(b)
		if key != 0 {
			keys = append(keys, key)
		}
		if reply != "" {
			replies = append(replies, reply)
		}
	}
	if string(keys) != string([]byte{'q', upKey}) || len(replies) != 3 {
		t.Fatalf("keys %q replies %q", keys, replies)
	}
	if !isGraphicsAnswer(replies[0]) || isGraphicsAnswer(replies[2]) || isGraphicsAnswer("_Gi=31;EINVAL:no") {
		t.Fatal(replies)
	}
	if cell, ok := cellAnswer(replies[1]); !ok || cell != (cellSize{8, 17}) {
		t.Fatal(cell)
	}
}

func TestImageSequence(t *testing.T) {
	pixels := make([]byte, 4*200*200)
	for i := range pixels {
		pixels[i] = byte(i * 7 % 251 * i % 13)
	}
	sequence := imageSequence("a=T,i=1", pixels, 200, 200)
	var data strings.Builder
	chunks := regexp.MustCompile("\x1b_G([^;]*);([^\x1b]*)\x1b\\\\").FindAllStringSubmatch(sequence, -1)
	for i, chunk := range chunks {
		if len(chunk[2]) > chunkBytes || !strings.Contains(chunk[1], "q=2") || strings.HasSuffix(chunk[1], "m=1") != (i < len(chunks)-1) {
			t.Fatal(i, chunk[1])
		}
		data.WriteString(chunk[2])
	}
	compressed, err := base64.StdEncoding.DecodeString(data.String())
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(reader); !bytes.Equal(got, coarse(pixels)) {
		t.Fatal("pixels")
	}
}

// A picture takes the braille's place, is sent once, and leaves with its page.
func TestPicturesAreSentOnlyWhenTheyChange(t *testing.T) {
	view := layerView()
	view.Cell = cellSize{8, 16}
	view.Status.Position = api.Position{X: 5, Y: 5}
	var screen screenPictures
	var model modelCache
	send := func() (string, []watchLine) {
		lines := renderView(view, 80, 24, &model)
		return screen.changes(lines, view.Layers), lines
	}
	sent, lines := send()
	if !strings.Contains(sent, "a=T,i=7301") || !strings.Contains(sent, "a=T,i=7302") || strings.ContainsAny(texts(lines), "⠁⠂⠄⡀") || !strings.Contains(texts(lines), "◆ nozzle") {
		t.Fatal(texts(lines))
	}
	if sent, _ := send(); sent != "" {
		t.Fatal("sent again")
	}
	view.Status.Position.X = 6
	if sent, _ := send(); strings.Contains(sent, "i=7301") || !strings.Contains(sent, "a=T,i=7302") {
		t.Fatal("a head move sends the nozzle alone")
	}
	view.Layer = 2
	if sent, _ := send(); !strings.Contains(sent, "a=T,i=7301") {
		t.Fatal("layer change")
	}
	view.navigate('m')
	if sent, lines := send(); !strings.Contains(sent, "a=T,i=7301") || !strings.Contains(texts(lines), "faint plan") {
		t.Fatal(texts(lines))
	}
	view.navigate('b')
	if sent, _ := send(); sent != deleteImage(partImage)+deleteImage(nozzleImage) {
		t.Fatalf("%q", sent)
	}
}

func TestRenderedPictures(t *testing.T) {
	view := layerView()
	var cache pictureCache
	for _, kind := range []pictureKind{layerPicture, modelPicture} {
		spec := pictureSpec{kind: kind, source: &view.Layers.Paths[0], layer: 1, rotation: initialAngle, finished: 1, columns: 40, rows: 10, cell: cellSize{8, 16}}
		pixels, width, height := cache.render(view.Layers, spec)
		if width != 320 || height != 160 || len(pixels) != 4*width*height {
			t.Fatal(width, height)
		}
		solid := 0
		for i := 3; i < len(pixels); i += 4 {
			if pixels[i] == 255 {
				solid++
			}
		}
		if solid == 0 || solid > width*height/2 {
			t.Fatal(kind, solid)
		}
	}
	huge := pictureSpec{columns: 2000, rows: 1000, cell: cellSize{20, 40}}
	if width, height := huge.size(); width*height > picturePixelsMaximum {
		t.Fatal(width, height)
	}
}

func BenchmarkPictures(b *testing.B) {
	view := layerView()
	for _, bench := range []struct {
		name string
		kind pictureKind
	}{{"layer", layerPicture}, {"turn", modelPicture}} {
		b.Run(bench.name, func(b *testing.B) {
			var cache pictureCache
			spec := pictureSpec{kind: bench.kind, source: &view.Layers.Paths[0], layer: 1, rotation: initialAngle, finished: 1, columns: 100, rows: 30, cell: cellSize{8, 16}}
			for b.Loop() {
				spec.rotation.yaw += turnRadians
				pixels, width, height := cache.render(view.Layers, spec)
				imageSequence("a=T", pixels, width, height)
			}
		})
	}
}
