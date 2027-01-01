//go:build windows

package d3d11

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Frames live in Go's memory. Submit copies them to buffers of the card, so
// a frame can be filled again as soon as it was sent off, and what is in
// flight is only its ticket.

// frame is the device's part of a [device.Frame].
type frame struct {
	d     *Device
	f     *device.Frame
	taken bool      // with the caller, not in d.free
	small int       // uses in a row that needed little of the memory
	back  time.Time // when it was last put back
}

// flying is a frame that the card may not have drawn yet.
type flying struct {
	*ticket
	waited time.Duration // see count
}

// With so many frames in line Ready says that the next has to wait. Several
// callers can ask at once and then all get one, so NewFrame waits only when
// there are some more.
const (
	maxFlying = 8
	extra     = 4
)

// limits are how long the device waits before it gives up.
type limits struct {
	slot  time.Duration // for frames in flight to finish
	frame time.Duration // for the card to draw a frame, from its submission
}

var (
	// Windows takes a card away that doesn't answer for two seconds. One
	// that is busy with a game may take a while all the same.
	cardLimits     = limits{slot: 2 * time.Second, frame: 10 * time.Second}
	softwareLimits = limits{slot: 10 * time.Second, frame: 30 * time.Second}
)

// NewFrame returns an empty frame. If the card is behind it waits for a
// frame to finish, and returns [device.ErrBusy] when that takes too long.
func (d *Device) NewFrame() (*device.Frame, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if ok, err := d.await(maxFlying + extra - 1); err != nil {
		return nil, err
	} else if !ok {
		return nil, device.ErrBusy
	}
	var f *frame
	if n := len(d.free) - 1; n >= 0 {
		f, d.free = d.free[n], d.free[:n]
	} else {
		f = &frame{d: d, f: &device.Frame{}}
		f.f.Private = f
	}
	f.taken = true
	return f.f, nil
}

// own returns the device's part of a frame that the caller has.
func (d *Device) own(df *device.Frame) (*frame, error) {
	if f, ok := df.Private.(*frame); ok && f.d == d && f.taken {
		return f, nil
	}
	return nil, errors.New("d3d11: the frame isn't one from NewFrame, or was submitted or dropped before")
}

// Drop gives a frame back that isn't submitted.
func (d *Device) Drop(df *device.Frame) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if f, err := d.own(df); err == nil {
		f.recycle()
	}
}

func (f *frame) streams() [3]*device.Stream {
	return [...]*device.Stream{&f.f.Instances, &f.f.Paints, &f.f.Texels}
}

// held returns the bytes of memory that the frame keeps for its next use.
func (f *frame) held() int {
	n := 0
	for _, s := range f.streams() {
		n += s.Cap()
	}
	return n
}

// shrink gives back the memory of a frame that isn't in use.
func (f *frame) shrink() {
	f.small = 0
	for _, s := range f.streams() {
		s.Release()
	}
}

// A frame that held more than large and needed little of it so often gives
// it back, and so does one that isn't used again for restAfter. A buffer that
// is larger than largeBuffer goes when a frame needs little of it, or then.
const (
	large       = 4 << 20
	often       = 100
	largeBuffer = 1 << 20
	restAfter   = 10 * time.Second
)

// restLater sees to it that memory that nobody uses again is given back:
// after a frame with many pictures an app can come to rest, and then no other
// frames follow that would do it. d.mu is held.
func (d *Device) restLater() {
	if d.resting == nil && !d.released &&
		(slices.ContainsFunc(d.free, func(f *frame) bool { return f.held() > large }) ||
			slices.ContainsFunc(d.streams[:], func(s streamBuffer) bool { return s.size > largeBuffer })) {
		d.resting = time.AfterFunc(d.restIn, d.rest)
	}
}

// rest gives back what wasn't used for a while.
func (d *Device) rest() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.resting = nil
	if d.released || d.Err() != nil {
		return
	}
	for _, f := range d.free {
		if f.held() > large && time.Since(f.back) >= d.restIn {
			f.shrink()
		}
	}
	if time.Since(d.sent) >= d.restIn {
		for i := range d.streams {
			if s := &d.streams[i]; s.size > largeBuffer {
				s.release()
				d.flush = true
			}
		}
		if d.flush {
			d.flush = false
			d.ctx.call(ctxFlush) // else Direct3D keeps them until the next frame
		}
	}
	d.restLater()
}

// recycle puts the frame back for the next use.
func (f *frame) recycle() {
	need, have := 0, f.held()
	for _, s := range f.streams() {
		need += s.Len()
	}
	if need > have/16 {
		f.small = 0
	} else {
		f.small++
	}
	f.f.Reset()
	if have > large && f.small > often {
		f.shrink()
	}
	f.taken = false
	if !f.d.released {
		// The frame that came back last is used first, so those below it may
		// rest for good. This use counts for them too.
		for _, r := range f.d.free {
			if r.small++; r.small > often && r.held() > large {
				r.shrink()
			}
		}
		f.back = time.Now()
		f.d.free = append(f.d.free, f)
		f.d.restLater()
	}
}

