package toolpath

import "testing"

func TestExtrusion(t *testing.T) {
	layers := Slice([]byte("G1 X100 E4\n;LAYER_CHANGE\nG92 E0\nG0 X2 Y1\nG1 Y5 E2\nG1 X20 E1\n;LAYER_CHANGE\nM83\nG0 X3 Y2\nG3 X3 Y2 I1 J0 E1\nG1 X7 E1\n"))
	if len(layers.Paths) != 2 || len(layers.Paths[0]) != 1 || len(layers.Paths[1]) <= 2 || layers.Low != (Point{2, 1}) || layers.High != (Point{7, 5}) {
		t.Fatalf("%+v", layers)
	}
}

func FuzzSlice(f *testing.F) {
	f.Add([]byte(";LAYER_CHANGE\nG1 X1 E1"))
	f.Add([]byte(";LAYER_CHANGE\nG2 I1e308 E1"))
	f.Fuzz(func(t *testing.T, text []byte) {
		layers := Slice(text)
		for _, path := range layers.Paths {
			for _, s := range path {
				for _, p := range []Point{s.From, s.To} {
					if !(p.X >= layers.Low.X && p.X <= layers.High.X && p.Y >= layers.Low.Y && p.Y <= layers.High.Y) {
						t.Fatal(p)
					}
				}
			}
		}
	})
}
