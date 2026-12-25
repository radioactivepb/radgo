//go:build arm64

package gpu

import (
	"errors"
	"image"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/metal"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// errAway is what opening a card returns when it may open the next time. None
// of its errors count as a loss.
var errCrash, errAway = error(nil), metal.ErrMemory

// remotely has the tests draw through a helper, as windows do.
var remotely = os.Getenv("RADUI_GPU_REMOTE") != ""

// openTest opens the Mac's card, as there is no software driver. What
// Metal's own checks find ends the test program (see package metal).
func openTest(name string, _ func(string)) (device.Device, error) {
	if remotely {
		d, err := remote.Open(remote.Options{Name: name})
		if err != nil {
			return nil, err // not a nil *remote.Device
		}
		return d, nil
	}
	d, err := metal.Open(metal.Options{Name: name})
	if err != nil {
		return nil, err // not a nil *metal.Device
	}
	return d, nil
}

func left(*testing.T) int { return 0 }

// held counts files and the rights to Mach ports, which shared memory and
// pictures are.
func held(t *testing.T) int {
	// Names only: ReadDir looks at each, and one may be closed by then.
	dir, err := os.Open("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	l, err := dir.Readdirnames(-1)
	if err != nil {
		t.Fatal(err)
	}
	if err := objc.Load(); err != nil {
		t.Fatal(err)
	}
	self := ffi.Call(objc.Func("mach_task_self"))
	var names, types uintptr
	var n, m uint32
	if r := ffi.Call(objc.Func("mach_port_names"), self, uintptr(unsafe.Pointer(&names)), uintptr(unsafe.Pointer(&n)),
		uintptr(unsafe.Pointer(&types)), uintptr(unsafe.Pointer(&m))); uint32(r) != 0 {
		t.Fatalf("mach_port_names: %#x", uint32(r))
	}
	for _, p := range []uintptr{names, types} {
		ffi.Call(objc.Func("vm_deallocate"), self, p, uintptr(n)*4)
	}
	return len(l) + int(n)
}

func lose(_ *testing.T, d device.Device) {
	d.(interface{ Lose(error) }).Lose(errors.New("a test took it away"))
}

func TestDisplayOff(t *testing.T) {
	for _, s := range []string{"off", "OFF", "0", "false", "no"} {
		t.Setenv("RADUI_GPU", s)
		d := New(nil).WindowRenderer().Cocoa(func() {})
		for range 2 {
			w, err := d.NewWindow(func(uintptr) { t.Error("shown") }, render.WindowOptions{})
			if w != nil || !errors.Is(err, render.ErrUnsupported) || !strings.Contains(err.Error(), "turned off by RADUI_GPU") {
				t.Errorf("NewWindow = %v, %v", w, err)
			}
		}
		d.Close()
	}
}

// cocoaWindow is a window that a cocoaChain shows, without the window.
type cocoaWindow struct {
	*fixture
	*surface
	chain *cocoaChain
	shown []uintptr // surfaces, by frames
}

func newCocoaWindow(t *testing.T) *cocoaWindow {
	t.Helper()
	if err := darwin.Load(); err != nil {
		t.Skip(err)
	}
	f := newFixture(t, 1)
	f.window(render.WindowOptions{}).Close() // the card is open now
	w := &cocoaWindow{fixture: f}
	s, err := f.d.newWindow(render.WindowOptions{}, func(card device.Device) (chain, error) {
		w.chain = &cocoaChain{
			card: card.(*testCard).Device.(cocoaCard), wake: f.d.wake, later: &later{wake: f.d.wake},
			show: func(s uintptr) { w.shown = append(w.shown, s) },
		}
		return w.chain, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	w.surface = s.(*surface)
	t.Cleanup(w.surface.Close)
	return w
}

// ready waits as a window does until the next frame can begin.
func (w *cocoaWindow) ready(size image.Point) {
	w.t.Helper()
	for end := time.Now().Add(5 * time.Second); ; {
		ok, err := w.Ready(size)
		if err != nil {
			w.t.Fatal(err)
		}
		if ok {
			return
		}
		select {
		case <-w.woken:
		case <-time.After(time.Until(end)):
			w.t.Fatal("not woken")
		}
	}
}

// pixels returns what the surface shown last has once it is drawn.
func (w *cocoaWindow) pixels() *gfx.Surface {
	w.t.Helper()
	if !w.chain.frames[maxAhead-1].Wait(10 * time.Second) {
		w.t.Fatal("the frame isn't drawn")
	}
	p := w.chain.last
	if p.Ref != w.shown[len(w.shown)-1] {
		w.t.Fatal("another surface was shown")
	}
	pix, err := p.Lock()
	if err != nil {
		w.t.Fatal(err)
	}
	defer p.Unlock()
	return gfx.NewSurfaceFrom(slices.Clone(pix), p.W, p.H, p.Stride)
}

// use has the screen take or give back a surface.
func use(t *testing.T, s uintptr, take bool) {
	t.Helper()
	name := "IOSurfaceDecrementUseCount"
	if take {
		name = "IOSurfaceIncrementUseCount"
	}
	f := darwin.Func(name)
	if f == 0 {
		t.Fatal("no " + name)
	}
	ffi.Call(f, s)
}

// Whatever changes from frame to frame, each surface shown has all of it,
// and none that the screen still has is drawn on.
func TestCocoaChain(t *testing.T) {
	w := newCocoaWindow(t)
	r := rand.New(rand.NewPCG(5, 6))
	var held []uintptr
	var want *gfx.Surface
	seen := map[uintptr]bool{}
	for i := range 60 {
		size := image.Pt(130, 90)
		if i >= 40 {
			size = image.Pt(131, 70)
		}
		if i == 40 {
			held, seen = nil, map[uintptr]bool{} // the old size's
		}
		w.ready(size)
		c, err := w.Begin(size, image.Rectangle{Max: size})
		if err != nil {
			t.Fatal(err)
		}
		if want == nil || want.W != size.X {
			want = gfx.NewSurface(size.X, size.Y)
			want.Clear(gfx.RGB(1, 2, 3))
			c.Clear(gfx.RGB(1, 2, 3))
		} else if !c.Kept() {
			t.Fatalf("frame %d begins anew", i)
		}
		damage := draw(r, size, 1+r.IntN(4), c, want)
		if i%40 == 0 {
			damage = nil
		}
		end(t, w.surface, damage, nil)
		s := w.shown[len(w.shown)-1]
		if slices.Contains(held, s) {
			t.Fatalf("frame %d went to a surface that the screen has", i)
		}
		same(t, "frame", w.pixels(), want)
		// The screen shows the last two frames for now.
		use(t, s, true)
		if held = append(held, s); len(held) > 2 {
			use(t, held[0], false)
			held = held[1:]
		}
		if seen[s] = true; len(seen) > maxPictures {
			t.Fatalf("%d surfaces are in use", len(seen))
		}
	}
	if len(w.shown) != 60 {
		t.Errorf("%d frames were shown", len(w.shown))
	}
}

// A screen that keeps all surfaces is waited for, but not for ever.
func TestCocoaChainFull(t *testing.T) {
	w := newCocoaWindow(t)
	size := image.Pt(64, 48)
	frame := func() uintptr {
		t.Helper()
		w.ready(size)
		begin(t, w.surface, size, image.Rectangle{Max: size}).Clear(gfx.RGB(7, 8, 9))
		end(t, w.surface, nil, nil)
		s := w.shown[len(w.shown)-1]
		use(t, s, true)
		return s
	}
	var held []uintptr
	for range maxPictures {
		held = append(held, frame())
	}
	w.pixels() // the card is done
	if ok, err := w.Ready(size); ok || err != nil {
		t.Fatalf("Ready = %v, %v, but the screen has all surfaces", ok, err)
	}
	use(t, held[0], false)
	if s := frame(); s != held[0] {
		t.Error("the surface that was given back isn't used")
	}
	start := time.Now()
	frame()
	if d := time.Since(start); d < tooLong || d > 10*tooLong {
		t.Errorf("a new surface after %v", d)
	}
	if n := len(w.chain.pictures); n != maxPictures {
		t.Errorf("%d pictures", n)
	}
	want := gfx.NewSurface(size.X, size.Y)
	want.Clear(gfx.RGB(7, 8, 9))
	same(t, "the new surface", w.pixels(), want)
}

// asks returns how often the windows ask for a picture in 80 ms in which the
// screen gives none of them back. As in a window.App, a wake has all of them
// ask, and wakes that come meanwhile are one.
func asks(t *testing.T, card *metal.Device, windows int) int {
	woken := make(chan struct{}, 1)
	wake := func() {
		select {
		case woken <- struct{}{}:
		default:
		}
	}
	after := &later{wake: wake}
	size := image.Pt(64, 48)
	var cs []*cocoaChain
	for range windows {
		c := &cocoaChain{card: card, wake: wake, later: after, show: func(uintptr) {}}
		defer c.Close()
		for range maxPictures {
			p, err := c.newPicture(size)
			if err != nil {
				t.Fatal(err)
			}
			use(t, p.Ref, true)
			c.pictures = append(c.pictures, p)
		}
		cs = append(cs, c)
	}
	n := 0
	end := time.After(80 * time.Millisecond)
	for wake(); ; {
		select {
		case <-woken:
			n++
			for _, c := range cs {
				c.full = time.Now() // or a slow machine gets to tooLong, and a new picture
				if p, err := c.Next(size); p != nil || err != nil {
					t.Fatal(p, err)
				}
			}
		case <-end:
			return n
		}
	}
}

// Windows that wait for the screen ask about once a millisecond, however
// many they are.
func TestAskAgain(t *testing.T) {
	if err := darwin.Load(); err != nil {
		t.Fatal(err)
	}
	card, err := metal.Open(metal.Options{})
	if err != nil {
		t.Skip(err)
	}
	defer card.Close()
	one := asks(t, card, 1)
	for _, k := range []int{2, 4, 8} {
		n := asks(t, card, k)
		t.Logf("in 80 ms 1 window asked %d times, %d windows %d times", one, k, n)
		if n > 160 {
			t.Errorf("%d windows ask %d times in 80 ms", k, n)
		}
	}
}
