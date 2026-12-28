//go:build linux && (amd64 || arm64)

package openh264

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/video"
)

const (
	// library is the name with the version of the interface: the C structs
	// here are those of that one.
	library = "libopenh264.so.8"
	// Before 2.6.0 a video could write outside of the library's memory
	// (CVE-2025-27091).
	minMajor, minMinor = 2, 6

	memorySize = 4 << 30 // address space, not memory
	// ownMemory is what the library may take for itself. The largest pictures
	// that it knows are 14 MB, and it holds 17 of them or a few more.
	ownMemory = 1 << 30
	// maxPacket is more than a picture of the highest level takes.
	maxPacket = 64 << 20
	// The library's own limit is 9216 x 4096 or so; this only keeps sizes
	// that it gives back sane.
	maxSide = 1 << 14
	// maxHeld is how many pictures the library can hold back.
	maxHeld = 16
)

// The C structs of codec_app_def.h and codec_def.h.
type (
	decodingParam struct {
		FileName    uint64
		CPULoad     uint32
		TargetLayer uint8
		_           [3]byte
		Conceal     int32
		ParseOnly   uint8
		_           [3]byte
		PropertyLen uint32
		Bitstream   int32
	}
	bufferInfo struct {
		Status  int32
		_       int32
		In, Out uint64 // time stamps
		Width   int32
		Height  int32
		Format  int32
		Stride  [2]int32
		_       int32
		Planes  [3]uint64
	}
	version struct{ Major, Minor, Revision, Reserved uint32 }
)

// The places in ISVCDecoder's table of functions, as codec_api.h has them.
const (
	fnInitialize = iota
	fnUninitialize
	fnDecodeFrame
	fnDecodeFrameNoDelay
	fnDecodeFrame2
	fnFlushFrame
	fnDecodeParser
	fnDecodeFrameEx
	fnSetOption
	fnGetOption
	fnCount
)

const (
	bitstreamAVC = 0
	// conceal makes the library show what it has of a damaged picture, with
	// the rest from the one before. Without it, it waits for an IDR picture
	// after each fault, which many files have at the beginning only.
	conceal = 4 // ERROR_CON_SLICE_COPY_CROSS_IDR

	optionEndOfStream = 1
	optionTraceLevel  = 9

	// Bits of DECODING_STATE.
	stateFramePending = 0x01
	stateOutOfMemory  = 0x4000
	stateBadCall      = 0x1000 | 0x2000
)

// Options are for [Open]. The zero value is good; the rest is for tests.
type Options struct {
	// Library is loaded in place of the system's.
	Library string
	// Log gets what the library prints.
	Log func(string)
}

// Decoder decodes one stream. One goroutine may use it at a time.
type Decoder struct {
	p       *chelper.Process
	b       *chelper.Batch
	pool    *pool
	table   *chelper.Block // the object's table of functions
	object  uint64
	fn      [fnCount]chelper.Func
	version version
	fresh   bool // nothing has been decoded since the start
	lost    error
	cleanup runtime.Cleanup
}

// Picture is a decoded picture.
type Picture struct {
	// Frame has its size, format, planes and OnRelease set; the rest is up
	// to the caller.
	Frame *video.Frame
	Tag   int64 // of its packet
}

