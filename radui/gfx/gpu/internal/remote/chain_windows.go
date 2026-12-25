package remote

import (
	"errors"
	"image"
	"runtime"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// The orders for windows. The helper's swap chain is on the app's window.
const (
	opChain  = FirstSystem + iota // a new one: its number, the window, the size and the texture's number
	opResize                      // the size, and the new texture's number
	opShow
	opFinish
	opClose
)

// inStep is how long the app waits at most for what it wants to see done
// before it goes on: the first picture of a new size, which the window has
// already, and the end of a chain.
const inStep = 100 * time.Millisecond

// chain is a [device.WindowChain] in the helper.
type chain struct {
	d       *Device
	id      uint32
	hwnd    win32.HWND
	size    image.Point
	texture *texture
	wake    func()
	resized bool // and nothing shown since
	gone    chan struct{}

	// Guarded by d.mu.
	missed       bool
	shows, shown int // sent to the helper, and answered
}

// NewChain makes what shows frames in a window of the app. The function wake
// is called from any goroutine when Missed has changed. The chain that comes
// with [device.ErrBusy] may be made later, and has to be closed.
func (d *Device) NewChain(hwnd uintptr, size image.Point, wake func()) (device.WindowChain, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stuck && d.err == nil {
		return nil, device.ErrBusy
	}
	d.numbers++
	c := &chain{d: d, id: d.numbers, hwnd: win32.HWND(hwnd), size: size, wake: wake, texture: d.newTexture(device.BGRA8, size, false), resized: true, gone: make(chan struct{})}
	var b Body
	b.U32(c.id)
	b.U64(uint64(hwnd))
	b.Int(size.X, size.Y)
	b.U32(c.texture.id)
	_, err := d.callLocked(opChain, b, d.lim.texture)
	if err != nil && !errors.Is(err, device.ErrBusy) {
		return nil, err // not a nil *chain
	}
	return c, err
}

func (c *chain) Texture() device.Texture { return c.texture }

func (c *chain) Resize(size image.Point) error {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if c.d.err != nil || size == c.size {
		return c.d.err
	}
	old := c.texture
	old.freed = true
	c.texture, c.size, c.resized = c.d.newTexture(device.BGRA8, size, false), size, true
	var b Body
	b.U32(c.id)
	b.Int(size.X, size.Y)
	b.U32(c.texture.id)
	c.d.ask(opResize, b, func(_ *Reader, err error) {
		if err != nil {
			c.d.fail(err)
		}
	})
	c.d.forget(old) // the chain itself lets go of it first
	return nil
}

func (c *chain) Show(t device.Ticket, dirty []image.Rectangle) error {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if c.d.err != nil {
		return c.d.err
	}
	var b Body
	b.U32(c.id)
	b.Bool(t != nil)
	b.Int(len(dirty))
	for _, r := range dirty {
		b.Rect(r)
	}
	c.shows++
	n := c.shows
	c.d.ask(opShow, b, c.wasShown)
	if c.resized && !c.d.stuck {
		c.d.await(func() bool { return c.shown >= n }, inStep)
	}
	c.resized = false
	return c.d.err
}

// wasShown gets the answer to Show.
func (c *chain) wasShown(r *Reader, err error) {
	if err != nil {
		c.d.fail(err)
		return
	}
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	c.shown++
	if missed := r.Bool(); missed != c.missed {
		c.missed = missed
		go c.wake()
	}
	c.d.change()
}

func (c *chain) Missed() bool {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	return c.missed
}

func (c *chain) Finish(timeout time.Duration) error {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if c.d.err != nil {
		return c.d.err
	}
	var b Body
	b.U32(c.id, uint32(timeout/time.Millisecond))
	var failed error
	answered := false
	c.d.ask(opFinish, b, func(_ *Reader, err error) {
		c.d.mu.Lock()
		defer c.d.mu.Unlock()
		failed, answered = err, true
		c.d.change()
	})
	ok := c.d.await(func() bool { return answered }, timeout)
	switch {
	case c.d.err != nil:
		return c.d.err
	case !ok:
		return errors.New("remote: the card takes too long")
	}
	return failed
}

// Close waits until the chain is gone, since the app may draw on the window
// next, but not for long: the user may be closing the window because it hangs.
func (c *chain) Close() {
	closed := make(chan struct{})
	c.d.mu.Lock()
	if c.d.err == nil {
		c.texture.freed = true
		var b Body
		b.U32(c.id)
		c.d.ask(opClose, b, func(r *Reader, _ error) {
			if r != nil { // the helper says so. It may never have had the chain
				close(closed)
			}
		})
		c.d.forget(c.texture)
	}
	patience := inStep
	if c.d.stuck {
		patience = 0 // another window has waited already
	}
	c.d.mu.Unlock()
	if c.over(closed, patience) {
		close(c.gone)
		return
	}
	c.d.mu.Lock()
	c.d.stuck = true
	c.d.mu.Unlock()
	go func() {
		free := make(chan struct{})
		go func() {
			touch(c.hwnd)
			close(free)
		}()
		select {
		case <-closed:
		case <-c.d.proc.ended:
		case <-free:
		}
		close(c.gone)
	}()
}

// over reports whether the chain is gone, or is so soon.
func (c *chain) over(closed <-chan struct{}, patience time.Duration) bool {
	t := time.NewTimer(patience)
	defer t.Stop()
	select {
	case <-closed:
	case <-c.d.proc.ended: // and the chain with it
	case <-t.C:
		return false
	}
	return true
}

// touch draws on the window, but changes nothing. It returns when GDI can do
// that: a driver that hangs may keep it waiting for as long as the system
// can't end the helper, but doesn't always.
func touch(hwnd win32.HWND) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc := win32.GetDC(hwnd)
	if dc == 0 {
		return // the window is gone
	}
	win32.BitBlt(dc, 0, 0, 1, 1, dc, 0, 0, win32.SRCCOPY)
	win32.GdiFlush()
	win32.ReleaseDC(hwnd, dc)
}

