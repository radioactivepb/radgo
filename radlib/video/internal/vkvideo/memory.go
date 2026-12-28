//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"errors"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/video"
)

// memoryType returns the first type among bits that has the flags need, and if
// it can be like too.
func (d *Decoder) memoryType(bits, need, like uint32) (uint32, error) {
	for _, flags := range []uint32{need | like, need} {
		for i, t := range d.memory.MemoryTypes[:d.memory.MemoryTypeCount] {
			if bits&(1<<i) != 0 && t.PropertyFlags&flags == flags {
				return uint32(i), nil
			}
		}
	}
	return 0, errors.New("the driver has no memory of the right kind")
}

// allocate returns memory for r.
func (d *Decoder) allocate(r memoryRequirements, need, like uint32) (uint64, error) {
	t, err := d.memoryType(r.MemoryTypeBits, need, like)
	if err != nil {
		return 0, err
	}
	ap, a := chelper.New[memoryAllocateInfo](d.b)
	*a = memoryAllocateInfo{SType: 5, AllocationSize: r.Size, MemoryTypeIndex: t}
	mp, m := chelper.New[uint64](d.b)
	d.b.Call(d.dv.AllocateMemory, d.dev, uint64(ap), 0, uint64(mp)).Check()
	err = d.run(int(min(r.Size, 1<<33)))
	return *m, err
}

// buffer is a buffer whose memory the helper can reach at mapped.
type buffer struct {
	handle, memory, mapped uint64
	size                   int
}

// newBuffer makes a buffer in the card's or the system's memory that the
// helper writes to or, if cached is set, reads from.
func (d *Decoder) newBuffer(size int, usage uint32, next ptr, cached bool) (f buffer, err error) {
	b := d.b
	f.size = size
	defer func() {
		if err != nil {
			d.dying = append(d.dying, dead{buffer: f.handle, memory: f.memory})
			f = buffer{}
		}
	}()
	cp, c := chelper.New[bufferCreateInfo](b)
	*c = bufferCreateInfo{SType: 12, PNext: next, Size: uint64(size), Usage: usage}
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.CreateBuffer, d.dev, uint64(cp), 0, uint64(hp)).Check()
	rp, r := chelper.New[memoryRequirements](b)
	b.Call(d.dv.GetBufferMemoryRequirements, d.dev, 0, uint64(rp)).Load(1, hp)
	if err := d.run(0); err != nil {
		return f, err
	}
	f.handle = *h
	like := uint32(0)
	if cached {
		like = memoryHostCached
	}
	if f.memory, err = d.allocate(*r, memoryHostVisible|memoryHostCoherent, like); err != nil {
		return f, err
	}
	mp, m := chelper.New[uint64](b)
	b.Call(d.dv.BindBufferMemory, d.dev, f.handle, f.memory, 0).Check()
	b.Call(d.dv.MapMemory, d.dev, f.memory, 0, wholeSize, 0, uint64(mp)).Check()
	err = d.run(0)
	f.mapped = *m
	return f, err
}

const wholeSize = 1<<64 - 1

// importBuffer makes a buffer whose memory is a block of the shared memory, so
// that the card writes to where the app reads.
func (d *Decoder) importBuffer(k *chelper.Block, size int, usage uint32) (f buffer, err error) {
	b := d.b
	size = (size + 64<<10 - 1) &^ (64<<10 - 1) // a block is that large at least
	f.size = size
	defer func() {
		if err != nil {
			d.dying = append(d.dying, dead{buffer: f.handle, memory: f.memory})
			f = buffer{}
		}
	}()
	pp, props := chelper.New[memoryHostPointerPropertiesEXT](b)
	*props = memoryHostPointerPropertiesEXT{SType: 1000178001}
	b.Call(d.dv.GetMemoryHostPointerPropertiesEXT, d.dev, hostPointer, uint64(k.Ptr), uint64(pp)).Check()
	ep, e := chelper.New[externalMemoryBufferCreateInfo](b)
	*e = externalMemoryBufferCreateInfo{SType: 1000072000, HandleTypes: hostPointer}
	cp, c := chelper.New[bufferCreateInfo](b)
	*c = bufferCreateInfo{SType: 12, PNext: ep, Size: uint64(size), Usage: usage}
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.CreateBuffer, d.dev, uint64(cp), 0, uint64(hp)).Check()
	rp, r := chelper.New[memoryRequirements](b)
	b.Call(d.dv.GetBufferMemoryRequirements, d.dev, 0, uint64(rp)).Load(1, hp)
	if err := d.run(0); err != nil {
		return f, err
	}
	f.handle = *h
	if r.Size > uint64(size) {
		return f, errors.New("the buffer needs more than its size")
	}
	t, err := d.memoryType(r.MemoryTypeBits&props.MemoryTypeBits, memoryHostVisible|memoryHostCoherent, memoryHostCached)
	if err != nil {
		return f, err
	}
	ip, i := chelper.New[importMemoryHostPointerInfoEXT](b)
	*i = importMemoryHostPointerInfoEXT{SType: 1000178000, HandleType: hostPointer, PHostPointer: k.Ptr}
	ap, a := chelper.New[memoryAllocateInfo](b)
	*a = memoryAllocateInfo{SType: 5, PNext: ip, AllocationSize: uint64(size), MemoryTypeIndex: t}
	mp, m := chelper.New[uint64](b)
	b.Call(d.dv.AllocateMemory, d.dev, uint64(ap), 0, uint64(mp)).Check()
	b.Call(d.dv.BindBufferMemory, d.dev, f.handle, 0, 0).Load(2, mp).Check()
	err = d.run(size)
	f.memory = *m
	return f, err
}

