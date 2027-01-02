//go:build linux && (amd64 || arm64)

package vaapi

import (
	"errors"
	"fmt"
	"image"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
	"weak"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/video"
)

// surface is the card's memory for a picture. The slots, the frames that wait to
// be shown and those that were lent have it, each with one use.
type surface struct {
	pool  *pool
	s     *session
	id    uint32
	users atomic.Int32

	// mem has the samples once they were copied out of the surface.
	mem    *pixels
	shared *vidframe.Shared // once it was exported
	fds    []int
}

// pixels is memory that the app reads the samples of a frame from.
type pixels struct {
	pool   *pool
	block  *chelper.Block
	room   int
	planes [2]plane
	users  atomic.Int32
}

// plane is where the samples of luma or chroma are in a block.
type plane struct{ offset, stride, rows int }

// holder is what a frame keeps for its samples.
type holder interface {
	retain()
	release()
}

// pool has the surfaces and the memory that nobody uses, and counts those that
// are in use, which may be long after the decoder was closed.
type pool struct {
	p *chelper.Process

	mu       sync.Mutex
	surfaces []*surface
	blocks   []*pixels
	out      int
	closed   bool

	lent atomic.Int32 // frames that are still on the card
}

func (x *surface) retain() { x.users.Add(1) }

// hold is retain for who has no use of x yet. It reports false if nobody has.
func (x *surface) hold() bool {
	for {
		n := x.users.Load()
		if n <= 0 {
			return false
		}
		if x.users.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

// release may be called from any goroutine.
func (x *surface) release() {
	if x.users.Add(-1) != 0 {
		return
	}
	if x.mem != nil {
		x.mem.release()
		x.mem = nil
	}
	p := x.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.out--; !p.closed {
		p.surfaces = append(p.surfaces, x)
		return
	}
	x.closeFDs()
	p.end()
}

func (x *surface) closeFDs() {
	for _, fd := range x.fds {
		syscall.Close(fd)
	}
	x.fds, x.shared = nil, nil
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
	if p.out--; !p.closed {
		p.blocks = append(p.blocks, x)
		return
	}
	x.block.Free()
	p.end()
}

// end gives the memory back once nobody has any of it.
func (p *pool) end() {
	if p.out == 0 {
		p.p.Close()
	}
}

// close ends the helper, and with it all that the driver holds. The memory stays
// as long as frames need it.
func (p *pool) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	p.p.Stop()
	for _, x := range p.surfaces {
		x.closeFDs()
	}
	for _, x := range p.blocks {
		x.block.Free()
	}
	p.surfaces, p.blocks = nil, nil
	p.end()
}

// take returns a surface for a picture of s with one user, a new one if all are
// in use.
func (d *Decoder) take(s *session) (*surface, error) {
	p := d.pool
	p.mu.Lock()
	var x *surface
	if i := slices.IndexFunc(p.surfaces, func(f *surface) bool { return f.s == s }); i >= 0 {
		x = p.surfaces[i]
		p.surfaces = slices.Delete(p.surfaces, i, i+1)
		p.out++
	}
	p.mu.Unlock()
	if x != nil {
		x.users.Store(1)
		return x, nil
	}
	b := d.b
	b.Reset()
	var ap ptr
	n := 0
	if s.config.pixelFormat {
		var a *surfaceAttrib
		ap, a = chelper.New[surfaceAttrib](b)
		*a = surfaceAttrib{Type: surfacePixelFormat, Flags: surfaceSettable, Value: genericValue{Type: valueInteger, Value: uint64(s.config.fourcc)}}
		n = 1
	}
	ip, id := chelper.New[uint32](b)
	*id = invalidID
	q := calls{b: b}
	q.call(d.va.CreateSurfaces, d.display, uint64(s.config.rtFormat), uint64(s.extent.X), uint64(s.extent.Y), uint64(ip), 1, uint64(ap), uint64(n))
	if err := d.run(4 * s.extent.X * s.extent.Y); err != nil {
		return nil, err
	}
	if err := q.err(); err != nil {
		return nil, err
	}
	if *id == invalidID {
		return nil, errors.New("the driver gave no surface")
	}
	x = &surface{pool: p, s: s, id: *id}
	x.users.Store(1)
	s.live++
	p.mu.Lock()
	p.out++
	p.mu.Unlock()
	return x, nil
}

// bury destroys the surfaces of old sessions that nobody uses any more.
func (d *Decoder) bury() {
	p := d.pool
	p.mu.Lock()
	var dead []*surface
	p.surfaces = slices.DeleteFunc(p.surfaces, func(x *surface) bool {
		if x.s == d.s {
			return false
		}
		dead = append(dead, x)
		return true
	})
	p.mu.Unlock()
	if len(dead) == 0 {
		return
	}
	b := d.b
	b.Reset()
	ids, list := chelper.Slice[uint32](b, len(dead))
	for i, x := range dead {
		x.closeFDs()
		list[i] = x.id
		if x.s.live--; x.s.live == 0 && x.s.image.ImageId != invalidID {
			b.Call(d.va.DestroyImage, d.display, uint64(x.s.image.ImageId))
			x.s.image.ImageId = invalidID
		}
	}
	b.Call(d.va.DestroySurfaces, d.display, uint64(ids), uint64(len(dead)))
	d.run(0)
}

// memory returns memory of at least n bytes with one user.
func (d *Decoder) memory(n int) (*pixels, error) {
	p := d.pool
	p.mu.Lock()
	var x *pixels
	p.blocks = slices.DeleteFunc(p.blocks, func(f *pixels) bool {
		switch {
		case f.room < n || f.room > 2*n+1<<16: // the size of the video has changed
			f.block.Free()
		case x == nil:
			x = f
		default:
			return false
		}
		return true
	})
	if x != nil {
		p.out++
	}
	p.mu.Unlock()
	if x == nil {
		k, err := d.p.Alloc(n)
		if err != nil {
			return nil, err
		}
		x = &pixels{pool: p, block: k, room: n}
		p.mu.Lock()
		p.out++
		p.mu.Unlock()
	}
	x.users.Store(1)
	return x, nil
}

// load brings the samples of a surface whose picture is done to memory that the
// app can read. d.mu is locked.
func (d *Decoder) load(x *surface) error {
	if x.mem != nil {
		return nil
	}
	if d.err != nil {
		return d.err
	}
	err := d.copyOut(x)
	if errors.Is(err, chelper.ErrEnded) {
		return d.fail(err)
	}
	return err
}

func (d *Decoder) copyOut(x *surface) error {
	s := x.s
	if s.image.ImageId == invalidID && !s.derive {
		if err := d.newImage(s); err != nil {
			return err
		}
	}
	if !s.derive {
		err := d.read(x, func(q *calls, _ ptr) {
			q.call(d.va.GetImage, d.display, uint64(x.id), 0, 0, uint64(s.extent.X), uint64(s.extent.Y), uint64(s.image.ImageId))
		}, s.image)
		var refused *statusError
		if err == nil || !errors.As(err, &refused) {
			return err
		}
		s.derive = true
	}
	return d.read(x, func(q *calls, ip ptr) { q.call(d.va.DeriveImage, d.display, uint64(x.id), uint64(ip)) }, imageInfo{})
}

// newImage makes the image that the surfaces of s are copied to.
func (d *Decoder) newImage(s *session) error {
	b := d.b
	b.Reset()
	fp, f := chelper.New[imageFormat](b)
	*f = imageFormat{Fourcc: s.config.fourcc, ByteOrder: lsbFirst, BitsPerPixel: 12}
	if s.bits > 8 {
		f.BitsPerPixel = 24
	}
	ip, i := chelper.New[imageInfo](b)
	i.ImageId = invalidID
	q := calls{b: b}
	q.call(d.va.CreateImage, d.display, uint64(fp), uint64(s.extent.X), uint64(s.extent.Y), uint64(ip))
	if err := d.run(4 * s.extent.X * s.extent.Y); err != nil {
		return err
	}
	if q.err() != nil {
		s.derive = true
		return nil
	}
	s.image = *i
	return nil
}

// read copies the samples of x from an image that get fills, or makes at the
// address it is given if v is zero.
func (d *Decoder) read(x *surface, get func(*calls, ptr), v imageInfo) error {
	b := d.b
	b.Reset()
	derived := v == imageInfo{}
	q := calls{b: b}
	ip, i := chelper.New[imageInfo](b)
	i.ImageId, i.Buf = invalidID, invalidID
	if !derived {
		*i = v
	}
	get(&q, ip)
	size := 4 * x.s.extent.X * x.s.extent.Y
	if derived {
		if err := d.run(size); err != nil {
			return err
		}
		if err := q.err(); err != nil {
			return err
		}
		v = *i
		defer func() { d.destroy(d.va.DestroyImage, v.ImageId) }()
	}
	pp, at := chelper.New[uint64](b)
	q.call(d.va.MapBuffer, d.display, uint64(v.Buf), uint64(pp))
	if err := d.run(size); err != nil {
		return err
	}
	from := *at
	if err := q.err(); err != nil {
		if from != 0 { // mapped, but without the picture
			b.Call(d.va.UnmapBuffer, d.display, uint64(v.Buf))
			if err := d.run(0); err != nil {
				return err
			}
		}
		return err
	}
	planes, n, err := x.s.layout(&v)
	var mem *pixels
	if err == nil && from == 0 {
		err = errors.New("the driver mapped nothing")
	}
	if err == nil {
		mem, err = d.memory(n)
	}
	if err == nil {
		mem.planes = planes
		b.Call(d.p.Memcpy(), uint64(mem.block.Ptr), from, uint64(n))
	}
	b.Call(d.va.UnmapBuffer, d.display, uint64(v.Buf))
	if e := d.run(n); err == nil && e != nil {
		err = e
		mem.release()
	}
	if err == nil {
		x.mem = mem
	}
	return err
}

// layout says where the planes are in an image, and how much of it has them.
func (s *session) layout(v *imageInfo) (planes [2]plane, size int, err error) {
	if v.Format.Fourcc != s.config.fourcc || v.NumPlanes < 2 {
		return planes, 0, fmt.Errorf("the driver gave an image of another format, %#x", v.Format.Fourcc)
	}
	row := s.extent.X
	if s.bits > 8 {
		row *= 2
	}
	// Whatever the driver does, nothing is read beyond what it says it has.
	most := min(int64(v.DataSize), 8*int64(row)*int64(s.extent.Y)+1<<22)
	for i := range planes {
		p := plane{int(v.Offsets[i]), int(v.Pitches[i]), s.extent.Y >> i}
		end := int64(p.offset) + int64(p.stride)*int64(p.rows)
		if p.stride < row || end > most {
			return planes, 0, fmt.Errorf("the driver gave an image of %d bytes with rows of %d bytes", v.DataSize, p.stride)
		}
		planes[i], size = p, max(size, int(end))
	}
	return planes, size, nil
}

// With Options.KeepOnCard a surface itself goes to the renderer of
// radui/gfx/gpu, as a dma-buf. If somebody wants the samples after all, load
// brings them.

// maxLent is how many frames stay on the card at once. Each keeps the decoder
// from using its surface again. Nobody shows more at once; the next ones are
// copied.
const maxLent = 24

// canKeep reports whether the card that decodes is the one that draws.
func (d *Decoder) canKeep() bool {
	on := vidframe.DrawsOn.Load()
	return d.o.KeepOnCard && on != nil && on.Node != 0 && on.Node == d.node
}

var shareNumbers atomic.Uint64

// The formats of the planes, from drm_fourcc.h: the first sample of a pair is in
// the lower bits.
const (
	drmR8, drmGR88     = 'R' | '8'<<8 | ' '<<16 | ' '<<24, 'G' | 'R'<<8 | '8'<<16 | '8'<<24
	drmR16, drmGR1616  = 'R' | '1'<<8 | '6'<<16 | ' '<<24, 'G' | 'R'<<8 | '3'<<16 | '2'<<24
	drmModifierInvalid = 1<<56 - 1
)

// export makes the descriptors of x for other programs. It reports false if the
// driver doesn't go along.
func (d *Decoder) export(x *surface) (bool, error) {
	on := vidframe.DrawsOn.Load()
	if on == nil || on.Node != d.node {
		return false, nil
	}
	if x.shared != nil {
		x.shared.Card = on.Card
		return true, nil
	}
	b := d.b
	b.Reset()
	dp, v := chelper.New[primeDescriptor](b)
	q := calls{b: b}
	q.call(d.va.ExportSurfaceHandle, d.display, uint64(x.id), memoryDRMPrime2, exportReadOnly|exportSeparateLayers, uint64(dp))
	if err := d.run(0); err != nil {
		return false, err
	}
	if q.err() != nil {
		return false, nil
	}
	n := min(int(v.NumObjects), len(v.Objects))
	sent := make([]*chelper.FD, n)
	for i := range sent {
		sent[i] = b.SendFD(dp + ptr(unsafe.Offsetof(v.Objects)) + ptr(uintptr(i)*unsafe.Sizeof(v.Objects[0])))
	}
	got := *v
	if err := d.run(0); err != nil {
		return false, err
	}
	for _, s := range sent {
		fd, err := s.Take()
		if err != nil {
			return false, err
		}
		x.fds = append(x.fds, fd)
	}
	sh := &vidframe.Shared{ID: shareNumbers.Add(1), Sizes: [2]image.Point{x.s.extent, x.s.extent.Div(2)}, Card: on.Card, Buffers: new([2]vidframe.DMABuf)}
	formats := [2]uint32{drmR8, drmGR88}
	if x.s.bits > 8 {
		formats = [2]uint32{drmR16, drmGR1616}
	}
	ok := got.NumLayers == 2
	for i := range sh.Buffers {
		l := &got.Layers[i]
		k := int(l.ObjectIndex[0])
		// A plane with a second part has compression, for which a renderer
		// needs more than this.
		if ok = ok && l.NumPlanes == 1 && l.DrmFormat == formats[i] && k < n && x.fds[k] >= 0; !ok {
			break
		}
		o := &got.Objects[k]
		sh.Buffers[i] = vidframe.DMABuf{FD: x.fds[k], Size: uint64(o.Size), Offset: uint64(l.Offset[0]), Pitch: uint64(l.Pitch[0]), Modifier: o.DrmFormatModifier}
		ok = o.DrmFormatModifier != drmModifierInvalid && l.Offset[0] < o.Size && l.Pitch[0] > 0
	}
	if !ok {
		x.closeFDs()
		return false, nil
	}
	x.shared = sh
	return true, nil
}

// lent has the frames whose samples are on the card.
var lent sync.Map // weak.Pointer[video.Frame] -> *lending

// lending is a frame's share of its surface.
type lending struct {
	x      *surface
	shared vidframe.Shared
}

// SharedOf returns the memory that a frame has on the card.
func SharedOf(f *video.Frame) (vidframe.Shared, bool) {
	v, ok := lent.Load(weak.Make(f))
	if !ok {
		return vidframe.Shared{}, false
	}
	return v.(*lending).shared, true
}

// give makes f the owner of one use of x, until its Release or until the garbage
// collector finds that nobody has it.
func give(f *video.Frame, x holder) {
	x.retain()
	key := weak.Make(f)
	back := func(x holder) {
		if v, ok := x.(*surface); ok {
			lent.Delete(key)
			v.pool.lent.Add(-1)
		}
		x.release()
	}
	c := runtime.AddCleanup(f, back, x)
	f.OnRelease = func(f *video.Frame) {
		c.Stop()
		f.OnRelease = nil
		back(x)
	}
}

// loadLent brings the samples of all frames that are out, since nobody can do it
// when the decoder is closed. Others may release them meanwhile.
func (d *Decoder) loadLent() {
	var xs []*surface
	lent.Range(func(_, v any) bool {
		if x := v.(*lending).x; x.pool == d.pool && !slices.Contains(xs, x) && x.hold() {
			xs = append(xs, x)
		}
		return true
	})
	defer func() {
		for _, x := range xs {
			x.release()
		}
	}()
	for _, x := range xs {
		if d.load(x) != nil && d.err != nil {
			return
		}
	}
}
