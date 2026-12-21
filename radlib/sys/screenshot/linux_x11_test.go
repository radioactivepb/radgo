//go:build unix && !darwin

package screenshot

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11/x11test"
)

var le = binary.LittleEndian

// The fake X server's screen: 1024x768, depth 24 at 32 bits per pixel,
// visual 0x21 with masks 0xff0000, 0xff00, 0xff.
const (
	fakeW, fakeH = 1024, 768
	fakeRoot     = 0x100
	fakeVisual   = 0x21
)

// desk is the pixel the fake desktop shows at x, y.
func desk(x, y int) uint32 { return uint32(x&0xff)<<16 | uint32(y&0xff)<<8 | 0x5a }

// fakeWin is a window of the fake server: its place on the root.
type fakeWin struct {
	r      image.Rectangle
	mapped bool
}

type fakeX struct {
	s       *x11test.Server
	wins    map[uint32]fakeWin
	getImgs atomic.Int32  // GetImage requests seen
	hold    chan struct{} // when set, GetImage waits for it
}

// startFakeX runs a fake X server with the windows and points the
// backend at it.
// hold, if not nil, makes GetImage wait until it is closed.
func startFakeX(t *testing.T, wins map[uint32]fakeWin, hold chan struct{}) *fakeX {
	t.Helper()
	f := &fakeX{wins: wins, hold: hold}
	f.s = x11test.New(t, x11test.Options{Handle: f.handle})
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", f.s.Display)
	t.Setenv("XAUTHORITY", filepath.Join(t.TempDir(), "none"))
	return f
}

const (
	opGetWindowAttributes  = 3
	opGetGeometry          = 14
	opTranslateCoordinates = 40
	opGetImage             = 73
	badWindow, badMatch    = 3, 8
)

func (f *fakeX) handle(r *x11test.Request) bool {
	id := le.Uint32(r.Data[4:])
	w, known := f.wins[id]
	switch r.Major {
	case opGetWindowAttributes:
		if !known {
			r.C.Error(r.Seq, badWindow, r.Major, 0, id)
			return true
		}
		b := make([]byte, 36)
		le.PutUint32(b[0:], fakeVisual)
		le.PutUint16(b[4:], 1)
		if w.mapped {
			b[18] = 2
		}
		r.C.Reply(r.Seq, 2, b)
	case opGetGeometry:
		if !known {
			r.C.Error(r.Seq, badWindow, r.Major, 0, id)
			return true
		}
		b := make([]byte, 24)
		le.PutUint32(b[0:], fakeRoot)
		le.PutUint16(b[4:], uint16(w.r.Min.X))
		le.PutUint16(b[6:], uint16(w.r.Min.Y))
		le.PutUint16(b[8:], uint16(w.r.Dx()))
		le.PutUint16(b[10:], uint16(w.r.Dy()))
		r.C.Reply(r.Seq, 24, b)
	case opTranslateCoordinates:
		if !known {
			r.C.Error(r.Seq, badWindow, r.Major, 0, id)
			return true
		}
		b := make([]byte, 24)
		le.PutUint16(b[4:], uint16(w.r.Min.X))
		le.PutUint16(b[6:], uint16(w.r.Min.Y))
		r.C.Reply(r.Seq, 1, b)
	case opGetImage:
		f.getImgs.Add(1)
		if f.hold != nil {
			<-f.hold
		}
		x, y := int(int16(le.Uint16(r.Data[8:]))), int(int16(le.Uint16(r.Data[10:])))
		rw, rh := int(le.Uint16(r.Data[12:])), int(le.Uint16(r.Data[14:]))
		screen := image.Rect(0, 0, fakeW, fakeH)
		var origin image.Point
		switch {
		case id == fakeRoot:
		case known && w.mapped:
			origin = w.r.Min
		default:
			r.C.Error(r.Seq, badMatch, r.Major, 0, id)
			return true
		}
		want := image.Rect(x, y, x+rw, y+rh).Add(origin)
		if !want.In(screen) || (id != fakeRoot && !want.In(w.r)) {
			r.C.Error(r.Seq, badMatch, r.Major, 0, id)
			return true
		}
		b := make([]byte, 24+4*rw*rh)
		le.PutUint32(b[0:], fakeVisual)
		for j := range rh {
			for i := range rw {
				le.PutUint32(b[24+4*(j*rw+i):], desk(want.Min.X+i, want.Min.Y+j))
			}
		}
		r.C.Reply(r.Seq, 24, b)
	default:
		return false
	}
	return true
}

