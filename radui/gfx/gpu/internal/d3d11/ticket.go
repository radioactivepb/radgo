//go:build windows

package d3d11

import (
	"sync"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// ticket is a [device.Ticket]: an event that the card sets.
type ticket struct {
	d       *Device
	mu      sync.Mutex
	event   win32.Handle // 0 when it isn't needed any more
	done    bool
	lost    bool // with the device, so the card may still set the event
	waiting int  // goroutines that use event
}

// newTicket has the card set an event when it is done with everything so
// far, and sends that off. d.mu is held.
func (d *Device) newTicket() (*ticket, error) {
	if err := d.Err(); err != nil {
		return nil, err
	}
	e, err := win32.CreateEvent(true, false)
	if err != nil {
		return nil, err
	}
	if err := d.dxgi.try("EnqueueSetEvent", dxgiEnqueueSetEvent, uintptr(e)); err != nil {
		win32.CloseHandle(e)
		return nil, err
	}
	return &ticket{d: d, event: e}, nil
}

func (t *ticket) Done() bool { return t.Wait(0) }

func (t *ticket) Wait(timeout time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return true
	}
	t.waiting++
	events := [...]win32.Handle{t.event, t.d.gone}
	t.mu.Unlock()
	ms := (max(timeout, 0) + time.Millisecond - 1) / time.Millisecond
	r, _, _ := waitForObjects.Call(uintptr(len(events)), uintptr(unsafe.Pointer(&events)), 0, uintptr(min(ms, 1<<30)))
	t.mu.Lock()
	t.waiting--
	if r < uintptr(len(events)) {
		t.done, t.lost = true, t.lost || r == 1
	}
	t.tidy()
	return t.done
}

// tidy closes the event when nobody needs it.
func (t *ticket) tidy() {
	if !t.done || t.waiting > 0 || t.event == 0 {
		return
	}
	e := t.event
	t.event = 0
	if t.lost {
		// By then a lost card doesn't touch it any more.
		time.AfterFunc(time.Minute, func() { win32.CloseHandle(e) })
	} else {
		win32.CloseHandle(e)
	}
}
