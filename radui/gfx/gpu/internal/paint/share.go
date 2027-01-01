package paint

import (
	"errors"
	"image"
	"slices"
	"time"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Frames of a system's decoder are in memory that the card can read, so they
// needn't be copied. A decoder has a few such pieces of memory and fills them
// by turns: the textures for them are kept, by the memory's number, and a
// frame is retained until the card has drawn with it.

// lentTo is what a frame that was sent off draws with.
type lentTo struct {
	ticket device.Ticket
	frames []*video.Frame
}

// shares reports whether f can probably be drawn from its own memory.
func (p *Painter) shares(f *video.Frame) bool {
	if _, ok := p.dev.(device.Sharer); !ok || vidframe.SharedOf == nil {
		return false
	}
	p.mu.Lock()
	un := p.unshared
	p.mu.Unlock()
	s, ok := vidframe.SharedOf(vidframe.Whole(f))
	return ok && !un && s.Card == p.dev.Info().Card
}

// share returns textures with the memory of f itself, and where the picture
// begins in the luma. It reports false if the frame has to be uploaded.
func (p *Painter) share(c *Canvas, f *video.Frame) (*film, image.Point, bool) {
	d, ok := p.dev.(device.Sharer)
	if !ok || vidframe.SharedOf == nil {
		return nil, image.Point{}, false
	}
	s, ok := vidframe.SharedOf(vidframe.Whole(f))
	// A decoder on another GPU needs an upload. Trying to import
	// its memory would disable sharing for later local frames too.
	if !ok || s.Card != p.dev.Info().Card {
		return nil, image.Point{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	formats := [2]device.Format{device.R8, device.RG8}
	if f.Format.SampleBytes() == 2 {
		formats = [2]device.Format{device.R16, device.RG16}
	}
	x := p.shared[s.ID]
	if x == nil || x.luma.Size() != s.Sizes[0] || x.luma.Format() != formats[0] || x.chroma.Size() != s.Sizes[1] {
		if p.unshared {
			return nil, image.Point{}, false
		}
		ts, err := d.Planes(s, formats)
		if err != nil {
			// It won't do with the next one either.
			p.unshared = !errors.Is(err, device.ErrBusy)
			return nil, image.Point{}, false
		}
		if x != nil {
			p.discard(x)
		}
		x = &film{luma: ts[0], chroma: ts[1]}
		p.shared[s.ID] = x
	}
	if n := vidframe.Of(f); x.number != n {
		d.Refilled([2]device.Texture{x.luma, x.chroma})
		x.number = n
	}
	x.used, x.seen = p.clock, p.now
	if !slices.Contains(c.lent, f) {
		f.Retain()
		c.lent = append(c.lent, f)
	}
	return x, s.At, true
}

// lend notes what c's frame, which t stands for, draws with. After an error
// the card doesn't have it.
func (p *Painter) lend(c *Canvas, t device.Ticket, err error) {
	if len(c.lent) == 0 {
		return
	}
	if err != nil {
		t = nil
	}
	p.mu.Lock()
	p.lent = append(p.lent, lentTo{t, c.lent})
	c.lent = nil
	p.mu.Unlock()
	p.takeBack()
}

// takeBack releases the frames that the card is done with. If there are
// others it comes again, also when nothing else is drawn.
func (p *Painter) takeBack() {
	const again = 50 * time.Millisecond
	var done []*video.Frame
	p.mu.Lock()
	p.lent = slices.DeleteFunc(p.lent, func(l lentTo) bool {
		if l.ticket != nil && !l.ticket.Done() && !p.closed {
			return false
		}
		done = append(done, l.frames...)
		return true
	})
	if len(p.lent) > 0 && p.returning == nil {
		p.returning = time.AfterFunc(again, func() {
			p.mu.Lock()
			p.returning = nil
			p.mu.Unlock()
			p.takeBack()
		})
	}
	p.mu.Unlock()
	for _, f := range done {
		f.Release() // calls the decoder
	}
}

// discard frees x once no open frame can use it.
func (p *Painter) discard(x *film) {
	for _, t := range [2]device.Texture{x.luma, x.chroma} {
		if t != nil {
			p.dead = append(p.dead, spare{texture: t, used: p.clock})
		}
	}
}
