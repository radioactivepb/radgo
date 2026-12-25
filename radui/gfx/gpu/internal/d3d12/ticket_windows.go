//go:build amd64 || arm64

package d3d12

import (
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// ticket is a [device.Ticket]: the number that the device's fence reaches when
// the frame is drawn.
type ticket struct {
	d *Device
	n uint64
}

// passed reports whether the card has drawn frame n. The fence of a card that
// is gone has the largest number of all. The caller holds d.life, or d.mu.
func (d *Device) passed(n uint64) bool {
	if d.done.Load() >= n {
		return true
	}
	now := uint64(d.fence.call(fenceCompleted))
	d.done.Store(now) // or an older one, which is no harm
	return now >= n
}

func (t ticket) Done() bool {
	if t.d.done.Load() >= t.n || t.d.Err() != nil {
		return true
	}
	t.d.life.RLock()
	defer t.d.life.RUnlock()
	return t.d.fence == 0 || t.d.passed(t.n)
}

func (t ticket) Wait(timeout time.Duration) bool {
	if t.Done() {
		return true
	}
	if timeout <= 0 {
		return false
	}
	e, err := win32.CreateEvent(true, false)
	if err != nil {
		return false
	}
	defer closeLater(e)
	t.d.life.RLock()
	set := t.d.fence != 0 && t.d.fence.try("SetEventOnCompletion", fenceSetEvent, uintptr(t.n), uintptr(e)) == nil
	t.d.life.RUnlock()
	if !set {
		return t.Done()
	}
	return wait(timeout, e, t.d.gone) >= 0
}

// closeLater closes an event that a fence was told to set. If it is set by now
// that is over, and otherwise it will be in a minute.
func closeLater(e win32.Handle) {
	if wait(0, e) == 0 {
		win32.CloseHandle(e)
		return
	}
	time.AfterFunc(time.Minute, func() { win32.CloseHandle(e) })
}

// wait waits for one of the events and returns its number, or -1 when the
// time is up.
func wait(timeout time.Duration, events ...win32.Handle) int {
	ms := (max(timeout, 0) + time.Millisecond - 1) / time.Millisecond
	r, _, _ := waitForObjects.Call(uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), 0, uintptr(min(ms, 1<<30)))
	if r < uintptr(len(events)) {
		return int(r)
	}
	return -1
}
