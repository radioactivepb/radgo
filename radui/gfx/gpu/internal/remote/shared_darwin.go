//go:build arm64

package remote

import (
	"errors"
	"fmt"
	"image"
	"time"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/mach"
)

// opShared is a texture's number, the token of an IOSurface and its size.
const opShared = FirstSystem

// opPlanes is the token of an IOSurface, and for each of two planes a texture's
// number, its format and its size.
const opPlanes = FirstSystem + 1

// scheduledLimit is how long a window stands still at most when the driver
// is slow to take a frame.
const scheduledLimit = time.Second

// NewShared returns a texture with the memory of an IOSurface, which the
// helper gets to see. It can be copied to and from, not drawn on.
func (d *Device) NewShared(surface uintptr, w, h int) (device.Texture, error) {
	if w <= 0 || h <= 0 || w > d.info.MaxTexture || h > d.info.MaxTexture {
		return nil, fmt.Errorf("remote: a picture of %d x %d", w, h)
	}
	right, err := portOf(surface)
	if err != nil {
		return nil, err
	}
	defer right.Drop()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return nil, d.err
	}
	t := d.newTexture(device.BGRA8, image.Pt(w, h), false)
	token, err := d.pass(right)
	if err != nil {
		return nil, err
	}
	var b Body
	b.U32(t.id)
	b.U64(token)
	b.Int(w, h)
	if err := d.callTexture(opShared, b, t); err != nil {
		return nil, err
	}
	return t, nil
}

// portOf returns a port that gives another process an IOSurface.
func portOf(surface uintptr) (mach.Right, error) {
	create := objc.Func("IOSurfaceCreateMachPort")
	if create == 0 {
		return 0, errors.New("remote: macOS has no IOSurfaceCreateMachPort")
	}
	right := mach.Right(uint32(ffi.Call(create, surface)))
	if right == 0 {
		return 0, errors.New("remote: an IOSurface without a port")
	}
	return right, nil
}

// Planes implements [device.Sharer] for an IOSurface.
func (d *Device) Planes(p vidframe.Shared, formats [2]device.Format) (ts [2]device.Texture, err error) {
	for i, s := range p.Sizes {
		if s.X <= 0 || s.Y <= 0 || s.X > d.info.MaxTexture || s.Y > d.info.MaxTexture || !d.info.Has(formats[i]) {
			return ts, fmt.Errorf("remote: a plane of %d x %d", s.X, s.Y)
		}
	}
	right, err := portOf(p.Handle)
	if err != nil {
		return ts, err
	}
	defer right.Drop()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return ts, d.err
	}
	token, err := d.pass(right)
	if err != nil {
		return ts, err
	}
	var b Body
	b.U64(token)
	var made [2]*texture
	for i := range made {
		made[i] = d.newTexture(formats[i], p.Sizes[i], false)
		b.U32(made[i].id, uint32(formats[i]))
		b.Int(p.Sizes[i].X, p.Sizes[i].Y)
	}
	if err := d.callTexture(opPlanes, b, made[:]...); err != nil {
		return ts, err
	}
	return [2]device.Texture{made[0], made[1]}, nil
}

// Refilled implements [device.Sharer]. The system sees to it.
func (d *Device) Refilled([2]device.Texture) {}

// Scheduled waits until the driver has the frame that t stands for. It
// returns [device.ErrBusy] if that takes too long.
func (d *Device) Scheduled(t device.Ticket) error { return d.Taken(t, scheduledLimit) }

// OrderShared is the Order of a System whose card has a method NewShared, and
// is a [device.Sharer].
func OrderShared(s *Server, op Op, r *Reader, _ *Body) error {
	if op == opPlanes {
		return s.planes(r)
	}
	id, token, w, h := r.U32(), r.U64(), r.Int(), r.Int()
	d, ok := s.dev.(interface {
		NewShared(surface uintptr, w, h int) (device.Texture, error)
	})
	if op != opShared || !ok {
		return fmt.Errorf("remote: what does %d mean", op)
	}
	surface, err := s.surface(token)
	if err != nil {
		return err
	}
	defer ffi.Call(objc.Func("CFRelease"), surface) // the texture holds it
	t, err := d.NewShared(surface, w, h)
	if err != nil {
		return err
	}
	s.SetTexture(id, t)
	return nil
}

// surface returns the IOSurface that a token stands for. The caller releases
// it.
func (s *Server) surface(token uint64) (uintptr, error) {
	right, err := s.link.take(token)
	if err != nil {
		return 0, err
	}
	defer right.Drop()
	surface := ffi.Call(objc.Func("IOSurfaceLookupFromMachPort"), uintptr(right))
	if surface == 0 {
		return 0, errors.New("remote: a port without an IOSurface")
	}
	return surface, nil
}

func (s *Server) planes(r *Reader) error {
	token := r.U64()
	var ids [2]uint32
	var formats [2]device.Format
	var sizes [2]image.Point
	for i := range ids {
		ids[i], formats[i], sizes[i] = r.U32(), device.Format(r.U32()), r.Point()
	}
	surface, err := s.surface(token)
	if err != nil {
		return err
	}
	defer ffi.Call(objc.Func("CFRelease"), surface) // the textures hold it
	d, ok := s.dev.(device.Sharer)
	if !ok {
		return errors.New("remote: the card has no planes of others")
	}
	ts, err := d.Planes(vidframe.Shared{Handle: surface, Sizes: sizes}, formats)
	if err != nil {
		return err
	}
	for i, t := range ts {
		s.SetTexture(ids[i], t)
	}
	return nil
}
