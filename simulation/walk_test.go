package simulation

import (
	"math"
	"testing"
)

func TestThePathIsWalkedByDistanceAndFeedRate(t *testing.T) {
	// 10 mm, then a quarter turn of radius 10 about the origin, then up 10
	// mm, all at 10 mm a second.
	toolpath := PlanToolpath([]byte("G1 F600\n;LAYER_CHANGE\nG1 X10 ; out\nG3 X0 Y10 I-10 J0\nG1 E5\n;LAYER_CHANGE\nG91\nG1 Z10\n"))
	quarter := 5 * math.Pi / 10
	total := 2 + quarter
	cases := []struct {
		seconds, x, y, z float64
		layer            int
	}{
		{0, 0, 0, 0, 1},
		{0.5, 5, 0, 0, 1},
		{1 + quarter/2, 10 * math.Cos(math.Pi/4), 10 * math.Sin(math.Pi/4), 0, 1},
		{total - 0.5, 0, 10, 5, 2},
		{total + 9, 0, 10, 10, 2},
	}
	for _, test := range cases {
		got := toolpath.At(test.seconds)
		near := func(left, right float64) bool { return math.Abs(left-right) < 1e-6 }
		if !near(got.Position.X, test.x) || !near(got.Position.Y, test.y) || !near(got.Position.Z, test.z) || got.Layer != test.layer || !near(got.TotalSeconds, total) {
			t.Errorf("at %v got %+v", test.seconds, got)
		}
	}
	if end := toolpath.At(total); !end.IsDone || end.Progress != 100 {
		t.Errorf("at the end got %+v", end)
	}
}
