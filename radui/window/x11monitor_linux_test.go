//go:build linux

package window

import (
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/internal/x11"
)

func TestX11MonitorFor(t *testing.T) {
	ms := []x11.Monitor{
		{X: 0, Y: 0, W: 1920, H: 1080},
		{X: 1920, Y: 0, W: 1280, H: 1024},
		{X: 1920, Y: 0, W: 1280, H: 1024}, // a clone: ties go to the first
		{X: -1000, Y: 1080, W: 1000, H: 800},
	}
	for _, c := range []struct {
		r    gfx.Rect
		want int
	}{
		{gfx.Rect{X: 100, Y: 100, W: 200, H: 100}, 0},
		{gfx.Rect{X: 2000, Y: 100, W: 200, H: 100}, 1},
		{gfx.Rect{X: 1800, Y: 100, W: 200, H: 100}, 0},  // 120 px on 0, 80 on 1
		{gfx.Rect{X: 1850, Y: 100, W: 200, H: 100}, 1},  // 70 on 0, 130 on 1
		{gfx.Rect{X: 1820, Y: 100, W: 200, H: 100}, 0},  // 100 and 100: the first
		{gfx.Rect{X: -500, Y: 1000, W: 600, H: 300}, 3}, // 500x220 on 3, 100x80 on 0
		{gfx.Rect{X: 5000, Y: 50, W: 100, H: 100}, 1},   // off every monitor: nearest
		{gfx.Rect{X: -3000, Y: 1500, W: 10, H: 10}, 3},
		{gfx.Rect{X: 100, Y: 100}, 0}, // empty: by its point
	} {
		if got := x11MonitorFor(c.r, ms); got != c.want {
			t.Errorf("x11MonitorFor(%v) = %d, want %d", c.r, got, c.want)
		}
	}
	if got := x11MonitorFor(gfx.Rect{X: 10, Y: 10, W: 5, H: 5}, ms[:1]); got != 0 {
		t.Errorf("one monitor: %d", got)
	}
}

func TestX11FrameInterval(t *testing.T) {
	hz60 := time.Duration(math.Round(1e9 / 60.0))
	for _, c := range []struct {
		hz   float64
		want time.Duration
	}{
		{60, hz60},
		{0, hz60},
		{-5, hz60},
		{math.NaN(), hz60},
		{144, time.Duration(math.Round(1e9 / 144.0))},
		{59.94, time.Duration(math.Round(1e9 / 59.94))},
		{75.02467, time.Duration(math.Round(1e9 / 75.02467))},
		{1, time.Second / 20},
		{100000, time.Second / 500},
		{math.Inf(1), time.Second / 500},
	} {
		if got := x11FrameInterval(c.hz); got != c.want {
			t.Errorf("x11FrameInterval(%v) = %v, want %v", c.hz, got, c.want)
		}
	}
}
