package window

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

func TestFitWork(t *testing.T) {
	rect := func(x, y, w, h int32) win32.Rect { return win32.Rect{Left: x, Top: y, Right: x + w, Bottom: y + h} }
	hd := rect(0, 0, 1366, 728)          // 1366 by 768 less a task bar
	left := rect(-1920, 100, 1920, 1040) // a monitor left of the primary
	top := rect(0, 40, 1280, 680)        // the task bar at the top
	small := rect(0, 0, 1920, 1032)      // full HD, at 150 percent for a 1280 by 820 window
	for _, tc := range []struct {
		name          string
		r, work, want win32.Rect
	}{
		{"inside", rect(26, 26, 640, 480), hd, rect(26, 26, 640, 480)},
		{"exactly the work area", hd, hd, hd},
		{"too low", rect(26, 26, 1296, 859), hd, rect(26, 0, 1296, 728)},
		{"too wide", rect(26, 26, 1400, 500), hd, rect(0, 26, 1366, 500)},
		{"too large", rect(52, 52, 1942, 1286), small, small},
		{"fits, but runs off", rect(208, 208, 1200, 700), hd, rect(166, 28, 1200, 700)},
		{"left monitor", rect(-1900, 120, 2000, 500), left, rect(-1920, 120, 1920, 500)},
		{"off the left and top", rect(-20, 0, 600, 400), top, rect(0, 40, 600, 400)},
		{"no work area", rect(5, 6, 7000, 8000), win32.Rect{}, rect(5, 6, 7000, 8000)},
	} {
		if got := fitWork(tc.r, tc.work); got != tc.want {
			t.Errorf("%s: fitWork(%v, %v) = %v, want %v", tc.name, tc.r, tc.work, got, tc.want)
		}
	}
}

func TestLimitMin(t *testing.T) {
	work := win32.Rect{Left: 1920, Top: 40, Right: 3286, Bottom: 768}
	for _, tc := range []struct{ size, want win32.Point }{
		{win32.Point{X: 916, Y: 639}, win32.Point{X: 916, Y: 639}},
		{win32.Point{X: 1366, Y: 728}, win32.Point{X: 1366, Y: 728}},
		{win32.Point{X: 1816, Y: 700}, win32.Point{X: 1366, Y: 700}},
		{win32.Point{X: 1816, Y: 1247}, win32.Point{X: 1366, Y: 728}},
	} {
		if got := limitMin(tc.size, work); got != tc.want {
			t.Errorf("limitMin(%v) = %v, want %v", tc.size, got, tc.want)
		}
	}
	if got := limitMin(win32.Point{X: 9, Y: 9}, win32.Rect{}); got != (win32.Point{X: 9, Y: 9}) {
		t.Errorf("no work area: %v", got)
	}
}
