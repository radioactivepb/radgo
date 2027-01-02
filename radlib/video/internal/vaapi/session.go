//go:build linux && (amd64 || arm64)

package vaapi

import (
	"errors"
	"fmt"
	"image"
	"math"

	"git.radon.win/radon/radgo/internal/chelper"
)

// config is a profile of the driver that decodes a stream.
type config struct {
	id               uint32
	fourcc, rtFormat uint32
	pixelFormat      bool // vaCreateSurfaces may be told the fourcc
	min, max         image.Point
}

// session is a context of VA-API for a stream, with what its surfaces are made
// of.
type session struct {
	stream
	config  config
	context uint32
	extent  image.Point // of the surfaces
	blank   *surface    // that nothing is decoded to
	keep    bool        // its pictures can stay on the card
	live    int         // how many surfaces there are

	// image is what the pictures are copied to, for the processor to read.
	// Drivers that can't do that let it read the surfaces themselves.
	image  imageInfo
	derive bool
}

// covers reports whether pictures of v can be decoded with s.
func (s *session) covers(v *stream) bool {
	if !v.grows && s.size != v.size || s.size.X < v.size.X || s.size.Y < v.size.Y {
		return false
	}
	return s.profiles == v.profiles && s.bits == v.bits && s.slots >= v.slots
}

// newConfig finds a profile of the driver for v.
func (d *Decoder) newConfig(v *stream) (config, error) {
	c := config{fourcc: fourccNV12, rtFormat: rtFormatYUV420}
	if v.bits > 8 {
		c.fourcc, c.rtFormat = fourccP010, rtFormatYUV42010
	}
	why := fmt.Errorf("%w: no profile of VA-API has this video", ErrUnsupported)
	b := d.b
	for _, profile := range v.profiles {
		if profile == 0 {
			break
		}
		b.Reset()
		ap, a := chelper.Slice[configAttrib](b, 3)
		a[0].Type, a[1].Type, a[2].Type = configRTFormat, configMaxPictureWidth, configMaxPictureHeight
		q := calls{b: b}
		q.call(d.va.GetConfigAttributes, d.display, uint64(profile), entrypointVLD, uint64(ap), uint64(len(a)))
		if err := d.run(0); err != nil {
			return c, err
		}
		if q.err() != nil || a[0].Value&attribNotSupported != 0 || a[0].Value&c.rtFormat == 0 {
			why = fmt.Errorf("%w: the driver doesn't decode this kind of video", ErrUnsupported)
			continue
		}
		c.max = image.Pt(limit(a[1].Value), limit(a[2].Value))
		if !c.fits(v.size) {
			why = c.misfit(v.size)
			continue
		}
		b.Reset()
		ap, a = chelper.Slice[configAttrib](b, 1)
		a[0] = configAttrib{configRTFormat, c.rtFormat}
		ip, id := chelper.New[uint32](b)
		*id = invalidID
		q = calls{b: b}
		q.call(d.va.CreateConfig, d.display, uint64(profile), entrypointVLD, uint64(ap), 1, uint64(ip))
		if err := d.run(0); err != nil {
			return c, err
		}
		if err := q.err(); err != nil || *id == invalidID {
			why = fmt.Errorf("%w: %w", ErrUnsupported, errors.Join(err, errors.New("the driver has no configuration for the video")))
			continue
		}
		c.id = *id
		if err := d.surfaceLimits(&c); err != nil {
			return c, err
		}
		if c.fits(v.size) {
			return c, nil
		}
		why = c.misfit(v.size)
		d.destroy(d.va.DestroyConfig, c.id)
	}
	return c, why
}

// limit is a driver's largest width or height. What is larger than 65535 doesn't
// fit into the fields for it: a VP9 picture of 65536 would be one of 0.
func limit(v uint32) int {
	if v == 0 || v&attribNotSupported != 0 {
		return math.MaxUint16 // it doesn't say
	}
	return int(min(v, math.MaxUint16))
}

func (c *config) fits(size image.Point) bool {
	return size == image.Point{} || size.X <= c.max.X && size.Y <= c.max.Y && size.X >= c.min.X && size.Y >= c.min.Y
}

