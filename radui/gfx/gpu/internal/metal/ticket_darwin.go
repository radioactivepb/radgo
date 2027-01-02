//go:build arm64

package metal

import (
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// ticket is a [device.Ticket]. The card raises the device's event to the
// frame's number when it is done, which ends a wait. The next frame does so
// too if the card gave this one up, so only the status of the command buffers
// says how the frame went.
type ticket struct {
	d     *Device
	value uint64 // of the event

	mu            sync.Mutex
	event, buffer objc.ID   // held, 0 when they aren't needed any more
	before        []objc.ID // the frame's command buffers before the last one, held too
	done          bool
	err           error // why the card gave the frame up
	waiting       int   // goroutines that use event and buffer
}

// turn is how long a wait for the event lasts before the command buffer and
// the device are asked.
const turn = 50 * time.Millisecond

// lag is the pause before the status is asked again when the event has come:
// it follows a moment later.
const lag = 50 * time.Microsecond

func (t *ticket) Done() bool { return t.Wait(0) }

func (t *ticket) Wait(timeout time.Duration) bool {
	end := time.Now().Add(timeout)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return true
	}
	t.waiting++
	t.mu.Unlock()
	var done bool
	var err error
	for {
		if done, err = t.look(); done {
			break
		}
		left := time.Until(end)
		if timeout <= 0 || left <= 0 {
			break
		}
		ms := (min(left, turn) + time.Millisecond - 1) / time.Millisecond
		signaled := false
		pooled(func() { signaled = t.event.SendBool("waitUntilSignaledValue:timeoutMS:", t.value, uint64(ms)) })
		if signaled {
			time.Sleep(min(lag, left))
		}
	}
	t.mu.Lock()
	t.waiting--
	if done && !t.done {
		t.done, t.err = true, err
	}
	t.tidy()
	return t.done
}

// look reports whether the frame is done, or the device lost. The error
// says why the card gave the frame up.
func (t *ticket) look() (done bool, err error) {
	if t.d.Err() != nil {
		return true, nil
	}
	done = true
	for i := range len(t.before) + 1 {
		b := t.buffer // whose status says nothing about the others
		if i < len(t.before) {
			b = t.before[i]
		}
		switch t.d.drawStatus(b) {
		case statusCompleted:
		case statusError:
			pooled(func() { err = nsError(b.Send("error"), "the card gave a frame up") })
			return true, err
		default:
			done = false
		}
	}
	return done, nil
}

// failed returns why the card gave the frame up, or nil.
func (t *ticket) failed() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

// Scheduled waits until the driver has taken over the frame that t stands
// for. From then on the screen waits for it before it shows an IOSurface
// that the frame draws on. It returns [device.ErrBusy] if that takes too
// long; any other error means that the device is lost.
func (d *Device) Scheduled(t device.Ticket) error { return d.Taken(t, d.lim.scheduled) }

// Taken is Scheduled with a limit of the caller's. With 0 it has none: that is
// for a process that somebody else ends when the driver hangs.
func (d *Device) Taken(t device.Ticket, timeout time.Duration) error {
	if !t.(*ticket).scheduled(timeout) && d.Err() == nil {
		return device.ErrBusy
	}
	return d.Err()
}

// has reports whether the driver has the frame.
func (t *ticket) has() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.done || t.d.drawStatus(t.buffer) >= statusScheduled
}

// scheduled waits until the driver has the frame, and reports whether it does.
func (t *ticket) scheduled(timeout time.Duration) bool {
	if t.has() {
		return true
	}
	if timeout <= 0 {
		t.schedule()
		return true
	}
	if t.d.stuck.Load() > 0 {
		return false
	}
	// Metal's own wait has no limit, so a driver that hangs keeps the
	// goroutine that does it.
	taken := make(chan struct{})
	late := false // guarded by t.mu
	go func() {
		t.schedule()
		t.mu.Lock()
		defer t.mu.Unlock()
		close(taken)
		if late {
			t.d.stuck.Add(-1)
		}
	}()
	over := time.NewTimer(timeout)
	defer over.Stop()
	select {
	case <-taken:
		return true
	case <-t.d.lost:
		return false
	case <-over.C:
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	select {
	case <-taken:
		return true
	default:
	}
	late = true
	t.d.stuck.Add(1)
	return false
}

// schedule waits for as long as the driver takes.
func (t *ticket) schedule() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return
	}
	t.waiting++
	t.mu.Unlock()
	pooled(func() { t.d.schedule(t.buffer) })
	t.mu.Lock()
	t.waiting--
	t.tidy()
}

// tidy lets go of the objects when nobody needs them.
func (t *ticket) tidy() {
	if t.done && t.waiting == 0 && t.buffer != 0 {
		pooled(func() {
			t.event.Release()
			t.buffer.Release()
			for _, b := range t.before {
				b.Release()
			}
		})
		t.event, t.buffer, t.before = 0, 0, nil
	}
}