// dead are objects to destroy once no job uses them.
type dead struct {
	buffer, memory, image, view, session, params, queries uint64
	job                                                   uint64 // after this one is done
}

// bury destroys the dead that no job uses any more.
func (d *Decoder) bury() {
	b := d.b
	d.dying = slices.DeleteFunc(d.dying, func(x dead) bool {
		if x.job > d.done {
			return false
		}
		for _, o := range []struct {
			f fn
			h uint64
		}{
			{d.dv.DestroyBuffer, x.buffer}, {d.dv.DestroyImageView, x.view}, {d.dv.DestroyImage, x.image},
			{d.dv.DestroyVideoSessionParametersKHR, x.params}, {d.dv.DestroyVideoSessionKHR, x.session},
			{d.dv.DestroyQueryPool, x.queries}, {d.dv.FreeMemory, x.memory},
		} {
			if o.h != 0 {
				b.Call(o.f, d.dev, o.h, 0)
			}
		}
		return true
	})
}

// pixels is memory for one frame: a block that the app reads and, unless the
// card writes to it itself, a buffer that it is copied from.
type pixels struct {
	pool     *pool
	block    *chelper.Block
	size     int
	buf      buffer
	imported bool

	users   atomic.Int32 // the decoder and the frames given out
	fetched bool         // the block has what the card wrote
}

// pool has the pixels that nobody uses, and those of frames that were given
// out until they come back, which may be long after the decoder was closed.
type pool struct {
	p *chelper.Process

	mu     sync.Mutex
	free   []*pixels
	out    int
	closed bool
}

func (x *pixels) retain() { x.users.Add(1) }

// release may be called from any goroutine.
func (x *pixels) release() {
	if x.users.Add(-1) != 0 {
		return
	}
	p := x.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	p.out--
	if !p.closed {
		p.free = append(p.free, x)
		return
	}
	x.block.Free()
	if p.out == 0 {
		p.p.Close()
	}
}

// close ends the helper. The memory stays as long as frames need it.
func (p *pool) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	p.p.Stop()
	for _, x := range p.free {
		x.block.Free()
	}
	p.free = nil
	if p.out == 0 {
		p.p.Close()
	}
}

// take returns pixels of a size with one user, new ones if all are in use.
func (d *Decoder) take(size int) (*pixels, error) {
	p := d.pool
	p.mu.Lock()
	var x *pixels
	p.free = slices.DeleteFunc(p.free, func(f *pixels) bool {
		if f.size == size {
			if x == nil {
				x = f
				return true
			}
			return false
		}
		// The size of the video has changed.
		d.dying = append(d.dying, dead{buffer: f.buf.handle, memory: f.buf.memory, job: d.jobs})
		f.block.Free()
		return true
	})
	if x != nil {
		p.out++
	}
	p.mu.Unlock()
	if x != nil {
		x.fetched = x.imported
		x.users.Store(1)
		return x, nil
	}
	k, err := d.p.Alloc(size)
	if err != nil {
		return nil, err
	}
	x = &pixels{pool: p, block: k, size: size}
	if d.imports {
		x.buf, err = d.importBuffer(k, size, bufferTransferDst)
		if x.imported = err == nil; !x.imported {
			// A driver may refuse memory that is a file, as amdgpu does.
			if d.lost(err) {
				k.Free()
				return nil, err
			}
			d.imports = false
		}
	}
	if !x.imported {
		if x.buf, err = d.newBuffer(size, bufferTransferDst, 0, true); err != nil {
			k.Free()
			return nil, err
		}
	}
	p.mu.Lock()
	p.out++
	p.mu.Unlock()
	x.fetched = x.imported
	x.users.Store(1)
	return x, nil
}

// give makes f the owner of one use of x, until its Release or until the
// garbage collector finds that nobody has it.
func (x *pixels) give(f *video.Frame) {
	x.retain()
	c := runtime.AddCleanup(f, (*pixels).release, x)
	f.OnRelease = func(*video.Frame) {
		c.Stop()
		f.OnRelease = nil
		x.release()
	}
}
