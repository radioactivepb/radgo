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

// opShared is a texture's number, the token of an IOSurface, its format and
// its size.
const opShared = FirstSystem

const opPlanes = FirstSystem + 1

// lendable returns what gives the helper the memory p.
func lendable(p vidframe.Shared) (h handle, done func(), err error) {
	right, err := portOf(p.Handle)
	return right, func() { right.Drop() }, err
}

// lent returns the vidframe.Shared.Handle that a token stands for. The
// textures made of it hold the memory.
func (s *Server) lent(token uint64) (h uintptr, done func(), err error) {
	surface, err := s.surface(token)
	if err != nil {
		return 0, nil, err
	}
	return surface, func() { ffi.Call(objc.Func("CFRelease"), surface) }, nil
}

// scheduledLimit is how long a window stands still at most when the driver
// is slow to take a frame.
const scheduledLimit = time.Second

// NewShared returns a texture with the memory of an IOSurface, which the
// helper gets to see. It can be copied to and from, not drawn on.
func (d *Device) NewShared(f device.Format, surface uintptr, w, h int) (device.Texture, error) {
	if w <= 0 || h <= 0 || w > d.info.MaxTexture || h > d.info.MaxTexture || !d.info.Has(f) {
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
	t := d.newTexture(f, image.Pt(w, h), false)
	token, err := d.pass(right)
	if err != nil {
		return nil, err
	}
	var b Body
	b.U32(t.id)
	b.U64(token)
	b.U32(uint32(f))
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

// Scheduled waits until the driver has the frame that t stands for. It
// returns [device.ErrBusy] if that takes too long.
func (d *Device) Scheduled(t device.Ticket) error { return d.Taken(t, scheduledLimit) }

// OrderShared is the Order of a System whose card has a method NewShared, and
// is a [device.Sharer].
func OrderShared(s *Server, op Op, r *Reader, _ *Body) error {
	if op == opPlanes {
		return s.planes(r)
	}
	id, token, f, w, h := r.U32(), r.U64(), device.Format(r.U32()), r.Int(), r.Int()
	d, ok := s.dev.(interface {
		NewShared(f device.Format, surface uintptr, w, h int) (device.Texture, error)
	})
	if op != opShared || !ok {
		return fmt.Errorf("remote: what does %d mean", op)
	}
	surface, err := s.surface(token)
	if err != nil {
		return err
	}
	defer ffi.Call(objc.Func("CFRelease"), surface) // the texture holds it
	t, err := d.NewShared(f, surface, w, h)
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
