//go:build darwin && arm64

package gpu

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/internal/yuv"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/metal"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/stale"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// openCard opens the Mac's graphics card. Those with Apple silicon have one.
var openCard = func(uint64) (device.Device, error) {
	return openHelped(remote.Options{}, func(why error) (device.Device, error) {
		d, err := metal.Open(metal.Options{NoHelper: why})
		if err != nil {
			return nil, err // not a nil *metal.Device
		}
		return d, nil
	})
}

// passing reports whether a card that couldn't be opened because of err may
// open the next time: if there was no memory for it, or its driver crashed.
func passing(err error) bool {
	if p, ok := remotePassing(err); ok {
		return p
	}
	return errors.Is(err, metal.ErrMemory)
}

// away reports whether a passing err is no loss.
func away(err error) bool {
	if a, ok := remoteAway(err); ok {
		return a
	}
	return errors.Is(err, metal.ErrMemory)
}

func (r *Renderer) setup() {
	all := newCards()
	r.inside.Cocoa = func(wake func()) render.Display {
		return &cocoaDisplay{
			display: display{
				cards: all, cacheBytes: r.cacheBytes, wake: wake, show: cocoaScreen{}, err: turnedOff(),
			},
			later: &later{wake: wake},
		}
	}
}

type cocoaScreen struct{}

func (cocoaScreen) Card() (uint64, error) { return 0, nil }
func (cocoaScreen) Close()                {}

// cocoaDisplay draws the windows of a window.App.
type cocoaDisplay struct {
	display
	later *later
}

// later wakes an app after askAgain. That has all of its windows ask, so
// there is one timer for them: with one for each the timers would multiply.
type later struct {
	wake func()
	set  atomic.Bool
}

func (l *later) start() {
	if l.set.CompareAndSwap(false, true) {
		time.AfterFunc(askAgain, func() {
			l.set.Store(false) // first, since a window may ask at once
			l.wake()
		})
	}
}

func (d *cocoaDisplay) NewWindow(l render.Layer, o render.WindowOptions) (render.Window, error) {
	return d.newWindow(o, func(card device.Device) (chain, error) {
		return &cocoaChain{card: card.(cocoaCard), layer: l, wake: d.wake, later: d.later}, nil
	})
}

// cocoaCard is a card that can draw on IOSurfaces.
type cocoaCard interface {
	device.Device
	// NewShared returns a texture with the memory of an IOSurface, whose
	// pixels are those of the format.
	NewShared(f device.Format, surface uintptr, w, h int) (device.Texture, error)
	// Scheduled waits until the driver has taken the frame over: from then
	// on the screen waits for it before it shows an IOSurface that the frame
	// draws on. After an error nobody may ever draw it, or, if that is
	// [device.ErrBusy], only later.
	Scheduled(t device.Ticket) error
	// Drawn reports whether the card has drawn the frame. If it hasn't,
	// wake is called as by Ready.
	Drawn(t device.Ticket, caller any, wake func()) (bool, error)
}

var (
	_ cocoaCard = (*remote.Device)(nil)
	_ cocoaCard = (*metal.Device)(nil)
)

// cocoaChain is the pictures that a window is shown from: IOSurfaces, which
// become the contents of the window's layer in turn, as those of the CPU
// renderer do. A CAMetalLayer would hand out pictures of its own, but only
// from another layer, and it blocks when it has none.
type cocoaChain struct {
	card     cocoaCard
	layer    render.Layer
	wide     bool // see wideChain
	bright   bool // the layer wants to show more than white
	short    bool // there was no memory for a wide picture of this film
	wake     func()
	later    *later
	pictures []*cocoaPicture
	next     *cocoaPicture // that Next returned, until it is shown
	last     *cocoaPicture // the one shown last
	shows    int
	full     time.Time               // since when the screen has had all pictures
	frames   [maxAhead]device.Ticket // the last ones shown, oldest first
}

type cocoaPicture struct {
	*darwin.Surface
	texture device.Texture
	size    image.Point
	wide    bool
	stale   stale.Area
	shown   int // the chain's shows then
}

const (
	// maxAhead is how many frames of a window the card may be behind. With
	// more of them the window would only show later what the user did.
	maxAhead = 2
	// The screen has one picture, and one more for a moment.
	maxPictures = 3
	// A picture that wasn't needed for so many frames is freed.
	idleFrames = 120
	// Nothing tells when the screen gives a picture back.
	askAgain = time.Millisecond
	// A screen that is hardly brighter than white isn't worth it.
	leastHeadroom = 1.2
	// A picture that the screen doesn't give back for so long is left to
	// it, and the window gets a new one in its place.
	tooLong = 100 * time.Millisecond
)

