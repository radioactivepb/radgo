//go:build amd64 || arm64

package d3d12

import (
	"errors"
	"fmt"
	"slices"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// frame is the device's part of a [device.Frame]. The card reads its
// instances and paints from where the app writes them, so it is used again
// only when the card is done.
type frame struct {
	ticket // once it is submitted
	d      *Device
	f      *device.Frame
	taken  bool // with the caller
	commands
	streams [2]buffer // the memory of the instances and the paints
	old     []buffer  // what they have outgrown
	err     error     // no memory for a stream
	lent    bool      // the texels are the caller's memory
	texels  buffer    // the uploads, as the card wants them
	tables  tables
	words   uintptr       // the view of the paints
	small   int           // uses in a row that needed little of the memory
	back    time.Time     // when it was last put back
	waited  time.Duration // since it was submitted, see count
}

// The streams. The card reads the first two directly.
const (
	instances = iota
	paints
	texels
)

// commands is what commands are recorded with, for one frame at a time.
type commands struct{ allocator, list object }

// reset makes it ready for the next frame. The card must be done with the
// last one.
func (c *commands) reset(d *Device) error {
	if c.list != 0 {
		if err := c.allocator.try("Reset", allocatorReset); err != nil {
			return err
		}
		return c.list.try("Reset", listReset, uintptr(c.allocator), 0)
	}
	if c.allocator == 0 {
		err := d.dev.try("CreateCommandAllocator", devCreateCommandAllocator, 0, uintptr(unsafe.Pointer(&idAllocator)), uintptr(unsafe.Pointer(&c.allocator)))
		if err != nil {
			return err
		}
	}
	return d.dev.try("CreateCommandList", devCreateCommandList, 0, 0, uintptr(c.allocator), 0, uintptr(unsafe.Pointer(&idList)), uintptr(unsafe.Pointer(&c.list)))
}

func (c *commands) release() {
	c.list.release()
	c.allocator.release()
	*c = commands{}
}

// tables is a heap of descriptors that shaders see: a table for each change of
// textures in a frame.
type tables struct {
	heap object
	cpu  uintptr
	gpu  uint64
	size int // in tables
}

// tablesMost is how many tables fit in the largest heap that every card takes.
const tablesMost = 1_000_000 / resources

// With so many frames in line Ready says that the next has to wait. Several
// callers can ask at once and then all get one, so NewFrame waits only when
// there are some more.
const (
	maxFlying = 8
	extra     = 4
)

// limits are mostly how long the device waits before it gives up.
type limits struct {
	slot  time.Duration // for frames in flight to finish
	frame time.Duration // for the card to draw a frame, from its submission
}

var (
	// Windows takes a card away that doesn't answer for two seconds. One
	// that is busy with a game may take a while all the same.
	cardLimits = limits{slot: 2 * time.Second, frame: 10 * time.Second}
	// Microsoft's program takes seconds for a large frame.
	softwareLimits = limits{slot: 30 * time.Second, frame: 2 * time.Minute}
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
		f.f.Instances.Grow = func(n int) []byte { return f.grow(instances, n) }
		f.f.Paints.Grow = func(n int) []byte { return f.grow(paints, n) }
	}
	f.taken = true
	return f.f, nil
}

// grow gives a stream more memory. The frame is the caller's then.
func (f *frame) grow(i, n int) []byte {
	d := f.d
	d.life.RLock()
	defer d.life.RUnlock()
	err := d.Err()
	var b buffer
	if err == nil {
		b, err = d.newBuffer(heapUpload, n)
	}
	if err != nil {
		if f.err == nil {
			f.err = err
		}
		b.mem = make([]byte, n) // Submit reports it
	}
	f.old = append(f.old, f.streams[i]) // the stream has yet to copy from it
	f.streams[i] = b
	return b.mem
}

