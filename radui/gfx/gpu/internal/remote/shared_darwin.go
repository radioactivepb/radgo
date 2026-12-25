//go:build arm64

package remote

import (
	"errors"
	"fmt"
	"image"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/mach"
)

// opShared is a texture's number, the token of an IOSurface and its size.
const opShared = FirstSystem

// scheduledLimit is how long a window stands still at most when the driver
// is slow to take a frame.
const scheduledLimit = time.Second

// NewShared returns a texture with the memory of an IOSurface, which the
// helper gets to see. It can be copied to and from, not drawn on.
func (d *Device) NewShared(surface uintptr, w, h int) (device.Texture, error) {
	if w <= 0 || h <= 0 || w > d.info.MaxTexture || h > d.info.MaxTexture {
		return nil, fmt.Errorf("remote: a picture of %d x %d", w, h)
	}
	create := objc.Func("IOSurfaceCreateMachPort")
	if create == 0 {
		return nil, errors.New("remote: macOS has no IOSurfaceCreateMachPort")
	}
	right := mach.Right(uint32(ffi.Call(create, surface)))
	if right == 0 {
		return nil, errors.New("remote: an IOSurface without a port")
	}
	defer right.Drop()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return nil, d.err
	}
	t := d.newTexture(device.BGRA8, image.Pt(w, h), false)
	token, err := d.proc.link.pass(right)
	if err != nil {
		return nil, fmt.Errorf("remote: a picture for the helper: %w", err)
	}
	var b Body
	b.U32(t.id)
	b.U64(token)
	b.Int(w, h)
	if _, err := d.callLocked(opShared, b); err != nil {
		return nil, err
	}
	return t, nil
}

// Scheduled waits until the driver has the frame that t stands for. It
// returns [device.ErrBusy] if that takes too long.
func (d *Device) Scheduled(t device.Ticket) error { return d.Taken(t, scheduledLimit) }

// OrderShared is the Order of a System whose card has a method NewShared.
func OrderShared(s *Server, op Op, r *Reader, _ *Body) error {
	id, token, w, h := r.U32(), r.U64(), r.Int(), r.Int()
	d, ok := s.dev.(interface {
		NewShared(surface uintptr, w, h int) (device.Texture, error)
	})
	if op != opShared || !ok {
		return fmt.Errorf("remote: what does %d mean", op)
	}
	right, err := s.link.take(token)
	if err != nil {
		return err
	}
	defer right.Drop()
	surface := ffi.Call(objc.Func("IOSurfaceLookupFromMachPort"), uintptr(right))
	if surface == 0 {
		return errors.New("remote: a port without an IOSurface")
	}
	defer ffi.Call(objc.Func("CFRelease"), surface) // the texture holds it
	t, err := d.NewShared(surface, w, h)
	if err != nil {
		return err
	}
	s.SetTexture(id, t)
	return nil
}
