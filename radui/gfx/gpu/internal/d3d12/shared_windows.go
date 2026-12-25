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

// chain shows pictures in a window, by way of Direct3D 11's chain. It is a
// device.WindowChain.
type chain struct {
	d     *Device
	there device.WindowChain // Direct3D 11's
	size  image.Point
	image *texture // may be larger than the window
}

// NewChain makes what shows pictures in the window, which may be another
// process's. The device must have been opened for it. The function is not
// needed here: Missed is always right.
func (d *Device) NewChain(hwnd uintptr, size image.Point, wake func()) (device.WindowChain, error) {
	if err := d.Err(); err != nil {
		return nil, err
	}
	there, err := d.screen.dev.NewChain(hwnd, size, wake)
	if err != nil {
		return nil, d.lost(err)
	}
	c := &chain{d: d, there: there, size: size}
	if err := c.newImage(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// newImage gets a texture that is large enough, and not much too large. The
// size goes in steps, so that a window whose edge is dragged keeps it for a
// while.
func (c *chain) newImage() error {
	const step = 128
	up := func(n int) int { return min((n+step-1)/step*step, max(n, c.d.info.MaxTexture)) }
	want := image.Pt(up(c.size.X), up(c.size.Y))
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

// Resize gives the picture another size, if it has another one. What was in
// it is gone, but the window keeps what it shows.
func (c *chain) Resize(size image.Point) error {
	if err := c.d.Err(); err != nil {
		return err
	}
	if size == c.size && c.image != nil {
		return nil
	}
	if err := c.there.Resize(size); err != nil {
		return c.d.lost(err)
	}
	c.size = size
	return c.newImage()
}

// Texture returns the picture, to copy a frame to. It can be larger than the
// window; what is outside doesn't show.
func (c *chain) Texture() device.Texture {
	if c.image == nil {
		return nil
	}
	return c.image
}

// Show has Direct3D 11 copy the dirty parts to its buffer when the frame is
// drawn, and show that. Without a ticket it shows the buffer again.
func (c *chain) Show(t device.Ticket, dirty []image.Rectangle) error {
	if err := c.d.Err(); err != nil {
		return err
	}
	if t == nil {
		if err := c.there.Show(nil, nil); err != nil {
			return c.d.lost(err)
		}
		return nil
	}
	s := c.d.screen
	if err := s.fences.Wait(t.(ticket).n); err != nil {
		return c.d.lost(err)
	}
	f, err := s.dev.NewFrame()
	if err != nil {
		return c.d.lost(err)
	}
	all := []image.Rectangle{{Max: c.size}}
	if len(dirty) == 0 {
		dirty = all
	}
	for _, r := range dirty {
		if r = r.Intersect(all[0]); !r.Empty() {
			f.Copy(c.there.Texture(), r.Min, c.image.shared.texture, r)
		}
	}
	t11, err := s.dev.Submit(f)
	if err != nil {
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
	if err := c.there.Show(t11, dirty); err != nil {
		s.fences.Flush() // or the next frame would wait for ever
		return c.d.lost(err)
	}
	return nil
}

func (c *chain) Missed() bool { return c.there.Missed() }

// Finish waits until the card has done everything so far, what was shown
// included, or until the time is up.
func (c *chain) Finish(timeout time.Duration) error {
	if err := c.there.Finish(timeout); err != nil {
		return fmt.Errorf("d3d12: %w", c.d.lost(err))
	}
	return c.d.Err()
}

// Late is false, as Direct3D 11's.
func (c *chain) Late() bool { return c.there.Late() }

// Gone is closed by Close.
func (c *chain) Gone() <-chan struct{} { return c.there.Gone() }

// Close ends the chain. The window keeps what it shows.
func (c *chain) Close() {
	if c.image != nil {
		c.image.Free()
		c.image = nil
	}
	c.there.Close()
}
