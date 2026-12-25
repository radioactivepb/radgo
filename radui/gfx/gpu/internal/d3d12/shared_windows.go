//go:build amd64 || arm64

package d3d12

import (
	"fmt"
	"image"
	"sync"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// screen is Direct3D 11 on the same card, which shows the pictures.
type screen struct {
	dev    *d3d11.Device
	fences *d3d11.Fences
	// back is the fence that Direct3D 11 raises when it has read a picture.
	back object

	mu   sync.Mutex
	last uint64 // number that back was told to reach
}

// openScreen opens Direct3D 11 on the card, before anything is drawn.
func (d *Device) openScreen(adapter object, log func(string)) error {
	s := &screen{}
	d.screen = s
	var err error
	if s.dev, err = d3d11.Open(d3d11.Options{Adapter: uintptr(adapter), Log: log}); err != nil {
		return err
	}
	if s.back, err = d.newFence(fenceFlagShared); err != nil {
		return err
	}
	var handles [2]win32.Handle
	defer func() {
		for _, h := range handles {
			if h != 0 {
				win32.CloseHandle(h)
			}
		}
	}()
	for i, x := range []object{d.fence, s.back} {
		const everything = 0x10000000 // GENERIC_ALL
		if err := d.dev.try("CreateSharedHandle", devCreateSharedHandle, uintptr(x), 0, everything, 0, uintptr(unsafe.Pointer(&handles[i]))); err != nil {
			return err
		}
	}
	s.fences, err = s.dev.OpenFences(handles[0], handles[1])
	return err
}

func (s *screen) close() {
	if s.fences != nil {
		s.fences.Close()
	}
	if s.dev != nil {
		s.dev.Close()
	}
	s.back.release()
}

// shared is a texture's part for Direct3D 11.
type shared struct {
	texture device.Texture // there
	read    uint64         // number of the back fence from which on it can be written again; guarded by the Device's mu
}

// newShared makes a texture that Direct3D 11 can copy from.
func (d *Device) newShared(size image.Point) (*texture, error) {
	there, h, err := d.screen.dev.NewShared(size)
	if err != nil {
		return nil, d.lost(err)
	}
	defer win32.CloseHandle(h)
	d.life.RLock()
	defer d.life.RUnlock()
	if err := d.Err(); err != nil {
		there.Free()
		return nil, err
	}
	t := &texture{d: d, size: size, format: device.BGRA8, state: stateCommon, shared: &shared{texture: there}}
	if err := d.dev.try("OpenSharedHandle", devOpenSharedHandle, uintptr(h), uintptr(unsafe.Pointer(&idResource)), uintptr(unsafe.Pointer(&t.image))); err != nil {
		there.Free()
		return nil, d.problem(err)
	}
	d.mem.Lock()
	d.live[t] = struct{}{}
	d.mem.Unlock()
	return t, nil
}

// lost returns why the device is lost if err comes from Direct3D 11 and that
// has lost the card. Otherwise the device goes on.
func (d *Device) lost(err error) error {
	if gone := d.screen.dev.Err(); gone != nil {
		return d.fail(gone)
	}
	return err
}

// Chain shows pictures in a window, by way of Direct3D 11's chain. Its
// methods belong on the window's thread. It is a device.WindowChain.
type Chain struct {
	d     *Device
	chain *d3d11.Chain
	image *texture // may be larger than the window
}

// NewChain makes what shows pictures in the window. The device must have been
// opened for it.
func (d *Device) NewChain(hwnd win32.HWND, size image.Point) (*Chain, error) {
	if err := d.Err(); err != nil {
		return nil, err
	}
	chain, err := d.screen.dev.NewChain(hwnd, size)
	if err != nil {
		return nil, d.lost(err)
	}
	c := &Chain{d: d, chain: chain}
	if err := c.newImage(size); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// newImage gets a texture that is large enough, and not much too large. The
// size goes in steps, so that a window whose edge is dragged keeps it for a
// while.
func (c *Chain) newImage(size image.Point) error {
	const step = 128
	up := func(n int) int { return min((n+step-1)/step*step, max(n, c.d.info.MaxTexture)) }
	want := image.Pt(up(size.X), up(size.Y))
	if c.image != nil {
		if c.image.size == want {
			return nil
		}
		c.image.Free()
		c.image = nil
	}
	t, err := c.d.newShared(want)
	if err != nil {
		return err
	}
	c.image = t
	return nil
}

// Size returns the size of the window's picture.
func (c *Chain) Size() image.Point { return c.chain.Size() }

// Resize gives the picture another size, if it has another one. What was in
// it is gone, but the window keeps what it shows.
func (c *Chain) Resize(size image.Point) error {
	if err := c.d.Err(); err != nil {
		return err
	}
	if size == c.chain.Size() && c.image != nil {
		return nil
	}
	if err := c.chain.Resize(size); err != nil {
		return c.d.lost(err)
	}
	return c.newImage(size)
}

// Texture returns the picture, to copy a frame to. It can be larger than the
// window; what is outside doesn't show.
func (c *Chain) Texture() device.Texture { return c.image }

// Show shows the picture once the frame is drawn that t stands for. Only the
// parts in dirty have changed, if there are any. Without a ticket it shows the
// last one again.
func (c *Chain) Show(t device.Ticket, dirty []image.Rectangle) error {
	if err := c.d.Err(); err != nil {
		return err
	}
	if t == nil {
		if ok, err := c.chain.Repaint(); err != nil {
			return c.d.lost(err)
		} else if ok {
			return nil
		}
	}
	all := image.Rectangle{Max: c.chain.Size()}
	if len(dirty) == 0 {
		dirty = []image.Rectangle{all}
	}
	s := c.d.screen
	if t != nil {
		if err := s.fences.Wait(t.(ticket).n); err != nil {
			return c.d.lost(err)
		}
	}
	f, err := s.dev.NewFrame()
	if err != nil {
		return c.d.lost(err)
	}
	c.chain.Copy(f, dirty, device.Part{Texture: c.image.shared.texture, From: all})
	if _, err := s.dev.Submit(f); err != nil {
		return c.d.lost(err)
	}
	s.mu.Lock()
	s.last++
	n := s.last
	err = s.fences.Signal(n)
	s.mu.Unlock()
	if err != nil {
		return c.d.lost(err)
	}
	c.d.mu.Lock()
	c.image.shared.read = n
	c.d.mu.Unlock()
	if err := c.chain.Show(); err != nil {
		s.fences.Flush() // or the next frame would wait for ever
		return c.d.lost(err)
	}
	return nil
}

// Missed reports whether Windows left out the last picture, as d3d11's Chain
// does.
func (c *Chain) Missed() bool { return c.chain.Missed() }

// Finish waits until the card has done everything so far, what was shown
// included, or until the time is up.
func (c *Chain) Finish(timeout time.Duration) error {
	if err := c.chain.Finish(timeout); err != nil {
		return fmt.Errorf("d3d12: %w", c.d.lost(err))
	}
	return c.d.Err()
}

// Close ends the chain. The window keeps what it shows.
func (c *Chain) Close() {
	if c.image != nil {
		c.image.Free()
		c.image = nil
	}
	c.chain.Close()
}