// Import has a stream of the frame (0 Instances, 1 Paints, 2 Texels) hold the
// first n bytes of mem. Texels are read from there by Submit, and the others
// are copied now to where the card reads them.
func (d *Device) Import(df *device.Frame, stream int, mem []byte, n int) error {
	d.mu.Lock()
	f, err := d.own(df)
	d.mu.Unlock()
	switch {
	case err != nil:
		return err
	case stream < instances || stream > texels || n < 0 || n > len(mem):
		return errors.New("d3d12: import of a stream that isn't there, or of too much")
	case stream == texels:
		df.Texels.Set(mem, n)
		f.lent = true
	default:
		s := [...]*device.Stream{&df.Instances, &df.Paints}[stream]
		_, b := s.Append(n)
		copy(b, mem)
	}
	return nil
}

// Forget does nothing: no memory is used after Submit.
func (d *Device) Forget([]byte) {}

// own returns the device's part of a frame that the caller has.
func (d *Device) own(df *device.Frame) (*frame, error) {
	if f, ok := df.Private.(*frame); ok && f.d == d && f.taken {
		return f, nil
	}
	return nil, errors.New("d3d12: the frame isn't one from NewFrame, or was submitted or dropped before")
}

// Drop gives a frame back that isn't submitted.
func (d *Device) Drop(df *device.Frame) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if f, err := d.own(df); err == nil {
		f.recycle()
	}
}

// A frame that held more than large and needed little of it so often gives
// it back, and so does one that isn't used again for restAfter.
const (
	large     = 4 << 20
	often     = 100
	restAfter = 10 * time.Second
)

// restLater sees to it that memory that nobody uses again is given back: after a
// frame with many pictures an app can come to rest, and then no other frames
// follow that would do it. d.mu is held.
func (d *Device) restLater() {
	big := func(f *frame) bool { return f.held() > large }
	inner := func(t *texture) bool { return t != nil }
	if d.resting == nil && !d.released && (slices.ContainsFunc(d.flying, big) || slices.ContainsFunc(d.free, big) || slices.ContainsFunc(d.scratch[:], inner)) {
		d.resting = time.AfterFunc(d.restIn, d.rest)
	}
}

// rest gives back what wasn't used for a while.
func (d *Device) rest() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.released {
		return
	}
	err := d.collect()
	d.resting = nil // not before: collect puts frames back, which looks at it
	if err != nil {
		return // whoever draws finds out about it
	}
	for _, f := range d.free {
		if f.held() > large && time.Since(f.back) >= d.restIn {
			f.empty()
		}
	}
	if len(d.flying) == 0 && time.Since(d.sent) >= d.restIn {
		for i, t := range d.scratch {
			if t != nil {
				d.bury(t)
				d.scratch[i] = nil
			}
		}
	}
	if d.collect() == nil { // it frees the textures
		d.restLater()
	}
}

// recycle puts the frame back for the next use. The card is done with it.
func (f *frame) recycle() {
	f.taken = false
	if f.lent {
		f.f.Texels.Release()
		f.lent = false
	}
	if f.d.released {
		f.release()
		return
	}
	need := f.f.Instances.Len() + f.f.Paints.Len() + f.f.Texels.Len()
	have := f.held()
	if need > have/16 {
		f.small = 0
	} else {
		f.small++
	}
	f.f.Reset()
	if f.err != nil || have > large && f.small > often {
		f.small, f.err = 0, nil
		f.empty()
	}
	for i := range f.old {
		f.old[i].release()
	}
	f.old = f.old[:0]
	// The frame that came back last is used first, so those below it may rest
	// for good. This use counts for them too.
	for _, r := range f.d.free {
		if r.small++; r.small > often && r.held() > large {
			r.small = 0
			r.empty()
		}
	}
	f.back = time.Now()
	f.d.free = append(f.d.free, f)
	f.d.restLater()
}

// held returns the bytes of memory that the frame keeps for its next use.
func (f *frame) held() int {
	return f.f.Instances.Cap() + f.f.Paints.Cap() + f.f.Texels.Cap() + len(f.texels.mem)
}

// empty gives the memory of the streams back.
func (f *frame) empty() {
	for _, s := range []*device.Stream{&f.f.Instances, &f.f.Paints, &f.f.Texels} {
		s.Release()
	}
	for _, b := range []*buffer{&f.streams[0], &f.streams[1], &f.texels} {
		b.release()
	}
}

