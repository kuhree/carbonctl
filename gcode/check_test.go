package gcode

import (
	"strings"
	"testing"
)

const firstLayer = "; filament_type = PLA\n;LAYER_CHANGE\nG1 X100 Y100 E1\n"

func TestCheck(t *testing.T) {
	for _, tc := range []struct{ commands, reason string }{
		{"M82\nG92 E3\nG1 Y264.5 E2", ""},
		{"M83\nG1 Y264.5 E-1", ""},
		{"M83\nG1 Y264.5 E1", "outside bed"},
		{"G1 Y264.5\nG1 Y200 E2", "outside bed"},
		{"G1 Y300", "travel"},
		{"G1 X202 Y264.5 Z257.5", ""},
		{"G1 Y270.01", "travel"},
		{"G1 Z258.01", "travel"},
		{"G1 X170.249 Y256.401 E2", "line 4: move outside bed at Y256.401 mm (limit 256 mm)"},
		{"G1 X253.991 Y233.96\nG3 Z5.4 I1.217 J0 P1", ""},
		{"G1 X254.375 Y239.091\nG3 Z5.8 I1.213 J-.094 P1", "line 5: arc outside travel limits at X256.805 mm (limit 256.5 mm)"},
		{"M749\nG1 E2\nG1 X123", "M749"},
		{"M749\nG1 X123 E2", ""},
		{"M749\n;LAYER_CHANGE\nM84", "M749"},
		{"G1 X253 Y21\nG2 I0 J-2", "cutter"},
		{"G1 X1E2", "invalid"},
	} {
		_, err := Check(strings.NewReader(firstLayer + tc.commands))
		if tc.reason == "" && err != nil || tc.reason != "" && (err == nil || !strings.Contains(err.Error(), tc.reason)) {
			t.Errorf("%s: %v", tc.commands, err)
		}
	}
}
func FuzzCheck(f *testing.F) {
	for _, s := range []string{firstLayer, firstLayer + "M749", firstLayer + "G2 I12 J0", firstLayer + "G90\nG1 X0 E2"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		types, err := Check(strings.NewReader(s))
		if err == nil && len(types) == 0 {
			t.Fatal("accepted without a material")
		}
	})
}
