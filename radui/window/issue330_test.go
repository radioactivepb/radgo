package window

import (
	"math"
	"testing"
)

// #330: a window over about 23170 by 23170 device pixels made
// newShmBuffer send wl_shm.create_pool an int32 size that wrapped, and
// the compositor disconnected the app.
func TestShmSizeNoWrap(t *testing.T) {
	for _, c := range []struct {
		w, h int
		ok   bool
	}{
		{640, 480, true},
		{16384, 16384, true},      // maxDeviceSide: 1 GiB
		{23170, 23170, true},      // 2147395600, just under 2^31
		{23171, 23171, false},     // wrapped negative
		{24000, 24000, false},     // the issue's SetSize probe
		{32768, 32768, false},     // wrapped to 0
		{math.MaxInt32, 1, false}, // w*4 alone wraps
		{1, math.MaxInt32/4 + 1, false},
		{0, 10, false},
		{10, -1, false},
	} {
		n, err := shmSize(c.w, c.h)
		if (err == nil) != c.ok {
			t.Errorf("shmSize(%d, %d) = %d, %v; want ok %v", c.w, c.h, n, err, c.ok)
			continue
		}
		if c.ok && int64(n) != int64(c.w)*4*int64(c.h) {
			t.Errorf("shmSize(%d, %d) = %d", c.w, c.h, n)
		}
		if c.ok && n > math.MaxInt32 {
			t.Errorf("shmSize(%d, %d) = %d does not fit int32", c.w, c.h, n)
		}
	}
}

// The Wayland window is kept so the whole buffer, decorations included,
// stays within maxDeviceSide device pixels at any scale, and so fits
// shmSize.
func TestFitScaleFitsShm(t *testing.T) {
	for _, s := range []float64{1, 1.25, 1.5, 2, 2.5, 3, 4} {
		for _, ex := range [][2]int{{0, 0}, {2 * 12, 30 + 2*12}} {
			w, h := fitScale(maxWindowSide, maxWindowSide, ex[0], ex[1], s)
			bw, bh := scaled(w+ex[0], s), scaled(h+ex[1], s)
			if bw > maxDeviceSide || bh > maxDeviceSide {
				t.Errorf("scale %v extra %v: %dx%d logical is %dx%d device", s, ex, w, h, bw, bh)
			}
			if _, err := shmSize(bw, bh); err != nil {
				t.Errorf("scale %v extra %v: %v", s, ex, err)
			}
		}
	}
	if w, h := fitScale(800, 600, 24, 54, 2); w != 800 || h != 600 {
		t.Errorf("fitScale changed an ordinary size to %dx%d", w, h)
	}
}

type optsBackend struct {
	fakeBackend
	got Options
}

func (b *optsBackend) newWindow(w *Window, o Options) (windowBackend, error) {
	b.got = o
	return &fakeWindow{w: w}, nil
}

// NewWindow caps sizes before any backend sees them, so a huge Options
// size (or a saved one) cannot wrap the int32 sizes platforms take.
func TestNewWindowCapsSize(t *testing.T) {
	be := &optsBackend{}
	a := &App{be: be}
	w, err := a.NewWindow(Options{Width: 32768, Height: math.MaxInt32, MinWidth: math.MaxInt32, MinHeight: 10,
		MaxWidth: 1 << 30, MaxHeight: 0})
	if err != nil {
		t.Fatal(err)
	}
	o := be.got
	if o.Width != maxWindowSide || o.Height != maxWindowSide || o.MinWidth != maxWindowSide || o.MinHeight != 10 ||
		o.MaxWidth != maxWindowSide || o.MaxHeight != 0 {
		t.Errorf("backend got %+v", o)
	}
	if w.width != maxWindowSide || w.height != maxWindowSide {
		t.Errorf("window size %dx%d", w.width, w.height)
	}
}
