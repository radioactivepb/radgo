package device

import (
	"image"
	"unsafe"
)

// Frame is a list of operations and the data for them. The operations are
// carried out in order, except uploads marked early.
type Frame struct {
	// Instances and Paints are storage buffers for the shaders. A shader
	// finds its instances by their number and paints by one that the
	// instance holds.
	Instances, Paints Stream
	// Texels is the data of the uploads.
	Texels Stream

	Early []Upload // carried out first
	Ops   []Op

	Private any // the device's

	passes []*Pass // for use again
	used   int
}

// Reset empties the frame.
func (f *Frame) Reset() {
	f.Instances.n, f.Paints.n, f.Texels.n = 0, 0, 0
	clear(f.Early)
	clear(f.Ops)
	f.Early, f.Ops = f.Early[:0], f.Ops[:0]
	for _, p := range f.passes[:f.used] {
		clear(p.Draws)
		*p = Pass{Draws: p.Draws[:0]}
	}
	f.used = 0
}

// Op is an operation: a pass, a copy or an upload, the first of them that
// isn't zero.
type Op struct {
	Pass   *Pass
	Copy   Copy
	Upload Upload
}

// Upload copies pixels from Texels to a texture.
type Upload struct {
	Texture Texture
	Rect    image.Rectangle
	Offset  int // in Texels; the rows follow each other without gaps
}

// Copy copies pixels between two textures of one format, or inside one if
// the areas don't overlap.
type Copy struct {
	Dst  Texture
	At   image.Point
	Src  Texture
	Rect image.Rectangle
}

// Pass draws on a texture.
type Pass struct {
	Target Texture
	Load   Load
	Color  [4]float32 // for Clear: red, green, blue, alpha; premultiplied
	Draws  []Draw
}

// Upload adds an upload to r of t and returns the memory for its pixels:
// rows of r.Dx() pixels without gaps. The caller fills it before the next
// call on the frame. An early upload is done before everything else in
// the frame, so it doesn't interrupt a pass. No operation before this one
// may use that part of the texture, and no other early upload.
func (f *Frame) Upload(t Texture, r image.Rectangle, early bool) []byte {
	at, b := f.Texels.Append(r.Dx() * r.Dy() * t.Format().Size())
	u := Upload{t, r, at}
	if early {
		f.Early = append(f.Early, u)
	} else {
		f.Ops = append(f.Ops, Op{Upload: u})
	}
	return b
}

// Copy adds a copy.
func (f *Frame) Copy(dst Texture, at image.Point, src Texture, r image.Rectangle) {
	f.Ops = append(f.Ops, Op{Copy: Copy{dst, at, src, r}})
}

// Pass begins a pass. Draws are added to its Draws. The pass is good until
// the frame is submitted or dropped.
func (f *Frame) Pass(target Texture, load Load, color [4]float32) *Pass {
	if f.used == len(f.passes) {
		f.passes = append(f.passes, new(Pass))
	}
	p := f.passes[f.used]
	f.used++
	p.Target, p.Load, p.Color = target, load, color
	f.Ops = append(f.Ops, Op{Pass: p})
	return p
}

// Stream is memory that the graphics card will see. It grows as needed.
type Stream struct {
	buf []byte
	n   int
	// Grow returns memory of at least n bytes. The stream copies what it
	// has into it and doesn't use the old memory again.
	Grow func(n int) []byte
}

// Set has the stream hold the first n bytes of b, and grow into the rest.
func (s *Stream) Set(b []byte, n int) { s.buf, s.n = b, n }

// Release empties the stream and forgets its memory.
func (s *Stream) Release() { s.buf, s.n = nil, 0 }

// Set has the stream hold the first n bytes of b, which is the stream's
// memory from then on.
func (s *Stream) Set(b []byte, n int) { s.buf, s.n = b, n }

// Len returns the bytes in use.
func (s *Stream) Len() int { return s.n }

// Cap returns the bytes that it holds memory for.
func (s *Stream) Cap() int { return len(s.buf) }

// Append adds n bytes, whose contents are undefined, and returns their
// offset, a multiple of 4. They are good until the next Append.
func (s *Stream) Append(n int) (int, []byte) {
	at := (s.n + 3) &^ 3
	if at+n > len(s.buf) {
		var b []byte
		if size := max(at+n, 2*len(s.buf), 1<<16); s.Grow != nil {
			b = s.Grow(size)
		} else {
			b = make([]byte, size)
		}
		copy(b, s.buf[:s.n])
		s.buf = b
	}
	s.n = at + n
	return at, s.buf[at:s.n:s.n]
}

// Add adds values whose size is a multiple of 4 and returns the number of
// the first one, counted in values. A stream holds values of one size.
func Add[T any](s *Stream, v ...T) int {
	if len(v) == 0 {
		return 0
	}
	size := int(unsafe.Sizeof(v[0]))
	at, b := s.Append(size * len(v))
	copy(b, unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(v))), size*len(v)))
	return at / size
}

// Part is a texture of which the part From is shown at At in a window.
type Part struct {
	Texture Texture
	From    image.Rectangle
	At      image.Point
}

// Bytes returns what the stream holds. It is good until the next Append.
func (s *Stream) Bytes() []byte { return s.buf[:s.n:s.n] }
