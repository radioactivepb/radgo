//go:build windows

package d3d11

import (
	"errors"
	"fmt"
	"image"
	"runtime"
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
	missed bool // the window doesn't have what the buffer has
	dirty  []rect
	params presentParameters
	gone   chan struct{} // closed by Close
}

// NewChain makes what shows frames in a window, which may be another
// process's. The function is not needed here: [Chain.Missed] is always right.
func (d *Device) NewChain(hwnd uintptr, size image.Point, _ func()) (device.WindowChain, error) {
	c, err := d.newChain(win32.HWND(hwnd), size)
	if err != nil {
		return nil, err // not a nil *Chain
	}
	return c, nil
}

func (d *Device) newChain(hwnd win32.HWND, size image.Point) (*Chain, error) {
	d.life.RLock()
	defer d.life.RUnlock()
	// Other windows' frames use the immediate context meanwhile, and most of
	// DXGI may not be used beside it.
	d.mu.Lock()
	defer d.mu.Unlock()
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
	c := &Chain{d: d, size: size, gone: make(chan struct{})}
	err := factory.try("CreateSwapChainForHwnd", factoryCreateSwapChainForHwnd, uintptr(d.dev), uintptr(hwnd),
		uintptr(unsafe.Pointer(&desc)), 0, 0, uintptr(unsafe.Pointer(&c.chain)))
	if err != nil {
		return nil, d.lost(err)
	}
	// Alt+Enter is the app's key, and full screen windows are the window's
	// own matter. DXGI doesn't touch the messages of another process, and
	// this fails there.
	_ = factory.try("MakeWindowAssociation", factoryMakeWindowAssociation, uintptr(hwnd), noWindowChanges|noAltEnter)
	if err = c.buffer(); err != nil {
		c.chain.release() // Close would take d.mu again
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

// Texture returns the buffer.
func (c *Chain) Texture() device.Texture {
	if c.back == nil {
		return nil
	}
	return c.back
}

// Show shows the buffer once the card has drawn what was submitted. Dirty is
// what differs from the last picture, or nothing if that isn't known.
func (c *Chain) Show(_ device.Ticket, dirty []image.Rectangle) error {
	c.dirty = c.dirty[:0]
	all := image.Rectangle{Max: c.size}
	for _, r := range dirty {
		if r = r.Intersect(all); r == all || c.missed {
			c.dirty = c.dirty[:0]
			break
		} else if !r.Empty() {
			c.dirty = append(c.dirty, rect{int32(r.Min.X), int32(r.Min.Y), int32(r.Max.X), int32(r.Max.Y)})
		}
	}
	return c.present()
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
// nobody could see it: the screen is locked or off. The next one shown brings
// all of the picture.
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
	close(c.gone)
}

// Late is false: nobody waits for a driver in the same process but the calls
// of it.
func (c *Chain) Late() bool { return false }

// Gone is closed by Close.
func (c *Chain) Gone() <-chan struct{} { return c.gone }
