//go:build amd64 || arm64

package d3d11

import (
	"errors"
	"image"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// What package d3d12 needs to have its pictures shown: a texture that both
// can use, and fences with which each has the card wait for the other. The
// fences came with version 1703 of Windows 10.

var (
	idDevice5   = syscall.GUID{Data1: 0x8ffde202, Data2: 0xa0e7, Data3: 0x45df, Data4: [8]byte{0x9e, 0x01, 0xe8, 0x37, 0x80, 0x1b, 0x5e, 0xa0}}
	idContext4  = syscall.GUID{Data1: 0x917600da, Data2: 0xf58c, Data3: 0x4c33, Data4: [8]byte{0x98, 0xd8, 0x3e, 0x15, 0xb3, 0x90, 0xfa, 0x24}}
	idFence     = syscall.GUID{Data1: 0xaffde9d1, Data2: 0x1df7, Data3: 0x4bb7, Data4: [8]byte{0x8a, 0x34, 0x0f, 0x46, 0x25, 0x1d, 0xab, 0x80}}
	idResource1 = syscall.GUID{Data1: 0x30961379, Data2: 0x4609, Data3: 0x4a41, Data4: [8]byte{0x99, 0x8e, 0x54, 0xfe, 0x56, 0x7e, 0xe0, 0xc1}}
)

const (
	dev5OpenSharedFence         = 67
	ctxFlush                    = 111
	ctx4Signal                  = 147
	ctx4Wait                    = 148
	resource1CreateSharedHandle = 13

	miscShared   = 0x2
	miscNTHandle = 0x800

	sharedRead  = 0x80000000
	sharedWrite = 1
)

// Fences are two fences of Direct3D 12 on this device.
type Fences struct {
	d            *Device
	ctx          object // ID3D11DeviceContext4
	theirs, ours object
}

// OpenFences opens the fence that the other device raises and the one that
// this device raises for it. The handles stay the caller's.
func (d *Device) OpenFences(theirs, ours win32.Handle) (*Fences, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return nil, err
	}
	dev, err := d.dev.query(&idDevice5)
	if err != nil {
		return nil, err
	}
	defer dev.release()
	f := &Fences{d: d}
	f.ctx, err = d.ctx.query(&idContext4)
	if err == nil {
		err = dev.try("OpenSharedFence", dev5OpenSharedFence, uintptr(theirs), uintptr(unsafe.Pointer(&idFence)), uintptr(unsafe.Pointer(&f.theirs)))
	}
	if err == nil {
		err = dev.try("OpenSharedFence", dev5OpenSharedFence, uintptr(ours), uintptr(unsafe.Pointer(&idFence)), uintptr(unsafe.Pointer(&f.ours)))
	}
	if err != nil {
		f.release()
		return nil, err
	}
	return f, nil
}

// Close lets go of the fences. It must be called before the device is closed.
func (f *Fences) Close() {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	f.release()
}

func (f *Fences) release() {
	for _, x := range []object{f.theirs, f.ours, f.ctx} {
		x.release()
	}
	f.theirs, f.ours, f.ctx = 0, 0, 0
}

// err returns why the fences can't be used, or nil. The device's mu is held.
func (f *Fences) err() error {
	if err := f.d.Err(); err != nil {
		return err
	}
	if f.ctx == 0 {
		return errors.New("d3d11: the fences are closed")
	}
	return nil
}

// Wait has the card do what follows only when the other device's fence has
// reached n.
func (f *Fences) Wait(n uint64) error {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	if err := f.err(); err != nil {
		return err
	}
	if err := f.ctx.try("Wait", ctx4Wait, uintptr(f.theirs), uintptr(n)); err != nil {
		return f.d.fail(err)
	}
	return nil
}

// Signal has the card raise this device's fence to n when it has done
// everything so far. It gets to know of that with the next picture shown, or
// by Flush.
func (f *Fences) Signal(n uint64) error {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	if err := f.err(); err != nil {
		return err
	}
	if err := f.ctx.try("Signal", ctx4Signal, uintptr(f.ours), uintptr(n)); err != nil {
		return f.d.fail(err)
	}
	return nil
}

// Flush sends off what the card has yet to be told.
func (f *Fences) Flush() {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	if f.ctx != 0 {
		f.ctx.call(ctxFlush)
	}
}

// NewShared makes a texture that another device can open by the handle, which
// the caller closes. Here it can only be copied.
func (d *Device) NewShared(size image.Point) (device.Texture, win32.Handle, error) {
	d.life.RLock()
	defer d.life.RUnlock()
	// Most of DXGI may not be used beside the immediate context.
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return nil, 0, err
	}
	t := &texture{d: d, size: size, format: device.BGRA8}
	desc := textureDesc{
		Width: uint32(size.X), Height: uint32(size.Y), MipLevels: 1, ArraySize: 1, Format: formatBGRA8, Samples: 1,
		Bind: bindShader | bindTarget, Misc: miscShared | miscNTHandle,
	}
	var h win32.Handle
	var r object
	err := d.dev.try("CreateTexture2D", devCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&t.image)))
	if err == nil {
		r, err = t.image.query(&idResource1)
	}
	if err == nil {
		err = r.try("CreateSharedHandle", resource1CreateSharedHandle, 0, sharedRead|sharedWrite, 0, uintptr(unsafe.Pointer(&h)))
	}
	r.release()
	if err != nil {
		t.release()
		return nil, 0, d.problem(err)
	}
	return t, h, nil
}
