//go:build linux && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"slices"
	"time"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// frame is the device's part of a [device.Frame]. Frames are used again
// and again, so that a running app makes no new objects.
type frame struct {
	d      *Device
	f      *device.Frame
	state  state
	b      *chelper.Batch
	blocks [3]*chelper.Block // memory of the frame's streams
	old    []*chelper.Block  // what the streams have outgrown
	err    error             // no memory for a stream

	staging              buffer // what the card reads
	cb, fence, semaphore uint64

	timed    []*program // that write how long they take
	textures []*texture // that the frame uses, each once
	small    int        // uses in a row that needed little of the memory
	serial   uint64
	ticket   *ticket
	sent     time.Time
	back     time.Time // when it was last put back
}

type state uint8

const (
	resting state = iota // in d.free
	filling              // with the caller
	flying               // submitted
)

// With so many frames in line Ready says that the next has to wait. Several
// callers can ask at once and then all get one, so NewFrame waits only when
// there are some more.
const (
	maxFlying = 8
	extra     = 4
)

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
	if err := d.Err(); err != nil {
		return nil, err
	}
	if ok, err := d.await(maxFlying + extra - 1); err != nil {
		return nil, err
	} else if !ok {
		return nil, device.ErrBusy
	}
	if len(d.free) == 0 {
		err := d.retry(func() error {
			f, err := d.newFrame()
			if err != nil {
				return d.problem(err)
			}
			d.free = append(d.free, f)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	n := len(d.free) - 1
	f := d.free[n]
	d.free = d.free[:n]
	f.state = filling
	return f, nil
}

func (d *Device) newFrame() (*frame, error) {
	f := &frame{d: d, f: &device.Frame{}, b: d.p.NewBatch()}
	f.f.Private = f
	for i, s := range f.streams() {
		s.Grow = func(n int) []byte {
			k, err := d.p.Alloc(n)
			if err != nil {
				f.err = err
				return make([]byte, n)
			}
			if old := f.blocks[i]; old != nil {
				f.old = append(f.old, old) // the stream has yet to copy from it
			}
			f.blocks[i] = k
			return k.Data
		}
	}
	b := f.b
	ap, a := chelper.New[commandBufferAllocateInfo](b)
	*a = commandBufferAllocateInfo{SType: 40, CommandPool: d.pool, CommandBufferCount: 1}
	cp, cb := chelper.New[uint64](b)
	b.Call(d.dv.AllocateCommandBuffers, d.dev, uint64(ap), uint64(cp)).Check()
	fp, fi := chelper.New[fenceCreateInfo](b)
	*fi = fenceCreateInfo{SType: 8, Flags: 1} // signalled, as after a frame
	fhp, fence := chelper.New[uint64](b)
	b.Call(d.dv.CreateFence, d.dev, uint64(fp), 0, uint64(fhp)).Check()
	ep, e := chelper.New[exportSemaphoreCreateInfo](b)
	*e = exportSemaphoreCreateInfo{SType: 1000077000, HandleTypes: syncFD}
	sp, s := chelper.New[semaphoreCreateInfo](b)
	*s = semaphoreCreateInfo{SType: 9, PNext: ep}
	hp, sem := chelper.New[uint64](b)
	if d.syncFiles {
		b.Call(d.dv.CreateSemaphore, d.dev, uint64(sp), 0, uint64(hp)).Check()
	}
	if err := d.run(b, 0); err != nil {
		if d.p.Err() == nil {
			if *cb != 0 {
				b.Call(d.dv.FreeCommandBuffers, d.dev, d.pool, 1, uint64(cp))
			}
			b.Call(d.dv.DestroyFence, d.dev, *fence, 0) // zero is fine
			d.run(b, 0)
		}
		b.Free()
		return nil, err
	}
	f.cb, f.fence, f.semaphore = *cb, *fence, *sem
	b.Reset()
	return f, nil
}

func (f *frame) streams() [3]*device.Stream {
	return [3]*device.Stream{&f.f.Instances, &f.f.Paints, &f.f.Texels}
}

// held returns the bytes of memory that the frame keeps for its next use.
func (f *frame) held() int {
	n := f.staging.size + f.b.Held()
	for _, s := range f.streams() {
		n += s.Cap()
	}
	return n
}

// A frame that held more than large and needed little of it so often gives
// it back, and so does one that isn't used again for restAfter.
const (
	large     = 4 << 20
	often     = 100
	restAfter = 10 * time.Second
)

// settle sees to it that large frames that nobody uses again are given back:
// after a frame with many pictures an app can come to rest, and then no other
// frames follow that would do it. d.mu is held.
func (d *Device) settle() {
	big := func(f *frame) bool { return f.held() > large }
	if d.resting == nil && d.Err() == nil && (slices.ContainsFunc(d.flying, big) || slices.ContainsFunc(d.free, big)) {
		d.resting = time.AfterFunc(d.restIn, d.rest)
	}
}

// rest gives back what large frames hold that weren't used for a while.
func (d *Device) rest() {
	d.mu.Lock()
	defer d.mu.Unlock()
	err := d.collect()
	d.resting = nil // not before: collect puts frames back, which looks at it
	if err != nil {
		return // whoever draws finds out about it
	}
	for _, f := range d.free {
		if f.held() > large && time.Since(f.back) >= d.restIn {
			f.shrink()
		}
	}
	if d.collect() == nil { // it destroys the buffers
		d.settle()
	}
}

// recycle puts the frame back for the next use. The card is done with it.
func (f *frame) recycle() {
	if f.d.Err() != nil {
		f.release()
		return
	}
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
	f.b.Reset()
	for _, k := range f.old {
		k.Free()
	}
	f.old = f.old[:0]
	clear(f.textures)
	f.textures = f.textures[:0]
	clear(f.timed)
	f.timed = f.timed[:0]
	// After an error a stream may be in ordinary memory.
	if f.err != nil || have > large && f.small > often {
		f.shrink()
	}
	f.err, f.ticket, f.state, f.back = nil, nil, resting, time.Now()
	// The frame that came back last is used first, so those below it may
	// rest for good. This use counts for them too.
	for _, r := range f.d.free {
		if r.small++; r.small > often && r.held() > large {
			r.shrink()
		}
	}
	f.d.free = append(f.d.free, f)
	f.d.settle()
}

// release gives back the shared memory of a frame of a lost device, so that
// chelper can use its address range again.
func (f *frame) release() {
	for _, k := range f.old {
		k.Free()
	}
	f.old, f.state = nil, resting
	f.shrink()
}

// shrink gives back the memory of a frame that isn't in use.
func (f *frame) shrink() {
	f.small = 0
	f.b.Free()
	if f.staging.handle != 0 {
		f.d.dying = append(f.d.dying, dead{buffer: f.staging.handle, memory: f.staging.memory})
		f.staging = buffer{}
	}
	for i, s := range f.streams() {
		s.Release()
		if f.blocks[i] != nil {
			f.blocks[i].Free()
			f.blocks[i] = nil
		}
	}
}

// untimed is for a frame that wasn't drawn.
func (f *frame) untimed() {
	for _, p := range f.timed {
		p.Timed(0, 0)
		p.timed = 0
	}
}

// Drop gives a frame back that isn't submitted.
func (d *Device) Drop(df *device.Frame) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if f, ok := df.Private.(*frame); ok && f.d == d && f.state == filling {
		f.recycle()
	}
}

// collect takes back the frames that are done and destroys what waited
// for them. It doesn't wait for the card. An error means that the device
// is lost.
func (d *Device) collect() error {
	if err := d.Err(); err != nil {
		return err
	}
	n := 0
	for n < len(d.flying) && d.flying[n].ticket.Done() {
		n++
	}
	b := d.batch
	b.Reset()
	if n > 0 {
		// They are done, but Vulkan wants to hear it from the fences. A
		// fence may follow a moment later; then its frame and the later ones
		// stay for now. Those before it don't: one of long ago would pass
		// for slow.
		said := make([]chelper.Result, 0, maxFlying+extra)
		for _, f := range d.flying[:n] {
			p, fence := chelper.New[uint64](b)
			*fence = f.fence
			said = append(said, b.Call(d.dv.WaitForFences, d.dev, 1, uint64(p), 1, 0).Check())
		}
		if err := d.run(b, 0); err != nil {
			return d.fail(err)
		}
		n = 0
		for n < len(said) && said[n].Int32() != resultTimeout {
			n++
		}
		for _, f := range d.flying[:n] {
			f.recycle()
		}
		d.flying = append(d.flying[:0], d.flying[n:]...)
	}
	if len(d.flying) > 0 && time.Since(d.flying[0].sent) > d.lim.frame {
		return d.fail(errSlow)
	}
	done := d.serial
	if len(d.flying) > 0 {
		done = d.flying[0].serial - 1
	}
	left := d.dying[:0]
	for _, x := range d.dying {
		if x.serial > done {
			left = append(left, x)
		} else {
			d.destroy(b, x)
		}
	}
	d.dying = left
	if err := d.readTimes(done); err != nil {
		return d.fail(err)
	}
	if err := d.run(b, 0); err != nil {
		return d.fail(err)
	}
	return nil
}

// await collects frames until at most n are in flight, or all that were
// when it began are done, for as long as the slot limit allows, and reports
// whether it got there. Meanwhile it lets go of d.mu, so that others can go
// on.
func (d *Device) await(n int) (bool, error) {
	end, last := time.Now().Add(d.lim.slot), d.serial
	for {
		if err := d.collect(); err != nil {
			return false, err
		}
		if len(d.flying) <= n || d.flying[0].serial > last {
			return true, nil
		}
		left := time.Until(end)
		if left <= 0 {
			return false, nil
		}
		t := d.flying[0].ticket
		d.mu.Unlock()
		if t.Done() {
			time.Sleep(time.Millisecond) // its fence follows
		} else {
			t.Wait(left)
		}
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
	if wake == nil {
		return false, nil
	}
	if d.wake == nil { // else a goroutine watches
		d.wake = map[any]func(){}
		go d.watch(d.flying[0].ticket)
	}
	d.wake[caller] = wake
	return false, nil
}

// watch calls those in d.wake when t is done, or after a second: whoever asks again
// then also finds out that a card hangs.
func (d *Device) watch(t *ticket) {
	if t.Done() {
		time.Sleep(time.Millisecond) // its fence follows
	} else {
		t.Wait(time.Second)
	}
	d.mu.Lock()
	wake := d.wake
	d.wake = nil
	d.mu.Unlock()
	for _, f := range wake {
		f()
	}
}

var errSlow = fmt.Errorf("the card didn't draw a frame in %v", gpuTimeout)

// wait runs the batch and then waits for the n fences at p, of a frame
// that was submitted at since. The helper answers in short turns, so that
// one that hangs is noticed as soon as in any other call.
func (d *Device) wait(b *chelper.Batch, p ptr, n int, since time.Time) error {
	for {
		start := time.Now()
		r := b.Call(d.dv.WaitForFences, d.dev, uint64(n), uint64(p), 1, uint64(fenceTurn)).Check()
		if err := d.run(b, 0); err != nil {
			return d.fail(err)
		}
		if r.Int32() != resultTimeout {
			return nil
		}
		if time.Since(since) > d.lim.frame {
			return d.fail(errSlow)
		}
		time.Sleep(time.Until(start.Add(fenceTurn))) // for a driver that answers at once
	}
}
