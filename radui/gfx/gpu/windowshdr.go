//go:build windows

package gpu

import (
	"image"
	"sync"
	"time"

	"git.radon.win/radon/radgo/internal/yuv"
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/stale"
)

// Windows shows pictures with more than white only from swap chains of the
// flip model, and GDI can't draw on a window any more that has had one. So
// while there is HDR video such a chain is on a layer over the window
// (d3d11.Layer). What is below stays as it is until the film ends.

// wideCard is a windowsCard that can show wide pictures. Direct3D 12 isn't.
type wideCard interface {
	// NewWideChain makes what shows pictures of RGBA16F on the surface of a
	// d3d11.Layer, d3d11.WideBuffers of them in turn.
	NewWideChain(surface uintptr, size image.Point, wake func()) (device.WindowChain, error)
}

// windowsHDR is the part of a windowsChain for wide pictures.
type windowsHDR struct {
	clear   bool       // the window is translucent, and would show what is below the layer
	wide    bool       // see wideChain
	short   bool       // wide pictures of this film couldn't be had
	over    *wideOver  // what shows them, or nil
	layered bool       // the window shows that
	light   *lightNews // while there is a film
	white   float32    // what the screen takes for white, as times 80 cd/m²
}

// wideOver is a layer and its chain.
type wideOver struct {
	layer *d3d11.Layer
	chain device.WindowChain
	size  image.Point
	stale [d3d11.WideBuffers]stale.Area // the first is for the next frame
	dirty []image.Rectangle             // what differs from the last one shown
}

// inStep is how long a window waits at most for the picture that comes in
// place of a layer.
const inStep = 100 * time.Millisecond

// current returns the chain that the window is shown from, or nil.
func (c *windowsChain) current() device.WindowChain {
	if c.layered {
		return c.over.chain
	}
	return c.chain
}

func (c *windowsChain) nextWide(size image.Point) (picture, error) {
	if err := c.card.Err(); err != nil {
		return nil, err
	}
	var err error
	if c.over == nil {
		c.over, err = c.newOver(size)
	} else if c.over.size != size {
		err = c.over.resize(size)
	}
	if err != nil {
		if gone := c.card.Err(); gone != nil {
			return nil, gone
		}
		c.short = true  // such as for lack of memory
		return nil, nil // Headroom says so
	}
	return c.over, nil
}

func (c *windowsChain) newOver(size image.Point) (*wideOver, error) {
	l, err := d3d11.NewLayer(win32.HWND(c.hwnd))
	if err != nil {
		return nil, err
	}
	x, err := c.card.(wideCard).NewWideChain(uintptr(l.Surface), size, c.wake)
	if err != nil {
		if x != nil {
			x.Close()
		}
		l.Close()
		return nil, err
	}
	o := &wideOver{layer: l, chain: x, size: size}
	o.forget()
	return o, nil
}

func (o *wideOver) resize(size image.Point) error {
	o.size = image.Point{}
	if err := o.chain.Resize(size); err != nil {
		return err
	}
	o.size = size
	o.forget()
	return nil
}

// forget notes that nobody knows what is in the pictures.
func (o *wideOver) forget() {
	for i := range o.stale {
		o.stale[i] = stale.Whole(o.size)
	}
	o.dirty = append(o.dirty[:0], image.Rectangle{Max: o.size})
}

func (c *windowsChain) copyWide(f *device.Frame, damage []image.Rectangle, parts []device.Part) {
	o, all := c.over, image.Rectangle{Max: c.over.size}
	for _, r := range damage {
		if r = r.Intersect(all); !r.Empty() {
			o.dirty = append(o.dirty, r)
			for i := range o.stale {
				o.stale[i].Add(r, o.size)
			}
		}
	}
	o.stale[0].Copy(f, o.chain.Texture(), parts)
}

func (c *windowsChain) showWide(t device.Ticket) error {
	o := c.over
	c.whole = false // what is below the layer
	if len(o.dirty) == 0 && !o.chain.Missed() {
		return c.card.Err() // nothing has changed
	}
	if err := o.chain.Show(t, o.dirty); err != nil {
		return err
	}
	if o.chain.Missed() {
		o.forget() // which picture comes next, for one
	} else {
		o.dirty = o.dirty[:0]
		o.stale[0] = o.stale[0][:0]
		first := o.stale[0]
		copy(o.stale[:], o.stale[1:])
		o.stale[len(o.stale)-1] = first
	}
	if !c.layered {
		c.layered = true
		return o.layer.Show()
	}
	return nil
}

// endWide takes the layer away, so that the window shows what is below.
func (c *windowsChain) endWide() {
	if o := c.over; o != nil {
		c.over, c.layered = nil, false
		o.layer.Hide()
		o.chain.Close()
		o.layer.Close()
	}
}

// Headroom is for wideChain.
func (c *windowsChain) Headroom() float64 {
	if _, ok := c.card.(wideCard); !ok || c.clear || c.short {
		return 0
	}
	if c.light == nil {
		c.light = newLightNews(win32.HWND(c.hwnd), c.wake)
	}
	l, ok := c.light.last()
	if !ok {
		return 1
	}
	if !l.HDR || l.White <= 0 {
		return 0 // at once: white would be as bright as the film
	}
	c.white = float32(l.White / 80)
	if h := yuv.Headroom(l.Most / l.White); h >= leastHeadroom {
		return h
	}
	return 1
}

func (c *windowsChain) SetWide(wide bool) { c.wide = wide }

// Encoding is for wideChain. Windows takes the numbers of its other windows
// for those of sRGB, with the straight part of its curve.
func (c *windowsChain) Encoding() device.Encoding {
	return device.Encoding{Output: device.LinearSRGB, Curve: device.SRGB, White: c.white}
}

// Rest is for wideChain.
func (c *windowsChain) Rest() {
	c.short = false // the next film may have more luck
	if c.light != nil {
		close(c.light.stop)
		c.light = nil
	}
}

var _ wideChain = (*windowsChain)(nil)

// lightNews asks Windows again and again how bright the window's screen is,
// since it tells nobody when the user changes the brightness of white.
type lightNews struct {
	stop chan struct{}

	mu    sync.Mutex
	known bool
	light d3d11.Light
}

// lightPause is between two questions.
const lightPause = time.Second

// askLight is a variable for the tests.
var askLight = (*d3d11.Screens).Light

func newLightNews(hwnd win32.HWND, wake func()) *lightNews {
	n := &lightNews{stop: make(chan struct{})}
	go func() {
		var s d3d11.Screens
		defer s.Close()
		t := time.NewTicker(lightPause)
		defer t.Stop()
		for {
			l := askLight(&s, hwnd)
			n.mu.Lock()
			news := !n.known || l != n.light
			n.known, n.light = true, l
			n.mu.Unlock()
			if news {
				wake()
			}
			select {
			case <-n.stop:
				return
			case <-t.C:
			}
		}
	}()
	return n
}

func (n *lightNews) last() (d3d11.Light, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.light, n.known
}