// checkDesk checks that img shows the fake desktop at r.
func checkDesk(t *testing.T, img *image.RGBA, r image.Rectangle) {
	t.Helper()
	if img.Rect != image.Rect(0, 0, r.Dx(), r.Dy()) {
		t.Fatalf("image %v, want %v", img.Rect, r.Sub(r.Min))
	}
	for y := range r.Dy() {
		for x := range r.Dx() {
			p := desk(r.Min.X+x, r.Min.Y+y)
			c := img.RGBAAt(x, y)
			if c.R != uint8(p>>16) || c.G != uint8(p>>8) || c.B != uint8(p) || c.A != 255 {
				t.Fatalf("pixel %d,%d = %v, want %#06x", x, y, c, p)
			}
		}
	}
}

func TestX11Screen(t *testing.T) {
	f := startFakeX(t, nil, nil)
	shot, err := Screen(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	full := image.Rect(0, 0, fakeW, fakeH)
	if shot.Bounds != full || shot.Scale != 1 || shot.File != "" {
		t.Errorf("shot = %v %v %q", shot.Bounds, shot.Scale, shot.File)
	}
	checkDesk(t, shot.Image, full)
	// 1024*4 bytes a row fits 4096 rows in 16 MiB: one strip.
	if n := f.getImgs.Load(); n != 1 {
		t.Errorf("%d GetImage requests", n)
	}
	if _, err := Screen(context.Background(), &Options{MaxPixels: fakeW*fakeH - 1}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxPixels: %v", err)
	}
}

func TestX11Strips(t *testing.T) {
	f := startFakeX(t, nil, nil)
	old := stripRows
	stripRows = func(stride int) int { return 7 }
	defer func() { stripRows = old }()
	r := image.Rect(5, 3, 105, 53)
	shot, err := Area(context.Background(), r, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkDesk(t, shot.Image, r)
	if n := f.getImgs.Load(); n != 8 { // 50 rows in strips of 7
		t.Errorf("%d GetImage requests, want 8", n)
	}
}

func TestX11Area(t *testing.T) {
	startFakeX(t, nil, nil)
	ctx := context.Background()
	r := image.Rect(1000, 750, 1100, 800) // past the corner
	shot, err := Area(ctx, r, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := image.Rect(1000, 750, fakeW, fakeH)
	if shot.Bounds != want {
		t.Errorf("Bounds = %v, want %v", shot.Bounds, want)
	}
	checkDesk(t, shot.Image, want)
	for _, r := range []image.Rectangle{{}, image.Rect(2000, 0, 2010, 10), image.Rect(-20, -20, -10, -10)} {
		if _, err := Area(ctx, r, nil); !errors.Is(err, ErrNoArea) {
			t.Errorf("Area(%v) = %v", r, err)
		}
	}
	// A rectangle given corner first is made canonical.
	shot, err = Area(ctx, image.Rectangle{image.Pt(20, 20), image.Pt(10, 10)}, nil)
	if err != nil || shot.Bounds != image.Rect(10, 10, 20, 20) {
		t.Errorf("reversed Area = %v, %v", shot, err)
	}
}

func TestX11Window(t *testing.T) {
	startFakeX(t, map[uint32]fakeWin{
		0x500: {image.Rect(100, 200, 150, 240), true},
		0x501: {image.Rect(1000, 700, 1050, 740), true}, // partly off the screen
		0x502: {image.Rect(10, 10, 20, 20), false},
	}, nil)
	ctx := context.Background()
	shot, err := Window(ctx, 0x500, nil)
	if err != nil {
		t.Fatal(err)
	}
	if shot.Bounds != image.Rect(100, 200, 150, 240) || shot.Scale != 1 {
		t.Errorf("shot = %v %v", shot.Bounds, shot.Scale)
	}
	checkDesk(t, shot.Image, shot.Bounds)

	shot, err = Window(ctx, 0x501, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := image.Rect(1000, 700, fakeW, 740); shot.Bounds != want {
		t.Errorf("Bounds = %v, want %v", shot.Bounds, want)
	}
	checkDesk(t, shot.Image, shot.Bounds)

	ids := []uintptr{0x502, 0x999, 0}
	if big := uint64(1) << 40; uint64(^uintptr(0)) > 0xffffffff {
		ids = append(ids, uintptr(big)) // past an XID, on 64-bit
	}
	for _, id := range ids {
		if _, err := Window(ctx, id, nil); !errors.Is(err, ErrNoWindow) {
			t.Errorf("Window(%#x) = %v", id, err)
		}
	}
}

func TestX11Monitors(t *testing.T) {
	startFakeX(t, nil, nil)
	// The fake server has no RandR: the screen is one monitor.
	ms, err := Monitors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := Monitor{Bounds: image.Rect(0, 0, fakeW, fakeH), Scale: 1, Primary: true}
	if len(ms) != 1 || ms[0] != want {
		t.Errorf("Monitors = %+v", ms)
	}
}

// A capture stuck on the server returns when ctx ends.
func TestX11Cancel(t *testing.T) {
	hold := make(chan struct{})
	f := startFakeX(t, nil, hold)
	defer close(hold)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := Screen(ctx, nil)
		done <- err
	}()
	for f.getImgs.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Screen did not return after cancel")
	}
}

func TestNoSession(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")
	ctx := context.Background()
	if _, err := Screen(ctx, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Screen: %v", err)
	}
	if _, err := Area(ctx, image.Rect(0, 0, 1, 1), nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Area: %v", err)
	}
	if _, err := Window(ctx, 1, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Window: %v", err)
	}
	if _, err := Pick(ctx, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Pick: %v", err)
	}
	if _, err := Monitors(ctx); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Monitors: %v", err)
	}
	if !HasPermission() || !RequestPermission() {
		t.Error("permission false")
	}
	// A display that cannot be reached is ErrUnavailable too.
	t.Setenv("DISPLAY", filepath.Join(t.TempDir(), "nothing"))
	if _, err := Screen(ctx, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Screen on a dead display: %v", err)
	}
}

func TestWaylandUnsupported(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	ctx := context.Background()
	if _, err := Area(ctx, image.Rect(0, 0, 1, 1), nil); !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Area: %v", err)
	}
	if _, err := Window(ctx, 1, nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Window: %v", err)
	}
	if _, err := Monitors(ctx); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Monitors: %v", err)
	}
}

func TestMarkPrimary(t *testing.T) {
	a, b := image.Rect(-100, 0, 0, 100), image.Rect(0, 0, 100, 100)
	for _, tc := range []struct {
		ms   []Monitor
		want int
	}{
		{[]Monitor{{Bounds: a}, {Bounds: b}}, 1},
		{[]Monitor{{Bounds: a}, {Bounds: b.Add(image.Pt(5, 5))}}, 0},
		{[]Monitor{{Bounds: a, Primary: true}, {Bounds: b}}, 0},
		{nil, -1},
	} {
		markPrimary(tc.ms)
		for i, m := range tc.ms {
			if m.Primary != (i == tc.want) {
				t.Errorf("%+v: monitor %d primary %v", tc.ms, i, m.Primary)
			}
		}
	}
}