// Open starts a process with the library in it.
func Open(o Options) (d *Decoder, err error) {
	name := o.Library
	if name == "" {
		name = library
	}
	p, err := chelper.Start(chelper.Options{Memory: memorySize, Log: o.Log})
	if err != nil {
		return nil, fmt.Errorf("openh264: %w", err)
	}
	d = &Decoder{p: p, b: p.NewBatch(), pool: &pool{p: p}, fresh: true}
	defer func() {
		if err != nil {
			d.pool.close()
			d = nil
		}
	}()
	lib, err := p.Open(name)
	if err != nil {
		if p.Err() != nil {
			return d, fmt.Errorf("openh264: %w", err)
		}
		return d, fmt.Errorf("%w: %w", ErrMissing, err)
	}
	f, err := lib.Funcs("WelsGetCodecVersionEx", "WelsCreateDecoder")
	if err != nil {
		return d, fmt.Errorf("%w: %w", ErrMissing, err)
	}
	// The C library is looked through too.
	limits, err := lib.Funcs("setrlimit")
	if err != nil {
		return d, fmt.Errorf("openh264: %w", err)
	}
	b := d.b
	const rlimitData = 2
	rp, most := chelper.Slice[uint64](b, 2)
	most[0], most[1] = ownMemory, ownMemory
	limited := b.Call(limits[0], rlimitData, uint64(rp))
	vp, v := chelper.New[version](b)
	b.Call(f[0], uint64(vp))
	if err := b.Run(); err != nil {
		return d, fmt.Errorf("openh264: %w", err)
	}
	if limited.Int32() != 0 {
		return d, errors.New("openh264: the system sets no limit to its memory")
	}
	// Nothing more is asked of an old one.
	d.version = *v
	if d.version != (version{}) && (d.version.Major < minMajor || d.version.Major == minMajor && d.version.Minor < minMinor) {
		return d, fmt.Errorf("%w: %s, and %d.%d is needed", ErrOld, d.Version(), minMajor, minMinor)
	}
	b.Reset()
	op, object := chelper.New[uint64](b)
	created := b.Call(f[1], uint64(op))
	if err := b.Run(); err != nil {
		return d, fmt.Errorf("openh264: %w", err)
	}
	d.object = *object
	if created.Int32() != 0 || d.object == 0 {
		// noopenh264, which Fedora has in its place until the first update,
		// has no decoder.
		return d, fmt.Errorf("%w: %s is only a stand-in for it", ErrMissing, name)
	}
	// A C++ object begins with the address of its class's functions.
	if d.table, err = p.Alloc(8 * fnCount); err != nil {
		return d, fmt.Errorf("openh264: %w", err)
	}
	ap := chelper.Ptr(0)
	ap, _ = chelper.New[uint64](b)
	b.Call(p.Memcpy(), uint64(ap), d.object, 8)
	b.Call(p.Memcpy(), uint64(d.table.Ptr), uint64(0), 8*fnCount).Load(1, ap)
	level := chelper.Ptr(0)
	level, _ = chelper.New[uint32](b)
	if err := b.Run(); err != nil {
		return d, fmt.Errorf("openh264: %w", err)
	}
	for i := range d.fn {
		d.fn[i] = p.FuncAt(fmt.Sprintf("ISVCDecoder's function %d", i), d.table.Ptr+chelper.Ptr(8*i))
	}
	if o.Log == nil {
		b.Call(d.fn[fnSetOption], d.object, optionTraceLevel, uint64(level))
	}
	if err := d.initialize(); err != nil {
		return d, err
	}
	d.cleanup = runtime.AddCleanup(d, (*pool).close, d.pool)
	return d, nil
}

// Version returns the library's version, such as 2.6.0.
func (d *Decoder) Version() string {
	return fmt.Sprintf("%d.%d.%d", d.version.Major, d.version.Minor, d.version.Revision)
}

// initialize also makes the calls that are in the batch already.
func (d *Decoder) initialize() error {
	pp, param := chelper.New[decodingParam](d.b)
	*param = decodingParam{TargetLayer: 0xff, Conceal: conceal, PropertyLen: 8, Bitstream: bitstreamAVC}
	r := d.b.Call(d.fn[fnInitialize], d.object, uint64(pp))
	if err := d.run(); err != nil {
		return err
	}
	if r.Int32() != 0 {
		return d.lose(fmt.Errorf("Initialize returned %d", r.Int32()))
	}
	d.fresh = true
	return nil
}

func (d *Decoder) lose(err error) error {
	if d.lost == nil {
		d.lost = fmt.Errorf("%w: %w", ErrLost, err)
	}
	return d.lost
}

func (d *Decoder) run() error {
	if err := d.b.Run(); err != nil {
		return d.lose(err)
	}
	return nil
}

// Push decodes a packet: the NAL units of one picture, each with a start code
// before it. The first packet, and the first after Drain or Reset, needs the
// parameter sets in it. It returns the picture that is next to be shown, or nil
// if there is none yet. There can be a picture beside an error: one that was
// repaired.
//
// Pictures come in the order shown as far as the library can tell, which is
// wrong for some streams.
func (d *Decoder) Push(data []byte, tag int64) (*Picture, error) {
	if d.lost != nil {
		return nil, d.lost
	}
	if len(data) == 0 {
		return nil, nil
	}
	if len(data) > maxPacket {
		return nil, fmt.Errorf("%w: a packet of %d bytes", ErrData, len(data))
	}
	d.b.Reset()
	d.fresh = false
	ip, info := chelper.New[bufferInfo](d.b)
	info.In = uint64(tag)
	dst, _ := chelper.Slice[uint64](d.b, 3)
	r := d.b.Call(d.fn[fnDecodeFrameNoDelay], d.object, uint64(d.b.Bytes(data)), uint64(len(data)), uint64(dst), uint64(ip))
	if err := d.run(); err != nil {
		return nil, err
	}
	state := r.Int32() &^ stateFramePending
	if state&(stateBadCall|stateOutOfMemory) != 0 {
		return nil, d.lose(fmt.Errorf("the library's state is %#x", state))
	}
	p, err := d.picture(*info)
	if err == nil && state != 0 {
		err = fmt.Errorf("%w: state %#x", ErrData, state)
	}
	return p, err
}

