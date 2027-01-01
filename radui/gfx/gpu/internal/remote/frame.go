//go:build linux || windows || (darwin && arm64)

package remote

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// numStreams is how many streams a frame has: instances, paints and texels.
const numStreams = 3

// The most bytes that the instances and the paints may have on any card.
const maxStream = 128 << 20

func streams(f *device.Frame) [numStreams]*device.Stream {
	return [...]*device.Stream{&f.Instances, &f.Paints, &f.Texels}
}

// block is memory that the app and the helper share. Its number is never
// used again.
type block struct {
	id  uint32
	mem *memory
}

// frame is the client's part of a [device.Frame]. Its streams are in blocks,
// so it is used again only when the card is done.
type frame struct {
	d      *Device
	f      *device.Frame
	taken  bool // with the caller
	blocks [numStreams]*block
	old    []*block  // what the streams have outgrown
	err    error     // no memory for a stream
	small  int       // frames in a row that needed little of the memory
	back   time.Time // when it was last put back
}

// grow is a stream's Grow. The frame is the caller's then.
func (f *frame) grow(stream, n int) []byte {
	b, err := f.d.newBlock(n)
	if f.blocks[stream] != nil {
		f.old = append(f.old, f.blocks[stream]) // the stream has yet to copy from it
	}
	f.blocks[stream] = b
	if err != nil {
		f.err = fmt.Errorf("remote: no memory for %d bytes of a frame: %w", n, err)
		return make([]byte, n) // Submit reports it
	}
	return b.mem.bytes()
}

// recycle puts the frame back for the next use. The card is done with it.
// d.mu is held.
func (f *frame) recycle() {
	f.taken = false
	need := 0
	for _, s := range streams(f.f) {
		need += s.Len()
	}
	if need > f.held()/16 {
		f.small = 0
	} else {
		f.small++
	}
	f.f.Reset()
	if f.err != nil || f.d.released {
		f.release()
	} else {
		f.releaseOld()
	}
	if f.d.released {
		return
	}
	// The frame that comes back last is used first, so after a while with
	// many frames under way the others only lie there.
	f.back = time.Now()
	f.d.free = append(f.d.free, f)
	for _, r := range f.d.free {
		if r != f {
			r.small++
		}
		if r.small > often && r.held() > large {
			r.release()
		}
	}
	f.d.settle()
}

// settle sees to it that large frames that nobody uses again are given back:
// after a frame with many pictures an app can come to rest, and then no other
// frames follow that would do it. d.mu is held.
func (d *Device) settle() {
	if d.resting == nil && !d.released && slices.ContainsFunc(d.free, func(f *frame) bool { return f.held() > large }) {
		d.resting = time.AfterFunc(d.restIn, d.rest)
	}
}

// rest gives back what large frames hold that weren't used for a while.
func (d *Device) rest() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.resting = nil
	if d.released {
		return
	}
	for _, f := range d.free {
		if f.held() > large && time.Since(f.back) >= d.restIn {
			f.release()
		}
	}
	d.settle()
}

// restAfter is how long a large frame is kept for its next use.
const restAfter = 10 * time.Second

// A frame that held more than large and needed little of it so often gives
// it back.
const large, often = 4 << 20, 100

func (f *frame) held() (n int) {
	for _, s := range streams(f.f) {
		n += s.Cap()
	}
	return n
}

func (f *frame) release() {
	for i, s := range streams(f.f) {
		s.Release()
		f.d.freeBlock(f.blocks[i])
		f.blocks[i] = nil
	}
	f.releaseOld()
	f.err, f.small = nil, 0
}

func (f *frame) releaseOld() {
	for _, b := range f.old {
		f.d.freeBlock(b)
	}
	clear(f.old)
	f.old = f.old[:0]
}

// The kinds of a frame's operations in a message.
const (
	isUpload = iota
	isCopy
	isPass
	isRun
)

