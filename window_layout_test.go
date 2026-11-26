package main

import "testing"

func TestFitWindow(t *testing.T) {
	cases := []struct {
		name string
		work rect
		want placement
	}{
		{"full hd, taskbar at bottom", rect{0, 0, 1920, 1040}, placement{X: 260, Y: 70, W: 1400, H: 900}},
		{"1920x1080 at 150% scaling", rect{0, 0, 1280, 672}, placement{X: 51, Y: 16, W: 1177, H: 640}},
		{"1366x768 laptop", rect{0, 0, 1366, 728}, placement{X: 55, Y: 29, W: 1256, H: 669}},
		{"second monitor left of primary", rect{-1920, 0, 0, 1040}, placement{X: -1660, Y: 70, W: 1400, H: 900}},
		{"taskbar on the left", rect{62, 0, 1920, 1080}, placement{X: 291, Y: 90, W: 1400, H: 900}},
		{"tiny screen", rect{0, 0, 1024, 600}, placement{X: 0, Y: 0, W: 1024, H: 600, Maximize: true}},
	}
	for _, c := range cases {
		got := fitWindow(c.work)
		if got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
		if !got.Maximize && (got.X < c.work.Left || got.Y < c.work.Top ||
			got.X+got.W > c.work.Right || got.Y+got.H > c.work.Bottom) {
			t.Errorf("%s: window %+v leaves the work area %+v", c.name, got, c.work)
		}
	}
}
