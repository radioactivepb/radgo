package paint

import (
	"errors"
	"image"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// A wide canvas has floats for colours (device.RGBA16F). The numbers from 0 to
// 1 mean what they do on any canvas, and everything is drawn with the same
// ones. But HDR video that is drawn on it, and not on a layer, keeps its light:
// what is brighter than white has more than 1, and colours that sRGB lacks have
// something below 0. Layers and what filters make hold bytes, so HDR video
// looks there as it does on a screen without HDR.

// Light says what a wide canvas is for.
type Light struct {
	// Headroom is how much brighter than white the screen can be.
	Headroom float64
	// Curve says how the numbers stand for light.
	Curve device.Curve
}

// Format returns the format of the canvas's texture.
func (c *Canvas) Format() device.Format {
	if c.light != nil {
		return device.RGBA16F
	}
	return device.BGRA8
}

// SetLight makes the canvas a wide one, or, with nil, one of bytes again. If
// that changes, its pixels are gone. After an error it is what it was.
func (c *Canvas) SetLight(l *Light) error {
	if c.f != nil {
		return errors.New("gpu: a canvas can't change while it is drawn on")
	}
	old := c.light
	if c.light = l; (old == nil) == (l == nil) {
		return nil
	}
	c.backdropUsed = false
	c.dropBackdrop()
	err := c.Resize(c.size.X, c.size.Y)
	if err != nil {
		c.light = old
	}
	return err
}

// HasHDR reports whether the frame has drawn HDR video on the canvas itself.
func (c *Canvas) HasHDR() bool { return c.film }

// Encode adds a pass to f that draws the parts r of to, a target of RGBA16F:
// with the pixels that the parts show there, encoded for a screen. The parts
// don't overlap. Whole says that r is all of to.
func Encode(f *device.Frame, to device.Texture, r []image.Rectangle, whole bool, e device.Encoding, parts ...device.Part) {
	load := device.Keep
	if whole {
		load = device.Discard
	}
	p := f.Pass(to, load, [4]float32{})
	for _, x := range parts {
		by := x.At.Sub(x.From.Min)
		first := f.Instances.Len() / device.InstanceSize
		n := 0
		for _, q := range r {
			s := q.Intersect(x.From.Add(by)).Intersect(image.Rectangle{Max: to.Size()})
			if s.Empty() {
				continue
			}
			device.Add(&f.Instances, device.Instance{
				X0: int16(s.Min.X), Y0: int16(s.Min.Y), X1: int16(s.Max.X), Y1: int16(s.Max.Y),
				Paint: device.At(s.Min.X-by.X, s.Min.Y-by.Y),
			})
			n++
		}
		if n > 0 {
			d := device.Draw{Shader: device.Encode, Blend: device.Replace, Clip: image.Rectangle{Max: to.Size()}, Args: e.Args(), First: first, Count: n}
			d.Textures[device.Image] = x.Texture
			p.Draws = append(p.Draws, d)
		}
	}
}
