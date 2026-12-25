//go:build windows

package d3d11

import (
	"errors"
	"fmt"
	"image"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Chain shows frames in a window. Its methods belong on the window's thread,
// since DXGI may send the window messages.
//
// It is a swap chain of the old kind, which Windows calls bitblt model: the
// system copies its one buffer to the picture of the window that GDI draws
// on too. So the CPU renderer can take over between two frames, for which
// the newer kind (flip model) has no way back: "Flip presentation model swap
// chains cannot be mixed with GDI", and that for as long as the window
// lives. The price is that copy.
type Chain struct {
	d      *Device
	chain  object
	back   *texture // the buffer
	size   image.Point
	whole  bool // the buffer has the last frame shown
	missed bool // but the window doesn't
	flip   bool // it has two buffers, which take turns
	damage []image.Rectangle
	dirty  []rect
	params presentParameters
}

// NewChain makes what shows frames in the window.
func (d *Device) NewChain(hwnd win32.HWND, size image.Point) (*Chain, error) {
	d.life.RLock()
	defer d.life.RUnlock()
	if err := d.Err(); err != nil {
		return nil, err
	}
	var adapter, factory object
	if err := d.dxgi.try("GetAdapter", dxgiGetAdapter, uintptr(unsafe.Pointer(&adapter))); err != nil {
		return nil, d.lost(err)
	}
	defer adapter.release()
	if err := adapter.try("GetParent", dxgiGetParent, uintptr(unsafe.Pointer(&idFactory2)), uintptr(unsafe.Pointer(&factory))); err != nil {
		return nil, d.lost(err)
	}
	defer factory.release()
	desc := swapChainDesc{
		Width: uint32(size.X), Height: uint32(size.Y), Format: formatBGRA8, Samples: 1,
		Usage: usageBackBuffer, Buffers: 1, Effect: swapEffectSequential,
	}
	c := &Chain{d: d, size: size}
	err := factory.try("CreateSwapChainForHwnd", factoryCreateSwapChainForHwnd, uintptr(d.dev), uintptr(hwnd),
		uintptr(unsafe.Pointer(&desc)), 0, 0, uintptr(unsafe.Pointer(&c.chain)))
	if err != nil {
		return nil, d.lost(err)
	}
	// Alt+Enter is the app's key, and full screen windows are the window's
	// own matter.
	err = factory.try("MakeWindowAssociation", factoryMakeWindowAssociation, uintptr(hwnd), noWindowChanges|noAltEnter)
	if err != nil && Trial != nil { // the trial's window can be another process's
		Trial(err)
		err = nil
	}
	if err == nil {
		err = c.buffer()
	}
	if err != nil {
		c.Close()
		return nil, d.lost(err)
	}
	return c, nil
}

// Trial is set by the trial of #509. It gets errors that it goes on after.
var Trial func(error)

var idFactoryMedia = syscall.GUID{Data1: 0x41e7d1f2, Data2: 0xa591, Data3: 0x4f7b, Data4: [8]byte{0xa2, 0xe5, 0xfa, 0x9c, 0x84, 0x3e, 0x1c, 0x12}}

// NewSurfaceChain makes a chain for a composition surface, which another
// process can put into its window with DirectComposition.
func (d *Device) NewSurfaceChain(surface win32.Handle, size image.Point, translucent bool) (*Chain, error) {
	d.life.RLock()
	defer d.life.RUnlock()
	if err := d.Err(); err != nil {
		return nil, err
	}
	var adapter, factory object
	if err := d.dxgi.try("GetAdapter", dxgiGetAdapter, uintptr(unsafe.Pointer(&adapter))); err != nil {
		return nil, d.lost(err)
	}
	defer adapter.release()
	if err := adapter.try("GetParent", dxgiGetParent, uintptr(unsafe.Pointer(&idFactoryMedia)), uintptr(unsafe.Pointer(&factory))); err != nil {
		return nil, d.lost(err)
	}
	defer factory.release()
	const flipSequential, premultiplied, ignore = 3, 1, 3
	desc := swapChainDesc{
		Width: uint32(size.X), Height: uint32(size.Y), Format: formatBGRA8, Samples: 1,
		Usage: usageBackBuffer, Buffers: 2, Effect: flipSequential, Alpha: ignore,
	}
	if translucent {
		desc.Alpha = premultiplied
	}
	c := &Chain{d: d, size: size, flip: true}
	const createForSurface = 3
	err := factory.try("CreateSwapChainForCompositionSurfaceHandle", createForSurface, uintptr(d.dev), uintptr(surface),
		uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&c.chain)))
	if err == nil {
		err = c.buffer()
	}
	if err != nil {
		if c.chain != 0 {
			c.Close()
		}
		return nil, d.lost(err)
	}
	return c, nil
}

// lost returns why the device is lost if err comes from that. Otherwise the
// device goes on.
func (d *Device) lost(err error) error {
	if err := d.Err(); err != nil {
		return err
	}
	if gone := d.removed(); gone != nil {
		return gone
	}
	return fmt.Errorf("d3d11: %w", err)
}