// Import has a stream of a frame hold the first n bytes of mem. Submit copies
// them, so nothing of mem is used after it.
func (d *Device) Import(df *device.Frame, stream int, mem []byte, n int) error {
	[...]*device.Stream{&df.Instances, &df.Paints, &df.Texels}[stream].Set(mem, n)
	return nil
}

// Forget is for the memory of Import.
func (d *Device) Forget([]byte) {}

// Submit sends a frame off.
func (d *Device) Submit(df *device.Frame) (device.Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, err := d.own(df)
	if err != nil {
		return nil, err
	}
	defer f.recycle()
	if err := d.Err(); err != nil {
		return nil, err
	}
	if err := d.check(df); err != nil {
		return nil, err
	}
	d.sent = time.Now()
	if err := d.draw(df); err != nil {
		return nil, err
	}
	t, err := d.newTicket() // which flushes
	if err != nil {
		return nil, d.fail(err)
	}
	d.flush = false
	d.report()
	if len(d.flying) == 0 {
		d.looked = time.Now()
	}
	d.flying = append(d.flying, flying{ticket: t})
	return t, d.removed()
}

// collect forgets the frames that are done. An error means that the device
// is lost.
func (d *Device) collect() error {
	if err := d.Err(); err != nil {
		return err
	}
	n := 0
	for n < len(d.flying) && d.flying[n].Done() {
		n++
	}
	left := copy(d.flying, d.flying[n:])
	clear(d.flying[left:])
	d.flying = d.flying[:left]
	if d.count(time.Now()); left > 0 && d.flying[0].waited > d.lim.frame {
		return d.fail(fmt.Errorf("the card didn't draw a frame in %v", d.lim.frame))
	}
	if n == 0 && left == 0 {
		return nil
	}
	d.readTimes()
	return d.removed() // the frames of such a card count as done
}

// longestLook is how much a frame waits at most between two looks. Whoever
// waits for the card looks each second.
const longestLook = 2 * time.Second

// count adds the time since the last look to what the frames have waited.
// Go's clock runs on while Windows sleeps, and the card doesn't, so only so
// much of it counts.
func (d *Device) count(now time.Time) {
	since := min(now.Sub(d.looked), longestLook)
	d.looked = now
	for i := range d.flying {
		d.flying[i].waited += since
	}
}

// Idle reports whether the card has drawn all frames. The error says if it
// failed. It has Direct3D give back the memory of freed textures, which
// otherwise waits for the next frame.
func (d *Device) Idle() (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	err := d.collect()
	if err == nil {
		err = d.removed()
	}
	if err == nil && d.flush {
		d.flush = false
		d.ctx.call(ctxFlush)
	}
	return len(d.flying) == 0, err
}

// await collects frames until at most n are in flight, for as long as the
// slot limit allows, and reports whether it got there. Meanwhile it lets go
// of d.mu, so that others can go on.
func (d *Device) await(n int) (bool, error) {
	end := time.Now().Add(d.lim.slot)
	for {
		if err := d.collect(); err != nil {
			return false, err
		}
		if len(d.flying) <= n {
			return true, nil
		}
		left := time.Until(end)
		if left <= 0 {
			return false, nil
		}
		t := d.flying[0].ticket
		d.mu.Unlock()
		t.Wait(left)
		d.mu.Lock()
	}
}

// Ready reports whether NewFrame would return without waiting for the
// card. If it wouldn't and wake isn't nil, wake is called once from
// another goroutine when it is time to ask again. A later call by the same
// caller, which can be of any comparable type, replaces the function.
func (d *Device) Ready(caller any, wake func()) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return false, err
	}
	if len(d.flying) >= maxFlying {
		if err := d.collect(); err != nil {
			return false, err
		}
	}
	if len(d.flying) < maxFlying {
		return true, nil
	}
	d.notify(d.flying[0].ticket, caller, wake)
	return false, nil
}

// Drawn reports whether the card has drawn the frame that t stands for. If
// it hasn't, wake is called as by Ready.
func (d *Device) Drawn(t device.Ticket, caller any, wake func()) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.collect(); err != nil {
		return false, err
	}
	x := t.(*ticket)
	if x.Done() {
		return true, nil
	}
	d.notify(x, caller, wake)
	return false, nil
}

// waker is one who waits for a frame.
type waker struct {
	t      *ticket
	caller any
}

// notify calls wake when t is done, or after a second: whoever asks again
// then also finds out that a card hangs. d.mu is held.
func (d *Device) notify(t *ticket, caller any, wake func()) {
	if wake == nil {
		return
	}
	k := waker{t, caller}
	_, watched := d.wakers[k]
	d.wakers[k] = wake
	if watched {
		return
	}
	go func() {
		t.Wait(time.Second)
		d.mu.Lock()
		f := d.wakers[k]
		delete(d.wakers, k)
		d.mu.Unlock()
		f()
	}()
}
