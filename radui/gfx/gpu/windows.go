//go:build windows

package gpu

import (
	"image"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/helper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// openCard opens the card that Windows puts first, which is the one that
// the main screen hangs on unless the user chose another for the app. All
// windows are drawn on it: Windows shows them on the screens of other cards
// as well.
var openCard = func(uint64) (device.Device, error) {
	d, err := openHelped(remote.Options{}, func(why error) (device.Device, error) {
		return helper.Open(remote.Options{}, why)
	})
	if err == nil {
		d3d11.HadCard() // the next one may be opened in the app
	}
	return d, err
}

// passing reports whether a card that couldn't be opened because of err may
// open the next time: Windows was starting its driver again, for example.
// That counts as a loss, unless the card was only away.
func passing(err error) bool {
	if p, ok := remotePassing(err); ok {
		return p
	}
	return d3d11.Passing(err)
}

// away reports whether a passing err is no loss.
func away(err error) bool {
	if a, ok := remoteAway(err); ok {
		return a
	}
	return d3d11.Away(err)
}

func (r *Renderer) setup() {
	all := newCards()
	r.inside.Windows = func(wake func()) render.Display {
		return &windowsDisplay{display{
			cards: all, cacheBytes: r.cacheBytes, wake: wake, show: windowsScreen{}, err: turnedOff(),
		}}
	}
}

type windowsScreen struct{}

func (windowsScreen) Card() (uint64, error) { return 0, nil }
func (windowsScreen) Close()                {}

// windowsDisplay draws the windows of a window.App.
type windowsDisplay struct{ display }

func (d *windowsDisplay) NewWindow(hwnd uintptr, o render.WindowOptions) (render.WindowsWindow, error) {
	var c *windowsChain
	w, err := d.newWindow(o, func(card device.Device) (chain, error) {
		c = &windowsChain{card: card.(windowsCard), hwnd: hwnd, wake: d.wake, gone: make(chan struct{}), windowsHDR: windowsHDR{clear: o.Translucent}}
		return c, nil
	})
	if w == nil || err != nil {
		return nil, err
	}
	return windowsWindow{w, c}, nil
}

// windowsCard is a card that can draw windows: one in a helper, or one whose
// driver runs in the app.
type windowsCard interface {
	device.Device
	// NewChain makes what shows pictures in a window. The function wake is
	// called when Missed changes later than Show returns. A chain that comes
	// with device.ErrBusy is only there to be closed.
	NewChain(hwnd uintptr, size image.Point, wake func()) (device.WindowChain, error)
	// Drawn reports whether a frame is drawn, and calls wake as Ready does.
	Drawn(t device.Ticket, caller any, wake func()) (bool, error)
}

type windowsWindow struct {
	render.Window
	chain *windowsChain
}

func (w windowsWindow) Repaint() (bool, error) {
	c := w.chain
	if c.layered {
		return !c.over.chain.Missed(), nil // Windows keeps the layer
	}
	if c.chain == nil || !c.whole {
		return false, nil
	}
	err := c.chain.Show(nil, nil)
	return err == nil, err
}

func (w windowsWindow) Missed() bool {
	c := w.chain.current()
	return c != nil && c.Missed()
}

func (w windowsWindow) Finish(timeout time.Duration) error {
	c := w.chain.current()
	if c == nil {
		return nil
	}
	return c.Finish(timeout)
}

func (w windowsWindow) Late() bool {
	c := w.chain.current()
	return c != nil && c.Late()
}

func (w windowsWindow) Gone() <-chan struct{} { return w.chain.gone }

// Again is for render.ChangingWindow.
func (w windowsWindow) Again() bool { return w.Window.(render.ChangingWindow).Again() }

// HDR is for render.ChangingWindow.
func (w windowsWindow) HDR() bool { return w.Window.(render.ChangingWindow).HDR() }

var _ render.ChangingWindow = windowsWindow{}

// windowsChain is the picture that a window is shown from. There is only
// one, since Windows copies it. Wide pictures are on a layer over it: see
// windowshdr.go.
type windowsChain struct {
	card   windowsCard
	hwnd   uintptr
	wake   func()
	chain  device.WindowChain // nil until the first frame
	size   image.Point
	whole  bool                    // the picture has the last frame shown
	damage []image.Rectangle       // in which the next one differs
	frames [maxAhead]device.Ticket // the last ones shown, oldest first
	gone   chan struct{}           // closed when chain is gone after Close
	windowsHDR
}

// maxAhead is how many frames of a window the card may be behind. With more
// of them the window would only show later what the user did, and at some
// point Present waits.
const maxAhead = 2

func (c *windowsChain) Next(size image.Point) (picture, error) {
	if t := c.frames[0]; t != nil {
		if ok, err := c.card.Drawn(t, c, c.wake); !ok {
			return nil, err
		}
		c.frames[0] = nil
	}
	if c.wide {
		return c.nextWide(size)
	}
	if c.chain == nil {
		x, err := c.card.NewChain(c.hwnd, size, c.wake)
		c.chain, c.size = x, size // also with ErrBusy
		if err != nil {
			return nil, err
		}
	} else if size != c.size {
		c.whole, c.size = false, image.Point{}
		if err := c.chain.Resize(size); err != nil {
			return nil, err
		}
		c.size = size
	} else if err := c.card.Err(); err != nil {
		return nil, err
	}
	return c.chain, nil
}

// Copy copies what differs from the last frame to the picture.
func (c *windowsChain) Copy(f *device.Frame, p picture, damage []image.Rectangle, parts ...device.Part) {
	if p == c.over {
		c.copyWide(f, damage, parts)
		return
	}
	all := image.Rectangle{Max: c.size}
	c.damage = c.damage[:0]
	for _, r := range damage {
		if r = r.Intersect(all); !r.Empty() {
			c.damage = append(c.damage, r)
		}
	}
	if !c.whole {
		c.damage = append(c.damage[:0], all)
	}
	c.whole = false // until it is shown
	to := c.chain.Texture()
	for _, p := range parts {
		by := p.At.Sub(p.From.Min)
		for _, r := range c.damage {
			if r = r.Intersect(p.From.Add(by)); !r.Empty() {
				f.Copy(to, r.Min, p.Texture, r.Sub(by))
			}
		}
	}
}

func (c *windowsChain) Show(p picture, t device.Ticket) error {
	copy(c.frames[:], c.frames[1:])
	c.frames[maxAhead-1] = t
	if p == c.over {
		return c.showWide(t)
	}
	if len(c.damage) > 0 || c.chain.Missed() { // else nothing has changed
		if err := c.chain.Show(t, c.damage); err != nil {
			return err
		}
	} else if err := c.card.Err(); err != nil {
		return err
	}
	c.whole = true
	if c.over != nil { // the layer still hides the frame
		_ = c.chain.Finish(inStep) // the next frame finds out what is wrong
		c.endWide()
	}
	return nil
}

func (c *windowsChain) Close() {
	c.Rest()
	c.endWide()
	if c.chain == nil {
		close(c.gone)
		return
	}
	c.chain.Close()
	select {
	case <-c.chain.Gone():
		close(c.gone)
	default:
		go func() {
			<-c.chain.Gone()
			close(c.gone)
			c.wake()
		}()
	}
}