func (c *config) misfit(size image.Point) error {
	return fmt.Errorf("%w: a picture of %d x %d, the driver decodes from %d x %d to %d x %d", ErrUnsupported, size.X, size.Y, c.min.X, c.min.Y, c.max.X, c.max.Y)
}

// surfaceLimits asks what surfaces there are for c.
func (d *Decoder) surfaceLimits(c *config) error {
	const most = 128
	b := d.b
	b.Reset()
	ap, a := chelper.Slice[surfaceAttrib](b, most)
	np, n := chelper.New[uint32](b)
	*n = most
	q := calls{b: b}
	q.call(d.va.QuerySurfaceAttributes, d.display, uint64(c.id), uint64(ap), uint64(np))
	if err := d.run(0); err != nil {
		return err
	}
	if q.err() != nil {
		return nil // an old driver; it says so when a surface is made
	}
	k, err := chelper.Count(n, most)
	if err != nil {
		return err
	}
	formats, found := 0, false
	for _, x := range a[:k] {
		v := uint32(x.Value.Value)
		switch x.Type {
		case surfacePixelFormat:
			formats++
			found = found || v == c.fourcc && x.Flags&surfaceSettable != 0
		case surfaceMinWidth:
			c.min.X = int(min(v, 1<<16))
		case surfaceMinHeight:
			c.min.Y = int(min(v, 1<<16))
		case surfaceMaxWidth:
			c.max.X = min(c.max.X, limit(v))
		case surfaceMaxHeight:
			c.max.Y = min(c.max.Y, limit(v))
		}
	}
	c.pixelFormat = found
	if formats > 0 && !found {
		return fmt.Errorf("%w: the driver has other surfaces than NV12 and P010", ErrUnsupported)
	}
	return nil
}

// destroy makes a call that gives up one thing. Nobody can do anything about
// its errors.
func (d *Decoder) destroy(f fn, id uint32) {
	if id != invalidID {
		d.b.Reset()
		d.b.Call(f, d.display, uint64(id))
		d.run(0)
	}
}

// newSession makes a session for v in place of the one there is.
func (d *Decoder) newSession(v *stream) error {
	if limit := d.o.MaxPixels; limit > 0 && int64(v.size.X)*int64(v.size.Y) > int64(limit) {
		return fmt.Errorf("%w: %d x %d", ErrTooLarge, v.size.X, v.size.Y)
	}
	// A stream may change its size with every picture. The old session goes
	// first then, or the card would have to hold many.
	if err := d.wait(d.jobs); err != nil {
		return err
	}
	d.endSession()
	c, err := d.newConfig(v)
	if err != nil {
		return err
	}
	s := &session{stream: *v, config: c, context: invalidID, keep: d.canKeep()}
	s.image.ImageId = invalidID
	s.extent = image.Pt((v.size.X+15)&^15, (v.size.Y+15)&^15)
	d.s = s
	defer func() {
		if err != nil {
			d.endSession()
		}
	}()
	// Old drivers want to know the surfaces when the context is made. More
	// come later if frames are kept longer.
	n := v.slots + maxFlying + 1
	made := make([]*surface, 0, n)
	for range n {
		x, e := d.take(s)
		if e != nil {
			err = e
			break
		}
		made = append(made, x)
	}
	if err == nil {
		b := d.b
		b.Reset()
		tp, targets := chelper.Slice[uint32](b, n)
		for i, x := range made {
			targets[i] = x.id
		}
		cp, id := chelper.New[uint32](b)
		*id = invalidID
		q := calls{b: b}
		q.call(d.va.CreateContext, d.display, uint64(c.id), uint64(s.extent.X), uint64(s.extent.Y), progressive, uint64(tp), uint64(n), uint64(cp))
		if err = d.run(0); err == nil {
			err = q.err()
		}
		s.context = *id
	}
	for i, x := range made {
		if i == 0 && err == nil {
			s.blank = x
			continue
		}
		x.release()
	}
	return err
}

// endSession gives up the session. Its surfaces stay for those who still have
// them.
func (d *Decoder) endSession() {
	s := d.s
	if s == nil {
		return
	}
	d.s = nil
	if s.blank != nil {
		s.blank.release()
	}
	d.destroy(d.va.DestroyContext, s.context)
	d.destroy(d.va.DestroyConfig, s.config.id)
	d.bury()
}