// Late reports whether the helper has owed something for a while.
func (c *chain) Late() bool {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	return c.d.stuck || c.d.quiet > 0
}

func (c *chain) Gone() <-chan struct{} { return c.gone }

// WindowsCard is a card that can show pictures in windows.
type WindowsCard interface {
	device.Device
	NewChain(hwnd uintptr, size image.Point, wake func()) (device.WindowChain, error)
}

// Chains are the helper's side. Order is System.Order.
type Chains map[uint32]device.WindowChain

func (m Chains) Order(s *Server, op Op, r *Reader, answer *Body) error {
	id := r.U32()
	c := m[id]
	if op == opChain {
		hwnd, size, t := uintptr(r.U64()), r.Point(), r.U32()
		c, err := s.Device().(WindowsCard).NewChain(hwnd, size, func() {})
		if err != nil {
			return err
		}
		m[id] = c
		s.SetTexture(t, c.Texture())
		return nil
	}
	if c == nil {
		return errors.New("remote: no such chain")
	}
	switch op {
	case opResize:
		size, t := r.Point(), r.U32()
		if err := c.Resize(size); err != nil {
			return err
		}
		s.SetTexture(t, c.Texture())
	case opShow:
		var t device.Ticket
		if r.Bool() {
			t = s.Last()
		}
		dirty := make([]image.Rectangle, r.count(16))
		for i := range dirty {
			dirty[i] = r.Rect()
		}
		if err := c.Show(t, dirty); err != nil {
			return err
		}
		answer.Bool(c.Missed())
	case opFinish:
		return c.Finish(time.Duration(r.U32()) * time.Millisecond)
	case opClose:
		c.Close()
		delete(m, id)
	default:
		return errors.New("remote: an unknown order")
	}
	return nil
}
