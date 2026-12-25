//go:build darwin && arm64

package gpu

import (
	"errors"
	"image"
	"slices"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/metal"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/stale"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// openCard opens the Mac's graphics card. Those with Apple silicon have one.
var openCard = func(uint64) (device.Device, error) {
	d, err := metal.Open(metal.Options{})
	if err != nil {
		return nil, err // not a nil *metal.Device
	}
	return d, nil
}

// passing reports whether a card that couldn't be opened because of err may
// open the next time: only if there was no memory for it.
func passing(err error) bool { return errors.Is(err, metal.ErrMemory) }

// away reports whether a passing err is no loss.
func away(err error) bool { return passing(err) }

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

func (d *cocoaDisplay) NewWindow(show func(surface uintptr), o render.WindowOptions) (render.Window, error) {
	return d.newWindow(o, func(card device.Device) (chain, error) {
		return &cocoaChain{card: card.(*metal.Device), show: show, wake: d.wake, later: d.later}, nil
	})
}

// cocoaChain is the pictures that a window is shown from: IOSurfaces, which
// become the contents of the window's layer in turn, as those of the CPU
// renderer do. A CAMetalLayer would hand out pictures of its own, but only
// from another layer, and it blocks when it has none.
type cocoaChain struct {
	card     *metal.Device
	show     func(surface uintptr)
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
	if c.next != nil && c.next.size == size {
		return c.next, nil
	}
	c.next = nil
	var free, oldest *cocoaPicture
	c.pictures = slices.DeleteFunc(c.pictures, func(p *cocoaPicture) bool {
		switch {
		case p.size != size:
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
			return nil, err
		}
		c.pictures = append(c.pictures, p)
		free = p
	}
	c.next, c.full = free, time.Time{}
	return free, nil
}

func (c *cocoaChain) newPicture(size image.Point) (*cocoaPicture, error) {
	s, err := darwin.NewSurface(size.X, size.Y)
	if err != nil {
		return nil, err
	}
	t, err := c.card.NewShared(s.Ref, size.X, size.Y)
	if err != nil {
		s.Release()
		return nil, err
	}
	return &cocoaPicture{Surface: s, texture: t, size: size, stale: stale.Whole(size), shown: c.shows}, nil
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
	c.card.Scheduled(t)
	x := p.(*cocoaPicture)
	c.show(x.Ref)
	c.shows++
	x.shown, x.stale = c.shows, x.stale[:0]
	c.last, c.next = x, nil
	copy(c.frames[:], c.frames[1:])
	c.frames[maxAhead-1] = t
	return nil
}

func (c *cocoaChain) Close() {
	for _, p := range c.pictures {
		p.free()
	}
	c.pictures, c.next, c.last = nil, nil, nil
}
