//go:build linux && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/chelper"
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

	textures []*texture // that the frame uses, each once
	small    int        // uses in a row that needed little of the memory
	serial   uint64
	ticket   *ticket
	sent     time.Time
}

type state uint8

const (
	resting state = iota // in d.free
	filling              // with the caller
	flying               // submitted
)

const (
	// A card that takes longer for a frame hangs.
	gpuTimeout = 10 * time.Second
	// More frames than this don't wait in line.
	maxFlying = 8
)

// NewFrame returns an empty frame.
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
	if len(d.flying) >= maxFlying {
		d.flying[0].ticket.Wait(gpuTimeout)
	}
	if err := d.collect(); err != nil {
		return nil, err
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
	if err := b.Run(); err != nil {
		if d.p.Err() == nil {
			if *cb != 0 {
				b.Call(d.dv.FreeCommandBuffers, d.dev, d.pool, 1, uint64(cp))
			}
			b.Call(d.dv.DestroyFence, d.dev, *fence, 0) // zero is fine
			b.Run()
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

// recycle puts the frame back for the next use. The card is done with it.
func (f *frame) recycle() {
	const large, often = 4 << 20, 100
	need, have := 0, f.staging.size+f.b.Held()
	for _, s := range f.streams() {
		need += s.Len()
		have += s.Cap()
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
	// After an error a stream may be in ordinary memory.
	if f.err != nil || have > large && f.small > often {
		f.shrink()
	}
	f.err, f.ticket, f.state = nil, nil, resting
	f.d.free = append(f.d.free, f)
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

// Drop gives a frame back that isn't submitted.
func (d *Device) Drop(df *device.Frame) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if f, ok := df.Private.(*frame); ok && f.d == d && f.state == filling {
		f.recycle()
	}
}

// collect takes back the frames that are done and destroys what waited
// for them. An error means that the device is lost.
func (d *Device) collect() error {
	if err := d.Err(); err != nil {
		return err
	}
	n := 0
	for n < len(d.flying) && d.flying[n].ticket.Done() {
		n++
	}
	if n < len(d.flying) && time.Since(d.flying[n].sent) > gpuTimeout {
		return d.fail(errSlow)
	}
	b := d.batch
	b.Reset()
	if n > 0 {
		// They are done, but Vulkan wants to hear it from the fences.
		p, fences := chelper.Slice[uint64](b, n)
		for i, f := range d.flying[:n] {
			fences[i] = f.fence
		}
		if err := d.wait(b, p, n); err != nil {
			return err
		}
		for _, f := range d.flying[:n] {
			f.recycle()
		}
		d.flying = append(d.flying[:0], d.flying[n:]...)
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
	if err := b.Run(); err != nil {
		return d.fail(err)
	}
	return nil
}

var errSlow = fmt.Errorf("the card didn't draw a frame in %v", gpuTimeout)

// wait runs the batch and then waits for the n fences at p.
func (d *Device) wait(b *chelper.Batch, p ptr, n int) error {
	r := b.Call(d.dv.WaitForFences, d.dev, uint64(n), uint64(p), 1, uint64(gpuTimeout)).Check()
	b.Timeout = 2 * gpuTimeout
	err := b.Run()
	b.Timeout = 0
	if err != nil {
		return d.fail(err)
	}
	if r.Int32() == resultTimeout {
		return d.fail(errSlow)
	}
	return nil
}