func (f *frame) release() {
	f.empty()
	for i := range f.old {
		f.old[i].release()
	}
	f.old = nil
	f.commands.release()
	f.tables.heap.release()
	f.tables = tables{}
	f.d.mem.Lock()
	f.d.views.give(f.words)
	f.d.mem.Unlock()
	f.words = 0
}

// Submit sends a frame off.
func (d *Device) Submit(df *device.Frame) (device.Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, err := d.own(df)
	if err != nil {
		return nil, err
	}
	if err := d.Err(); err != nil {
		f.recycle()
		return nil, err
	}
	if err = f.err; err == nil {
		err = df.Check(d.look, func(device.Program, device.Format) bool { return false }, maxStream)
	}
	if err == nil {
		err = d.prepare(f)
	}
	if err != nil {
		f.recycle()
		if code(err) != 0 {
			err = d.problem(err)
		}
		return nil, err
	}
	read := d.record(f)
	f.ticket, f.waited, f.taken = ticket{d, d.last + 1}, 0, false
	if len(d.flying) == 0 {
		d.looked = time.Now()
	}
	d.flying = append(d.flying, f) // also after an error: the card may have it
	d.sent = time.Now()
	d.restLater()
	if err := d.execute(f.list, read); err != nil {
		return nil, err
	}
	d.report()
	return f.ticket, d.removed()
}

// maxStream is the most bytes that the instances and paints of a frame have.
const maxStream = 128 << 20

// look is for device.Frame.Check.
func (d *Device) look(t device.Texture) (target bool, err error) {
	x, err := d.texture(t)
	return err == nil && x.target != 0, err
}

// execute sends off what was recorded, as the next number. The card begins
// when Direct3D 11 has read the picture with the number read, if that isn't 0.
func (d *Device) execute(list object, read uint64) error {
	if err := list.try("Close", listClose); err != nil {
		d.report()
		return d.fail(err)
	}
	if read > 0 {
		if err := d.queue.try("Wait", cmdWait, uintptr(d.screen.back), uintptr(read)); err != nil {
			return d.fail(err)
		}
	}
	d.args.lists[0] = list
	d.queue.call(cmdExecute, 1, uintptr(unsafe.Pointer(&d.args.lists)))
	d.last++
	if err := d.queue.try("Signal", cmdSignal, uintptr(d.fence), uintptr(d.last)); err != nil {
		return d.fail(err)
	}
	return nil
}

// collect puts frames back that are done, and frees what waited for them. An
// error means that the device is lost.
func (d *Device) collect() error {
	if err := d.Err(); err != nil {
		return err
	}
	n := 0
	for n < len(d.flying) && d.passed(d.flying[n].n) {
		d.flying[n].recycle()
		n++
	}
	left := copy(d.flying, d.flying[n:])
	clear(d.flying[left:])
	d.flying = d.flying[:left]
	kept := d.graves[:0]
	for _, g := range d.graves {
		if d.passed(g.n) {
			g.release(d)
		} else {
			kept = append(kept, g)
		}
	}
	clear(d.graves[len(kept):])
	d.graves = kept
	if d.count(time.Now()); left > 0 && d.flying[0].waited > d.lim.frame {
		return d.fail(fmt.Errorf("the card didn't draw a frame in %v", d.lim.frame))
	}
	if n == 0 && left == 0 {
		return nil
	}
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
	for _, f := range d.flying {
		f.waited += since
	}
}

// Idle reports whether the card has drawn all frames. The error says if it
// failed.
func (d *Device) Idle() (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	err := d.collect()
	if err == nil {
		err = d.removed()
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
	x := t.(ticket)
	if d.passed(x.n) {
		return true, nil
	}
	d.notify(x, caller, wake)
	return false, nil
}

// waker is one who waits for a frame.
type waker struct {
	n      uint64
	caller any
}

// notify calls wake when t is done, or after a second: whoever asks again
// then also finds out that a card hangs. d.mu is held.
func (d *Device) notify(t ticket, caller any, wake func()) {
	if wake == nil {
		return
	}
	k := waker{t.n, caller}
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
