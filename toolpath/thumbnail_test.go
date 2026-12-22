package toolpath

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"
)

func TestOverview(t *testing.T) {
	text := "EXCLUDE_OBJECT_DEFINE " + strings.Repeat("x", 5000) + "\nM83\n;LAYER_CHANGE\nG1 X2 E1\n;LAYER_CHANGE\nG1 X42 E1\nG1 Y20 E1\n;LAYER_CHANGE\nG1 Y21 E1\n"
	layers := Slice([]byte(text))
	if layers.Overview != 2 || Project(Slice([]byte("G1 X1 E1"))) != nil {
		t.Fatal(layers)
	}
	picture := Project(layers)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, picture); err != nil {
		t.Fatal(err)
	}
	header := "; thumbnail begin 256x256\n; " + base64.StdEncoding.EncodeToString(encoded.Bytes()) + "\n; thumbnail end"
	if image := Embedded([]byte(header)); image == nil || image.Bounds() != picture.Bounds() {
		t.Fatal("lost slicer image")
	}
	if Embedded([]byte(header[:len(header)-5])) != nil {
		t.Fatal("accepted a partial block")
	}
}

func FuzzEmbedded(f *testing.F) {
	f.Add([]byte("; thumbnail begin 1x1\n; abcd\n; thumbnail end"))
	f.Fuzz(func(t *testing.T, header []byte) { Embedded(header[:min(len(header), HeaderMaximumBytes)]) })
}