// buffer gets the chain's buffer.
func (c *Chain) buffer() error {
	t := &texture{d: c.d, size: c.size, format: device.BGRA8}
	if err := c.chain.try("GetBuffer", swapGetBuffer, 0, uintptr(unsafe.Pointer(&idTexture2D)), uintptr(unsafe.Pointer(&t.image))); err != nil {
		return err
	}
	c.back = t
	return nil
}

// Resize gives the buffer another size, if it has another one. What was in
// it is gone, but the window keeps what it shows.
func (c *Chain) Resize(size image.Point) error {
	if err := c.d.Err(); err != nil {
		return err
	}
	if size == c.size && c.back != nil {
		return nil
	}
	c.whole = false
	if c.back != nil {
		c.back.Free() // every use of it has to be over
		c.back = nil
	}
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if c.d.released {
		return c.d.Err()
	}
	c.d.ctx.call(ctxClearState)
	if err := c.chain.try("ResizeBuffers", swapResizeBuffers, 0, uintptr(size.X), uintptr(size.Y), 0, 0); err != nil {
		return c.d.lost(err)
	}
	c.size = size
	if err := c.buffer(); err != nil {
		return c.d.lost(err)
	}
	return nil
}

// Size returns the size of the buffer.
func (c *Chain) Size() image.Point { return c.size }

// Copy adds the copies to f that bring the buffer up to date. Damage is what
// differs from the last frame.
func (c *Chain) Copy(f *device.Frame, damage []image.Rectangle, parts ...device.Part) {
	all := image.Rectangle{Max: c.size}
	c.damage = c.damage[:0]
	for _, r := range damage {
		if r = r.Intersect(all); !r.Empty() {
			c.damage = append(c.damage, r)
		}
	}
	if !c.whole {
		c.damage = append(c.damage[:0], all)
	}
	c.whole = false // until it is shown
	for _, p := range parts {
		by := p.At.Sub(p.From.Min)
		for _, r := range c.damage {
			if r = r.Intersect(p.From.Add(by)); !r.Empty() {
				f.Copy(c.back, r.Min, p.Texture, r.Sub(by))
			}
		}
	}
}

// Show shows the buffer, once the card has drawn what was submitted.
func (c *Chain) Show() error {
	c.dirty = c.dirty[:0]
	if !c.missed && (len(c.damage) != 1 || c.damage[0].Size() != c.size) {
		for _, r := range c.damage {
			c.dirty = append(c.dirty, rect{int32(r.Min.X), int32(r.Min.Y), int32(r.Max.X), int32(r.Max.Y)})
		}
		if len(c.dirty) == 0 { // nothing has changed
			c.whole = true
			return c.d.Err()
		}
	}
	if err := c.present(); err != nil {
		return err
	}
	c.whole = !c.flip
	return nil
}

// Repaint shows the last frame again, all of it. It reports false if the
// buffer doesn't have it any more.
func (c *Chain) Repaint() (bool, error) {
	if !c.whole {
		return false, nil
	}
	c.dirty = c.dirty[:0]
	err := c.present()
	return err == nil, err
}

func (c *Chain) present() error {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if err := c.d.Err(); err != nil {
		return err
	}
	// The dirty rects are Go memory that a struct points to.
	var pin runtime.Pinner
	defer pin.Unpin()
	c.params = presentParameters{N: uint32(len(c.dirty))}
	if len(c.dirty) > 0 {
		pin.Pin(&c.dirty[0])
		c.params.Dirty = uintptr(unsafe.Pointer(&c.dirty[0]))
	}
	// Without waiting for the screen: Windows puts the windows together at
	// its own pace, and the window's frames have theirs.
	r := c.chain.call(swapPresent1, 0, 0, uintptr(unsafe.Pointer(&c.params)))
	c.d.report()
	if err := check("Present1", r); err != nil {
		return c.d.lost(err)
	}
	c.missed = uint32(r) == statusOccluded
	return nil
}

// Missed reports whether Windows left out the last frame, which it does while
// nobody could see it: the screen is locked or off. The next one shown, or
// Repaint, brings all of the picture.
func (c *Chain) Missed() bool { return c.missed }

// Finish waits until the card has done everything so far, what was shown
// included, or until the time is up.
func (c *Chain) Finish(timeout time.Duration) error {
	c.d.mu.Lock()
	t, err := c.d.newTicket()
	if err != nil {
		err = c.d.lost(err)
	}
	c.d.mu.Unlock()
	if err != nil {
		return err
	}
	if !t.Wait(timeout) {
		go t.Wait(time.Minute) // it closes the event, which the card still sets
		return errors.New("d3d11: the card takes too long")
	}
	return c.d.Err()
}

// Close ends the chain. The window keeps what it shows.
func (c *Chain) Close() {
	if c.back != nil {
		c.back.Free()
		c.back = nil
	}
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if !c.d.released {
		c.d.ctx.call(ctxClearState)
	}
	c.chain.release()
	c.chain = 0
}
