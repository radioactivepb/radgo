//go:build windows

package d3d11

import (
	"errors"
	"fmt"
	"image"
	"unsafe"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// All cards have these from feature level 11.0 on.
var formats = [device.NumFormats]uint32{
	device.R8: formatR8, device.BGRA8: formatBGRA8, device.RG8: formatRG8, device.R16: formatR16, device.RG16: formatRG16,
	device.RGBA16F: formatRGBA16F,
}

// texture is a [device.Texture].
type texture struct {
	d      *Device
	size   image.Point
	format device.Format

	// Guarded by d.mu. Direct3D keeps what a frame uses until it is drawn,
	// so they can be released at any time. A plane of a decoder's texture has
	// no image, only a view: it can't be copied.
	image, view, target object
	freed               bool
}

func (t *texture) Size() image.Point     { return t.size }
func (t *texture) Format() device.Format { return t.format }

func (t *texture) Free() {
	t.d.mu.Lock()
	defer t.d.mu.Unlock()
	if !t.freed {
		t.freed = true
		t.release()
		t.d.flush = true
	}
}

func (t *texture) release() {
	t.target.release()
	t.view.release()
	t.image.release()
	t.image, t.view, t.target = 0, 0, 0
}

// NewTexture makes a texture.
func (d *Device) NewTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	d.life.RLock()
	defer d.life.RUnlock()
	if err := d.Err(); err != nil {
		return nil, err
	}
	if w <= 0 || h <= 0 || w > d.info.MaxTexture || h > d.info.MaxTexture || int(f) >= len(formats) {
		return nil, fmt.Errorf("d3d11: a texture of %d x %d", w, h)
	}
	bind := uint32(bindShader)
	if target {
		bind |= bindTarget
	}
	t := &texture{d: d, size: image.Pt(w, h), format: f}
	desc := textureDesc{
		Width: uint32(w), Height: uint32(h), MipLevels: 1, ArraySize: 1, Format: formats[f], Samples: 1, Bind: bind,
	}
	err := d.dev.try("CreateTexture2D", devCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&t.image)))
	if err == nil {
		err = d.dev.try("CreateShaderResourceView", devCreateShaderResourceView, uintptr(t.image), 0, uintptr(unsafe.Pointer(&t.view)))
	}
	if err == nil && target {
		err = d.dev.try("CreateRenderTargetView", devCreateRenderTargetView, uintptr(t.image), 0, uintptr(unsafe.Pointer(&t.target)))
	}
	if err != nil {
		t.release()
		return nil, d.problem(err)
	}
	return t, nil
}

func (d *Device) newBuffer(desc bufferDesc) (object, error) {
	var b object
	err := d.dev.try("CreateBuffer", devCreateBuffer, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&b)))
	return b, err
}

// streamBuffer is a buffer on the card that a frame's stream is copied to.
// Each frame overwrites it: the driver gives it new memory while the card
// still reads the old.
type streamBuffer struct {
	buffer object
	view   object // for the paints, which pixel shaders read
	size   int
}

func (s *streamBuffer) release() {
	s.view.release()
	s.buffer.release()
	*s = streamBuffer{}
}

// The streams that become buffers.
const (
	instances = 0
	paints    = 1
)

// fill puts b in the buffer.
func (d *Device) fill(which int, b []byte) error {
	s := &d.streams[which]
	if len(b) > s.size || s.size > largeBuffer && len(b) < s.size/16 {
		s.release()
		desc := bufferDesc{Size: uint32(max(len(b)+len(b)/2+3, 1<<16) &^ 3), Usage: usageDynamic, Bind: bindVertex, CPU: cpuWrite}
		if which == paints {
			desc.Bind, desc.Misc, desc.Stride = bindShader, miscStructured, 4
		}
		x, err := d.newBuffer(desc)
		if err != nil {
			return d.problem(err)
		}
		s.buffer = x
		if which == paints {
			if err := d.dev.try("CreateShaderResourceView", devCreateShaderResourceView, uintptr(x), 0, uintptr(unsafe.Pointer(&s.view))); err != nil {
				s.release()
				return d.problem(err)
			}
		}
		s.size = int(desc.Size)
	}
	if len(b) == 0 {
		return nil
	}
	return d.write(s.buffer, b)
}

// write replaces what is in a dynamic buffer.
func (d *Device) write(buffer object, b []byte) error {
	m := &d.args.mapped
	if err := d.ctx.try("Map", ctxMap, uintptr(buffer), 0, mapDiscard, 0, uintptr(unsafe.Pointer(m))); err != nil {
		return d.problem(err)
	}
	copy(memory(m.Data, len(b)), b)
	d.ctx.call(ctxUnmap, uintptr(buffer), 0)
	return nil
}

// Read copies a part of a texture.
func (d *Device) Read(t device.Texture, r image.Rectangle, pix []byte, stride int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return err
	}
	x, ok := t.(*texture)
	if !ok || x.d != d || x.freed || x.image == 0 {
		return errors.New("d3d11: a read of a texture that is freed, a plane or another device's")
	}
	row := r.Dx() * x.format.Size()
	if r.Empty() || !r.In(image.Rectangle{Max: x.size}) || stride < row || len(pix) < row || (len(pix)-row)/stride < r.Dy()-1 {
		return fmt.Errorf("d3d11: a read of %v into %d bytes with a stride of %d", r, len(pix), stride)
	}
	desc := textureDesc{
		Width: uint32(r.Dx()), Height: uint32(r.Dy()), MipLevels: 1, ArraySize: 1, Format: formats[x.format], Samples: 1,
		Usage: usageStaging, CPU: cpuRead,
	}
	var copied object
	if err := d.dev.try("CreateTexture2D", devCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&copied))); err != nil {
		return d.problem(err)
	}
	defer copied.release()
	d.copyPart(copied, image.Point{}, x.image, r)
	m := &d.args.mapped
	if err := d.ctx.try("Map", ctxMap, uintptr(copied), 0, mapRead, 0, uintptr(unsafe.Pointer(m))); err != nil {
		return d.problem(err)
	}
	from := memory(m.Data, int(m.RowPitch)*(r.Dy()-1)+row)
	for y := range r.Dy() {
		copy(pix[y*stride:][:row], from[y*int(m.RowPitch):])
	}
	d.ctx.call(ctxUnmap, uintptr(copied), 0)
	d.report()
	return d.removed()
}

func (d *Device) copyPart(dst object, at image.Point, src object, r image.Rectangle) {
	b := &d.args.from
	*b = box{Left: uint32(r.Min.X), Top: uint32(r.Min.Y), Right: uint32(r.Max.X), Bottom: uint32(r.Max.Y), Back: 1}
	d.ctx.call(ctxCopySubresourceRegion, uintptr(dst), 0, uintptr(at.X), uintptr(at.Y), 0, uintptr(src), 0, uintptr(unsafe.Pointer(b)))
}
