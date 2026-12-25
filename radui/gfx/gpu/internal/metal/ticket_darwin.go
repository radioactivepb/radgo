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
// too if the card gave this one up, so only the command buffer's status says
// how the frame went.
type ticket struct {
	d     *Device
	value uint64 // of the event

	mu            sync.Mutex
	event, buffer objc.ID // held, 0 when they aren't needed any more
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
	switch t.d.drawStatus(t.buffer) {
	case statusCompleted:
		return true, nil
	case statusError:
		pooled(func() { err = nsError(t.buffer.Send("error"), "the card gave a frame up") })
		return true, err
	}
	return false, nil
}

// failed returns why the card gave the frame up, or nil.
func (t *ticket) failed() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

// Scheduled waits until the driver has taken over the frame that t stands
// for. From then on the screen waits for it before it shows an IOSurface
// that the frame draws on. An error means that the device is lost.
func (d *Device) Scheduled(t device.Ticket) error {
	t.(*ticket).scheduled()
	return d.Err()
}

func (t *ticket) scheduled() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return
	}
	t.waiting++
	t.mu.Unlock()
	pooled(func() { t.buffer.Send("waitUntilScheduled") })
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
		})
		t.event, t.buffer = 0, 0
	}
}