func (c *cocoaChain) Next(size image.Point) (picture, error) {
	if t := c.frames[0]; t != nil {
		if ok, err := c.card.Drawn(t, c, c.wake); !ok {
			return nil, err
		}
		c.frames[0] = nil
	}
	if c.next != nil && c.next.size == size && c.next.wide == c.wide {
		return c.next, nil
	}
	c.next = nil
	var free, oldest *cocoaPicture
	c.pictures = slices.DeleteFunc(c.pictures, func(p *cocoaPicture) bool {
		switch {
		case p.size != size || p.wide != c.wide:
			p.free() // the layer and the screen keep it while they show it
			return true
		case p == c.last:
			return false // InUse may not say so yet
		case p.InUse():
			if oldest == nil || p.shown < oldest.shown {
				oldest = p
			}
			return false
		case c.shows-p.shown > idleFrames:
			p.free()
			return true
		}
		if free == nil || p.shown > free.shown {
			free = p // the one with the least to copy
		}
		return false
	})
	if free == nil && len(c.pictures) >= maxPictures {
		if c.full.IsZero() {
			c.full = time.Now()
		}
		if oldest == nil || time.Since(c.full) < tooLong {
			c.later.start()
			return nil, nil
		}
		oldest.free()
		c.pictures = slices.DeleteFunc(c.pictures, func(p *cocoaPicture) bool { return p == oldest })
	}
	if free == nil {
		p, err := c.newPicture(size)
		if err != nil {
			if c.wide { // such as for lack of memory: twice as much as for a usual one
				c.short = true
				return nil, nil // Headroom says so
			}
			return nil, err
		}
		c.pictures = append(c.pictures, p)
		free = p
	}
	c.next, c.full = free, time.Time{}
	return free, nil
}

func (c *cocoaChain) newPicture(size image.Point) (*cocoaPicture, error) {
	create, format := darwin.NewSurface, device.BGRA8
	if c.wide {
		create, format = darwin.NewWideSurface, device.RGBA16F
	}
	s, err := create(size.X, size.Y)
	if err != nil {
		return nil, err
	}
	t, err := c.card.NewShared(format, s.Ref, size.X, size.Y)
	if err != nil {
		s.Release()
		return nil, err
	}
	return &cocoaPicture{Surface: s, texture: t, size: size, wide: c.wide, stale: stale.Whole(size), shown: c.shows}, nil
}

func (p *cocoaPicture) free() {
	p.texture.Free() // the card keeps it for the frames that it hasn't drawn
	p.Release()
}

func (c *cocoaChain) Copy(f *device.Frame, p picture, damage []image.Rectangle, parts ...device.Part) {
	for _, q := range c.pictures {
		for _, r := range damage {
			q.stale.Add(r, q.size)
		}
	}
	x := p.(*cocoaPicture)
	x.stale.Copy(f, x.texture, parts)
}

func (c *cocoaChain) Show(p picture, t device.Ticket) error {
	if err := c.card.Scheduled(t); errors.Is(err, device.ErrBusy) {
		return fmt.Errorf("%w: %w", render.ErrBusy, err)
	} else if err != nil {
		return err // the window keeps what it shows
	}
	x := p.(*cocoaPicture)
	c.layer.Show(x.Ref)
	c.shows++
	x.shown, x.stale = c.shows, x.stale[:0]
	c.last, c.next = x, nil
	copy(c.frames[:], c.frames[1:])
	c.frames[maxAhead-1] = t
	return nil
}

// Headroom is for wideChain. A screen that can be brighter than white mostly
// isn't before something wants that, so the first call says that the layer does.
func (c *cocoaChain) Headroom() float64 {
	if c.short {
		return 0
	}
	now, most := c.layer.Headroom()
	if most == 0 {
		return 0
	}
	if most = yuv.Headroom(most); most < leastHeadroom {
		return 1
	}
	c.setBright(true)
	if now = yuv.Headroom(now); now < leastHeadroom {
		return 1
	}
	return now
}

func (c *cocoaChain) SetWide(wide bool) { c.wide = wide }

// Encoding is for wideChain. The surfaces are marked as having the numbers of
// sRGB that go on beyond white.
func (*cocoaChain) Encoding() device.Encoding { return device.Encoding{} }

func (c *cocoaChain) Rest() {
	c.short = false // the next film may have more luck
	c.setBright(false)
}

func (c *cocoaChain) setBright(on bool) {
	if c.bright != on {
		c.bright = on
		c.layer.SetBright(on)
	}
}

func (c *cocoaChain) Close() {
	c.setBright(false)
	for _, p := range c.pictures {
		p.free()
	}
	c.pictures, c.next, c.last = nil, nil, nil
}