// picture copies what the library has decoded, if anything. info is a copy: the
// other process can write to the original.
func (d *Decoder) picture(info bufferInfo) (*Picture, error) {
	if info.Status != 1 {
		return nil, nil
	}
	w, h := int(info.Width), int(info.Height)
	stride := [3]int{int(info.Stride[0]), int(info.Stride[1]), int(info.Stride[1])}
	const format = video.I420
	if w <= 0 || h <= 0 || w > maxSide || h > maxSide {
		return nil, d.lose(fmt.Errorf("a picture of %d x %d", w, h))
	}
	var at, size [3]int
	total := 0
	for i := range format.Planes() {
		row, rows := format.PlaneSize(i, w, h)
		if stride[i] < row || stride[i] > 2*maxSide {
			return nil, d.lose(fmt.Errorf("rows of %d bytes for a picture %d wide", stride[i], w))
		}
		at[i], size[i] = total, stride[i]*(rows-1)+row
		total += (size[i] + 63) &^ 63
	}
	x, err := d.pool.take(total)
	if err != nil {
		return nil, d.lose(err)
	}
	for i := range format.Planes() {
		d.b.Call(d.p.Memcpy(), uint64(x.block.Ptr)+uint64(at[i]), info.Planes[i], uint64(size[i]))
	}
	if err := d.run(); err != nil {
		x.release()
		return nil, err
	}
	f := &video.Frame{Width: w, Height: h, RenderWidth: w, RenderHeight: h, Format: format}
	for i := range format.Planes() {
		f.Planes[i] = x.block.Data[at[i]:][:size[i]:size[i]]
		f.Stride[i] = stride[i]
	}
	x.give(f)
	return &Picture{f, int64(info.Out)}, nil
}

// Drain returns the pictures that are left. The next packet is the beginning of
// a stream: the library leaks the pictures that it gives out here until it
// begins anew.
func (d *Decoder) Drain() ([]*Picture, error) {
	if d.lost != nil {
		return nil, d.lost
	}
	if d.fresh {
		return nil, nil
	}
	var out []*Picture
	d.b.Reset()
	yes, v := chelper.New[int32](d.b)
	*v = 1
	d.b.Call(d.fn[fnSetOption], d.object, optionEndOfStream, uint64(yes))
	for range maxHeld + 1 {
		ip, info := chelper.New[bufferInfo](d.b)
		dst, _ := chelper.Slice[uint64](d.b, 3)
		d.b.Call(d.fn[fnFlushFrame], d.object, uint64(dst), uint64(ip))
		if err := d.run(); err != nil {
			return out, err
		}
		p, err := d.picture(*info)
		if err != nil {
			return out, err
		}
		if p == nil {
			break
		}
		out = append(out, p)
		d.b.Reset()
	}
	return out, d.Reset()
}

// Reset forgets the stream. The next packet is the beginning of one.
func (d *Decoder) Reset() error {
	if d.lost != nil || d.fresh {
		return d.lost
	}
	d.b.Reset()
	d.b.Call(d.fn[fnUninitialize], d.object)
	return d.initialize()
}

// Close ends the process. Pictures that were given out stay.
func (d *Decoder) Close() {
	d.cleanup.Stop()
	if d.lost == nil {
		d.lost = fmt.Errorf("%w: it was closed", ErrLost)
	}
	d.pool.close()
}

// pixels is shared memory for one picture.
type pixels struct {
	pool  *pool
	block *chelper.Block
	size  int
}

// pool has the memory of pictures that were given back, and counts those that
// are out: the last of them may come back long after the decoder was closed.
type pool struct {
	p *chelper.Process

	mu     sync.Mutex
	free   []*pixels
	out    int
	closed bool
}

func (p *pool) take(size int) (*pixels, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, errors.New("the decoder is closed")
	}
	for len(p.free) > 0 {
		x := p.free[len(p.free)-1]
		p.free = p.free[:len(p.free)-1]
		if x.size == size {
			p.out++
			return x, nil
		}
		x.block.Free() // the size of the video has changed
	}
	k, err := p.p.Alloc(size)
	if err != nil {
		return nil, err
	}
	p.out++
	return &pixels{p, k, size}, nil
}

// release may be called from any goroutine.
func (x *pixels) release() {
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

// give makes f the owner of x until its Release, or until the garbage collector
// finds that nobody has it.
func (x *pixels) give(f *video.Frame) {
	var done atomic.Bool
	c := runtime.AddCleanup(f, (*pixels).release, x)
	f.OnRelease = func(*video.Frame) {
		if !done.Swap(true) {
			c.Stop()
			x.release()
		}
	}
}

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