// encode writes the frame down. It was checked before.
func (f *frame) encode(b *Body) {
	for i, s := range streams(f.f) {
		if s.Len() == 0 {
			b.U32(0, 0)
		} else {
			b.U32(f.blocks[i].id, uint32(s.Len()))
		}
	}
	b.Int(len(f.f.Early))
	for _, u := range f.f.Early {
		encodeUpload(b, u)
	}
	b.Int(len(f.f.Ops))
	for _, o := range f.f.Ops {
		switch {
		case o.Pass != nil:
			b.U32(isPass)
			encodePass(b, o.Pass)
		case o.Run != nil:
			b.U32(isRun)
			encodeRun(b, o.Run)
		case o.Copy.Dst != nil:
			c := o.Copy
			b.U32(isCopy, number(c.Dst))
			b.Int(c.At.X, c.At.Y)
			b.U32(number(c.Src))
			b.Rect(c.Rect)
		default:
			b.U32(isUpload)
			encodeUpload(b, o.Upload)
		}
	}
}

// number returns the number that a texture has in messages, 0 for none.
func number(t device.Texture) uint32 {
	if t == nil {
		return 0
	}
	return t.(*texture).id
}

func encodeUpload(b *Body, u device.Upload) {
	b.U32(number(u.Texture))
	b.Rect(u.Rect)
	b.Int(u.Offset)
}

func encodePass(b *Body, p *device.Pass) {
	b.U32(number(p.Target), uint32(p.Load))
	b.floats(p.Color[:])
	b.Int(len(p.Draws))
	for i := range p.Draws {
		w := &p.Draws[i]
		b.U32(uint32(w.Shader) | uint32(w.Blend.Src)<<8 | uint32(w.Blend.Dst)<<16)
		for _, t := range w.Textures {
			b.U32(number(t))
		}
		b.Rect(w.Clip)
		b.U32(w.Args[:]...)
		b.Int(w.First, w.Count)
	}
}

// The least bytes that these take in a message.
const (
	uploadSize = 6 * 4
	opSize     = 7 * 4
	drawSize   = (1 + device.Slots + 4 + 6 + 2) * 4
)

// decode fills f, a frame of the driver's, with what a message says. The
// streams are filled already.
func decode(r *Reader, f *device.Frame, texture func(uint32) device.Texture, program func(uint32) device.Program) error {
	upload := func() device.Upload {
		return device.Upload{Texture: texture(r.U32()), Rect: r.Rect(), Offset: r.Int()}
	}
	for range r.count(uploadSize) {
		f.Early = append(f.Early, upload())
	}
	for range r.count(opSize) {
		switch r.U32() {
		case isUpload:
			f.Ops = append(f.Ops, device.Op{Upload: upload()})
		case isCopy:
			dst, at, src := texture(r.U32()), r.Point(), texture(r.U32())
			f.Copy(dst, at, src, r.Rect())
		case isPass:
			target, load := texture(r.U32()), device.Load(r.U32())
			var color [4]float32
			r.floats(color[:])
			p := f.Pass(target, load, color)
			for range r.count(drawSize) {
				p.Draws = append(p.Draws, decodeDraw(r, texture))
			}
		case isRun:
			f.Run(decodeRun(r, texture, program))
		default:
			r.Over = true
		}
	}
	if r.Over || len(r.b) > 0 {
		return errors.New("remote: a frame that makes no sense")
	}
	return nil
}

func decodeDraw(r *Reader, texture func(uint32) device.Texture) device.Draw {
	k := r.U32()
	w := device.Draw{Shader: device.Shader(k), Blend: device.Blend{Src: device.Factor(k >> 8), Dst: device.Factor(k >> 16)}}
	for i := range w.Textures {
		if n := r.U32(); n != 0 {
			w.Textures[i] = texture(n)
		}
	}
	w.Clip = r.Rect()
	for i := range w.Args {
		w.Args[i] = r.U32()
	}
	w.First, w.Count = r.Int(), r.Int()
	return w
}

// texture is a [device.Texture] in the helper.
type texture struct {
	d      *Device
	id     uint32 // never 0, and never used again
	size   image.Point
	format device.Format
	target bool
	freed  bool // guarded by d.mu
}

func (t *texture) Size() image.Point     { return t.size }
func (t *texture) Format() device.Format { return t.format }

func (t *texture) Free() {
	t.d.mu.Lock()
	defer t.d.mu.Unlock()
	t.free()
}

// free is Free for those who hold d.mu.
func (t *texture) free() {
	if !t.freed {
		t.freed = true
		t.d.forget(t)
	}
}

// forget has the helper free a texture. d.mu is held.
func (d *Device) forget(t *texture) {
	var b Body
	b.U32(t.id)
	d.post(opFree, b)
}
