//go:build arm64

package metal

import (
	"errors"
	"fmt"
	"image"
	"unsafe"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// texture is a [device.Texture].
type texture struct {
	d      *Device
	size   image.Point
	format device.Format
	target bool

	// Guarded by d.mu. Command buffers keep what they use, so it can be
	// released at any time.
	image objc.ID // an MTLTexture
	freed bool
}

func (t *texture) Size() image.Point     { return t.size }
func (t *texture) Format() device.Format { return t.format }

func (t *texture) Free() {
	t.d.mu.Lock()
	defer t.d.mu.Unlock()
	if !t.freed {
		t.freed = true
		pooled(t.image.Release)
	}
}

// NewTexture makes a texture.
func (d *Device) NewTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return nil, err
	}
	t, err := d.newTexture(f, w, h, target)
	if err != nil {
		return nil, err // not a nil *texture
	}
	return t, nil
}

func (d *Device) newTexture(f device.Format, w, h int, target bool) (*texture, error) {
	return d.makeTexture(f, w, h, target, func(desc objc.ID) objc.ID {
		desc.Send("setStorageMode:", storagePrivate)
		return d.card.Send("newTextureWithDescriptor:", desc)
	})
}

// NewShared returns a texture with the memory of an IOSurface, whose pixels are
// those of the format. It can be copied to and from, not drawn on.
func (d *Device) NewShared(f device.Format, surface uintptr, w, h int) (device.Texture, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return nil, err
	}
	t, err := d.makeTexture(f, w, h, false, func(desc objc.ID) objc.ID {
		return d.card.Send("newTextureWithDescriptor:iosurface:plane:", desc, surface, 0)
	})
	if err != nil {
		return nil, err // not a nil *texture
	}
	return t, nil
}

// Planes implements [device.Sharer] for an IOSurface.
func (d *Device) Planes(s vidframe.Shared, formats [2]device.Format) (ts [2]device.Texture, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return ts, err
	}
	var made [2]*texture
	for i := range made {
		made[i], err = d.makeTexture(formats[i], s.Sizes[i].X, s.Sizes[i].Y, false, func(desc objc.ID) objc.ID {
			return d.card.Send("newTextureWithDescriptor:iosurface:plane:", desc, s.Handle, i)
		})
		if err != nil {
			if i == 1 {
				pooled(made[0].image.Release)
			}
			return ts, err
		}
	}
	return [2]device.Texture{made[0], made[1]}, nil
}

// Refilled implements [device.Sharer]. The system sees to it.
func (d *Device) Refilled([2]device.Texture) {}

func (d *Device) makeTexture(f device.Format, w, h int, target bool, create func(desc objc.ID) objc.ID) (*texture, error) {
	if w <= 0 || h <= 0 || w > d.info.MaxTexture || h > d.info.MaxTexture || !d.info.Has(f) {
		return nil, fmt.Errorf("metal: a texture of %d x %d", w, h)
	}
	t := &texture{d: d, size: image.Pt(w, h), format: f, target: target}
	pooled(func() {
		desc := objc.Class("MTLTextureDescriptor").Send("texture2DDescriptorWithPixelFormat:width:height:mipmapped:", formats[f], w, h, false)
		usage := usageShaderRead
		if target {
			usage |= usageRenderTarget
		}
		desc.Send("setUsage:", usage)
		t.image = create(desc)
	})
	if t.image == 0 {
		return nil, fmt.Errorf("%w for a texture of %d x %d", ErrMemory, w, h)
	}
	return t, nil
}

// newBuffer returns an MTLBuffer whose memory the card and the app share,
// and that memory. It is zero if there is no memory. It can be called from
// any goroutine.
func (d *Device) newBuffer(n int) (b objc.ID, mem []byte) {
	if n > d.maxBuffer {
		return 0, nil
	}
	pooled(func() {
		if b = d.card.Send("newBufferWithLength:options:", n, 0); b == 0 {
			return
		}
		if p := uintptr(b.Send("contents")); p != 0 {
			mem = unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), p)), n)
		} else {
			b.Release()
			b = 0
		}
	})
	return b, mem
}

// look is for device.Frame.Check. d.mu is held.
func (d *Device) look(t device.Texture) (target bool, err error) {
	if x, ok := t.(*texture); ok && x.d == d && !x.freed {
		return x.target, nil
	}
	return false, errors.New("metal: a texture that is missing, freed or another device's")
}

// Read copies a part of a texture.
func (d *Device) Read(t device.Texture, r image.Rectangle, pix []byte, stride int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return err
	}
	x, ok := t.(*texture)
	if !ok || x.d != d || x.freed {
		return errors.New("metal: a read of a texture that is freed or another device's")
	}
	row := r.Dx() * x.format.Size()
	if r.Empty() || !r.In(image.Rectangle{Max: x.size}) || stride < row || len(pix) < row || (len(pix)-row)/stride < r.Dy()-1 {
		return fmt.Errorf("metal: a read of %v into %d bytes with a stride of %d", r, len(pix), stride)
	}
	buf, mem := d.newBuffer(row * r.Dy())
	if buf == 0 {
		return ErrMemory
	}
	defer buf.Release()
	f, err := d.takeFrame() // lets go of d.mu while it waits
	if err != nil {
		return err
	}
	if x.freed {
		f.recycle()
		return errors.New("metal: the texture was freed")
	}
	if err := d.submit(f, func(rec *recorder) { rec.read(x, r, buf, row) }); err != nil {
		return err
	}
	k := f.ticket
	d.mu.Unlock()
	drawn := k.Wait(d.lim.frame)
	d.mu.Lock()
	if err := d.Err(); err != nil {
		return err
	}
	if !drawn {
		return d.fail(d.slow())
	}
	if err := d.collect(); err != nil { // and see whether it went well
		return err
	}
	for y := range r.Dy() {
		copy(pix[y*stride:][:row], mem[y*row:])
	}
	return nil
}
