//go:build arm64

package metal

import (
	"errors"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// frame is the device's part of a [device.Frame]. Its streams are memory
// that the card reads, so it is used again only when the card is done.
type frame struct {
	d       *Device
	f       *device.Frame
	taken   bool       // with the caller
	buffers [3]objc.ID // MTLBuffers, the memory of the streams; 0 for none yet
	old     []objc.ID  // what the streams have outgrown
	err     error      // no memory for a stream
	lent    bool       // a stream has memory from Import
	small   int        // uses in a row that needed little of the memory
	ticket  *ticket    // once it is submitted
	sent    time.Time
}

// The numbers of the streams.
const (
	instances = iota
	paints
	texels
)

// With so many frames in line Ready says that the next has to wait. Several
// callers can ask at once and then all get one, so NewFrame waits only when
// there are some more.
const (
	maxFlying = 8
	extra     = 4
)

// maxStream is the most bytes that the instances or paints of a frame have.
const maxStream = 128 << 20

func (f *frame) streams() [3]*device.Stream {
	return [...]*device.Stream{instances: &f.f.Instances, paints: &f.f.Paints, texels: &f.f.Texels}
}

// held returns the bytes of memory that the frame keeps for its next use.
func (f *frame) held() int {
	n := 0
	for _, s := range f.streams() {
		n += s.Cap()
	}
	return n
}

// NewFrame returns an empty frame. If the card is behind it waits for a
// frame to finish, and returns [device.ErrBusy] when that takes too long.
func (d *Device) NewFrame() (*device.Frame, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, err := d.takeFrame()
	if err != nil {
		return nil, err
	}
	return f.f, nil
}

func (d *Device) takeFrame() (*frame, error) {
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
		for i, s := range f.streams() {
			s.Grow = func(n int) []byte { return f.grow(i, n) }
		}
	}
	f.taken = true
	return f, nil
}

// grow is a stream's Grow. The frame is the caller's then.
func (f *frame) grow(i, n int) []byte {
	b, mem := f.d.newBuffer(n)
	if b == 0 {
		f.err = fmt.Errorf("%w for %d bytes of a frame", ErrMemory, n)
		mem = make([]byte, n) // Submit reports it
	}
	if f.buffers[i] != 0 {
		f.old = append(f.old, f.buffers[i]) // the stream has yet to copy from it
	}
	f.buffers[i] = b
	return mem
}

// own returns the device's part of a frame that the caller has.
func (d *Device) own(df *device.Frame) (*frame, error) {
	if f, ok := df.Private.(*frame); ok && f.d == d && f.taken {
		return f, nil
	}
	return nil, errors.New("metal: the frame isn't one from NewFrame, or was submitted or dropped before")
}

// Drop gives a frame back that isn't submitted.
func (d *Device) Drop(df *device.Frame) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if f, err := d.own(df); err == nil {
		f.recycle()
	}
}

// recycle puts the frame back for the next use. The card is done with it.
func (f *frame) recycle() {
	f.taken, f.ticket = false, nil
	if f.d.released {
		pooled(f.release)
		return
	}
	const large, often = 4 << 20, 100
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
	if f.err != nil || f.lent || have > large && f.small > often {
		pooled(f.release)
	} else if len(f.old) > 0 {
		pooled(f.releaseOld)
	}
	// The frame that came back last is used first, so those below it may
	// rest for good. This use counts for them too.
	for _, r := range f.d.free {
		if r.small++; r.small > often && r.held() > large {
			pooled(r.release)
		}
	}
	f.d.free = append(f.d.free, f)
}

// release gives the memory back. What the card still reads stays until it
// is done, since the command buffer holds it.
func (f *frame) release() {
	for i, s := range f.streams() {
		s.Release()
		f.buffers[i].Release()
		f.buffers[i] = 0
	}
	f.releaseOld()
	f.err, f.lent, f.small = nil, false, 0
}

func (f *frame) releaseOld() {
	for _, b := range f.old {
		b.Release()
	}
	f.old = f.old[:0]
}

// Submit sends a frame off.
func (d *Device) Submit(df *device.Frame) (device.Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, err := d.own(df)
	if err != nil {
		return nil, err
	}
	if err := d.submit(f, nil); err != nil {
		return nil, err
	}
	return f.ticket, nil
}

// submit sends f off. end, if not nil, adds to the end of the commands.
// After an error the frame is used up.
func (d *Device) submit(f *frame, end func(*recorder)) error {
	err := d.Err()
	if err == nil {
		err = f.err
	}
	if err == nil {
		err = f.f.Check(d.look, d.known, maxStream)
	}
	if err == nil {
		err = d.prepare(f.f)
	}
	if err == nil {
		pooled(func() { err = d.record(f, end) })
	}
	if err != nil {
		f.recycle()
		return err
	}
	f.taken, f.sent = false, time.Now()
	d.flying = append(d.flying, f)
	return nil
}

// prepare makes the pipelines that Open hasn't made.
func (d *Device) prepare(f *device.Frame) error {
	for _, o := range f.Ops {
		if o.Pass == nil {
			continue
		}
		for i := range o.Pass.Draws {
			w := &o.Pass.Draws[i]
			if _, err := d.pipeline(pipelineKey{w.Shader, w.Blend, o.Pass.Target.Format()}); err != nil {
				return d.fail(err)
			}
		}
	}
	return nil
}

func (d *Device) slow() error { return fmt.Errorf("the card didn't draw a frame in %v", d.lim.frame) }

// collect takes back the frames that are done. An error means that the
// device is lost.
func (d *Device) collect() error {
	if err := d.Err(); err != nil {
		return err
	}
	n := 0
	for n < len(d.flying) && d.flying[n].ticket.Done() {
		if err := d.flying[n].ticket.failed(); err != nil {
			return d.fail(err)
		}
		n++
	}
	if n > 0 {
		d.readTimes(d.flying[n-1].ticket.value)
	}
	for _, f := range d.flying[:n] {
		f.recycle()
	}
	left := copy(d.flying, d.flying[n:])
	clear(d.flying[left:])
	d.flying = d.flying[:left]
	if left == 0 {
		return nil
	}
	switch first := d.flying[0]; {
	case time.Since(first.sent) > d.lim.frame:
		return d.fail(d.slow())
	case time.Since(first.sent) > d.lim.taken && !first.ticket.has():
		return d.fail(fmt.Errorf("the driver didn't take a frame over in %v", d.lim.taken))
	}
	return nil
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

// Idle reports whether the card has drawn all frames. The error says if it
// failed.
func (d *Device) Idle() (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	err := d.collect()
	return len(d.flying) == 0, err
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
