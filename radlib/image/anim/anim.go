// Package anim holds the animation model shared by the animated image
// decoders (image/gifanim, image/apng, image/webp) and a compositor
// that turns a sequence of frames into full canvases.
//
// A decoder returns each frame as it is stored: a rectangle of pixels at an
// offset on the canvas, with a disposal and blend rule. Compositor applies
// those rules in order and yields what a viewer should show at each step.
//
// # Quick start
//
//	a, _, err := apng.Decoder{}.DecodeAll(data) // or gifanim, webp
//	c := anim.NewCompositor(a)
//	for canvas, d, ok := c.Next(); ok; canvas, d, ok = c.Next() {
//		show(canvas, d) // canvas is reused by the next call
//	}
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package anim

import (
	"image"
	"image/color"
	"time"
)

// Dispose says what happens to a frame's rectangle before the next frame
// is drawn.
type Dispose uint8

const (
	// DisposeNone leaves the frame on the canvas.
	DisposeNone Dispose = iota
	// DisposeBackground clears the frame's rectangle to transparent black.
	// Browsers clear to transparent rather than to a format's stored
	// background colour, and so does Compositor.
	DisposeBackground
	// DisposePrevious restores the rectangle to what it was before the
	// frame was drawn.
	DisposePrevious
)

// Blend says how a frame's pixels combine with the canvas.
type Blend uint8

const (
	// BlendOver composites the frame over the canvas ("source over").
	BlendOver Blend = iota
	// BlendSource replaces the canvas pixels in the frame's rectangle.
	BlendSource
)

// Frame is one stored frame of an animation.
type Frame struct {
	// Image holds the frame's pixels. Its Bounds are the frame's rectangle
	// on the canvas, so Bounds().Min is the frame's offset.
	Image *image.NRGBA
	// Duration is how long the frame is shown. Decoders return the stored
	// value; see Compositor for the minimum browsers apply.
	Duration time.Duration
	Dispose  Dispose
	Blend    Blend
}

// Animation is a decoded animated image.
type Animation struct {
	Width, Height int
	// LoopCount is how many times to play the animation; 0 means forever.
	LoopCount int
	// Background is the background colour stored in the file, if the
	// format has one. Compositor does not use it (browsers ignore it).
	Background color.NRGBA
	Frames     []Frame
}

// MinDuration is the smallest frame duration browsers honour: Chrome and
// Firefox show frames stored with a duration of 10ms or less for 100ms.
const MinDuration = 10 * time.Millisecond

// EffectiveDuration returns d as browsers apply it: durations of
// MinDuration or less become 100ms.
func EffectiveDuration(d time.Duration) time.Duration {
	if d <= MinDuration {
		return 100 * time.Millisecond
	}
	return d
}

// Compositor renders an Animation frame by frame onto a canvas.
type Compositor struct {
	a      *Animation
	canvas *image.NRGBA
	saved  *image.NRGBA // canvas before the last frame, for DisposePrevious
	next   int
	prev   *Frame
}

// NewCompositor returns a Compositor positioned before the first frame.
func NewCompositor(a *Animation) *Compositor {
	c := &Compositor{a: a}
	c.Reset()
	return c
}

// Reset rewinds to before the first frame and clears the canvas.
func (c *Compositor) Reset() {
	if c.canvas == nil {
		c.canvas = image.NewNRGBA(image.Rect(0, 0, c.a.Width, c.a.Height))
	} else {
		clear(c.canvas.Pix)
	}
	c.next = 0
	c.prev = nil
}

// Next draws the next frame and returns the canvas, which stays owned by
// the Compositor and changes on the next call (copy it to keep it), and
// the frame's stored duration. It returns ok == false after the last frame.
func (c *Compositor) Next() (canvas *image.NRGBA, d time.Duration, ok bool) {
	if c.next >= len(c.a.Frames) {
		return nil, 0, false
	}
	if p := c.prev; p != nil {
		r := p.Image.Rect.Intersect(c.canvas.Rect)
		switch p.Dispose {
		case DisposeBackground:
			fill(c.canvas, r)
		case DisposePrevious:
			if c.saved != nil {
				copyRect(c.canvas, c.saved, r)
			}
		}
	}
	f := &c.a.Frames[c.next]
	r := f.Image.Rect.Intersect(c.canvas.Rect)
	if f.Dispose == DisposePrevious {
		if c.saved == nil {
			c.saved = image.NewNRGBA(c.canvas.Rect)
		}
		copyRect(c.saved, c.canvas, r)
	}
	if f.Blend == BlendSource {
		copyRect(c.canvas, f.Image, r)
	} else {
		Over(c.canvas, f.Image, r)
	}
	c.prev = f
	c.next++
	return c.canvas, f.Duration, true
}

func fill(dst *image.NRGBA, r image.Rectangle) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i := dst.PixOffset(r.Min.X, y)
		clear(dst.Pix[i : i+4*r.Dx()])
	}
}

func copyRect(dst, src *image.NRGBA, r image.Rectangle) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i := dst.PixOffset(r.Min.X, y)
		j := src.PixOffset(r.Min.X, y)
		copy(dst.Pix[i:i+4*r.Dx()], src.Pix[j:j+4*r.Dx()])
	}
}

// Over composites src over dst inside r, both non-premultiplied, with
// exact rounding. A transparent destination pixel takes the source pixel
// unchanged, so drawing on a cleared canvas is exact.
func Over(dst, src *image.NRGBA, r image.Rectangle) {
	r = r.Intersect(dst.Rect).Intersect(src.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		d := dst.Pix[dst.PixOffset(r.Min.X, y):]
		s := src.Pix[src.PixOffset(r.Min.X, y):]
		for x := 0; x < 4*r.Dx(); x += 4 {
			sa := uint32(s[x+3])
			switch {
			case sa == 255 || d[x+3] == 0:
				copy(d[x:x+4], s[x:x+4])
			case sa == 0:
			default:
				da := uint32(d[x+3])
				// Alpha and colour scaled by 255, rounded once at the end.
				oa := sa*255 + da*(255-sa)
				for k := 0; k < 3; k++ {
					num := uint32(s[x+k])*sa*255 + uint32(d[x+k])*da*(255-sa)
					d[x+k] = uint8((num + oa/2) / oa)
				}
				d[x+3] = uint8((oa + 127) / 255)
			}
		}
	}
}
