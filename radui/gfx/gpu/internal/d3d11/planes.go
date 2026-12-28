//go:build windows

package d3d11

import (
	"errors"
	"fmt"
	"image"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

var idDevice1 = syscall.GUID{Data1: 0xa04bfb29, Data2: 0x08ef, Data3: 0x43d6, Data4: [8]byte{0xa4, 0x9c, 0xa9, 0xbd, 0xbd, 0xcb, 0xe6, 0x86}}

const (
	dev1OpenSharedResource1 = 48
	texture2DGetDesc        = 10

	formatNV12    = 103
	formatP010    = 104
	viewTexture2D = 4 // D3D11_SRV_DIMENSION_TEXTURE2D
)

// shaderViewDesc is D3D11_SHADER_RESOURCE_VIEW_DESC for a texture.
type shaderViewDesc struct {
	Format, Dimension, MostDetailedMip, MipLevels uint32
	_                                             [2]uint32
}

var _ device.Sharer = (*Device)(nil)

// Planes implements [device.Sharer] for a texture of NV12 or P010 that a
// decoder made on the same card. Each plane gets a view of its own.
func (d *Device) Planes(s vidframe.Shared, formats [2]device.Format) (ts [2]device.Texture, err error) {
	d.life.RLock()
	defer d.life.RUnlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return ts, err
	}
	if s.Card != d.info.Card {
		return ts, errors.New("d3d11: the frame is on another card")
	}
	views, want := [2]uint32{formatR8, formatRG8}, uint32(formatNV12)
	switch formats {
	case [2]device.Format{device.R8, device.RG8}:
	case [2]device.Format{device.R16, device.RG16}:
		views, want = [2]uint32{formatR16, formatRG16}, formatP010
	default:
		return ts, errors.New("d3d11: planes of other formats than NV12's and P010's")
	}
	dev, err := d.dev.query(&idDevice1)
	if err != nil {
		return ts, err
	}
	defer dev.release()
	var tex object
	if err := dev.try("OpenSharedResource1", dev1OpenSharedResource1, s.Handle, uintptr(unsafe.Pointer(&idTexture2D)), uintptr(unsafe.Pointer(&tex))); err != nil {
		return ts, d.unshared(err)
	}
	defer tex.release() // the views hold it
	var desc textureDesc
	tex.call(texture2DGetDesc, uintptr(unsafe.Pointer(&desc)))
	luma := image.Pt(int(desc.Width), int(desc.Height))
	if desc.Format != want || desc.ArraySize != 1 || s.Sizes != [2]image.Point{luma, luma.Div(2)} {
		return ts, fmt.Errorf("d3d11: planes of %v in a texture of %v and format %d", s.Sizes, luma, desc.Format)
	}
	var made [2]*texture
	for i := range made {
		made[i] = &texture{d: d, size: s.Sizes[i], format: formats[i]}
		v := shaderViewDesc{Format: views[i], Dimension: viewTexture2D, MipLevels: 1}
		if err := d.dev.try("CreateShaderResourceView", devCreateShaderResourceView, uintptr(tex), uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&made[i].view))); err != nil {
			made[0].release()
			return ts, d.unshared(err)
		}
	}
	return [2]device.Texture{made[0], made[1]}, nil
}

// unshared sorts errors: a driver may refuse a texture without being lost.
func (d *Device) unshared(err error) error {
	if gone := d.dev.try("the graphics card is gone", devGetRemovedReason); gone != nil {
		return d.fail(gone)
	}
	return err
}

// Refilled implements [device.Sharer]. Direct3D sees to it, as the decoder
// gives a frame out only when the card is done with it.
func (d *Device) Refilled([2]device.Texture) {}
