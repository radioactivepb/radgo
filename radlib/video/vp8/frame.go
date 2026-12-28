package vp8

import (
	"sync"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// frame is the state of a frame that is being decoded.
type frame struct {
	d      *Decoder
	packet []byte
	hdr    frameHeader

	mbCols, mbRows int
	mbStride       int // see mb
	mbs            []mbInfo
	blockModes     [][16]uint8 // of the macroblocks with bPred
	vectors        [][16]mv    // of those with splitMV
	above          []nonzero

	quantizers [4]quantizers  // by segment
	levels     [4][4][4]uint8 // by segment, reference frame and class of mode

	refs     [4]reference
	pic      *picture
	result   *decoded
	threads  int
	job      *codec.Job
	progress []codec.Progress // of the rows that are rebuilt
}

// reference is a reference frame of a frame in work.
type reference struct {
	frame *decoded
	pic   *picture // of frame, once it is decoded
}

// sized returns s with n elements that are all zero.
func sized[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	s = s[:n]
	clear(s)
	return s
}

// pools keeps memory that frames need again and again.
type pools struct {
	mu       sync.Mutex
	frames   []*frame
	builders []*builder
	rows     []*mbRow
	pictures []*picture
	outputs  [][]byte // of released frames
}

func take[T any](p *pools, s *[]*T) *T {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(*s)
	if n == 0 {
		return new(T)
	}
	v := (*s)[n-1]
	(*s)[n-1] = nil
	*s = (*s)[:n-1]
	return v
}

func give[T any](p *pools, s *[]*T, v *T) {
	p.mu.Lock()
	*s = append(*s, v)
	p.mu.Unlock()
}

// startFrame prepares the state for a frame, whose header is read.
func (d *Decoder) startFrame(f *frame) {
	s := &d.stream
	f.d = d
	f.mbCols, f.mbRows, f.mbStride = s.mbCols, s.mbRows, s.mbCols+1
	n := f.mbStride * (f.mbRows + 1)
	f.mbs = sized(f.mbs, n)
	if cap(f.blockModes) < n {
		f.blockModes = make([][16]uint8, n)
	}
	f.blockModes = f.blockModes[:n]
	if !f.hdr.key {
		if cap(f.vectors) < n {
			f.vectors = make([][16]mv, n)
		}
		f.vectors = f.vectors[:n]
	}
	f.above = sized(f.above, f.mbCols)
	f.progress = make([]codec.Progress, f.mbRows)
	f.threads = d.threads(s.width, s.height)
	f.job = codec.NewJob()
	f.result = &decoded{done: make(chan struct{}), users: 2}
	f.pic = d.newPicture(f.mbCols, f.mbRows)
	f.setQuantizers()
	f.setLevels()
}

// picture is a set of planes, Y, U and V.
type picture struct{ planes [3]plane }

// plane has the samples of whole macroblocks, w x h, and a border around them
// for intra prediction.
type plane struct {
	pix    []uint16
	stride int
	w, h   int
}

// border is the number of samples to each side of a plane, and there is one
// row above it.
const border = 16

// at is the index of a sample.
func (p *plane) at(x, y int) int { return (y+1)*p.stride + x + border }

// newPicture returns a picture whose samples are not set, from one that isn't
// used any more if there is one that fits.
func (d *Decoder) newPicture(cols, rows int) *picture {
	d.pools.mu.Lock()
	free := d.pools.pictures
	d.pools.pictures = free[:0]
	var p *picture
	for _, f := range free {
		switch {
		case f.planes[0].w != 16*cols || f.planes[0].h != 16*rows: // let it go
		case p == nil:
			p = f
		default:
			d.pools.pictures = append(d.pools.pictures, f)
		}
	}
	clear(free[len(d.pools.pictures):])
	d.pools.mu.Unlock()
	if p != nil {
		return p
	}
	p = new(picture)
	for i := range p.planes {
		size := 16
		if i > 0 {
			size = 8
		}
		w, h := size*cols, size*rows
		q := &p.planes[i]
		*q = plane{stride: w + 2*border, w: w, h: h}
		n := q.stride * (h + 1)
		q.pix = make([]uint16, n+codec.ReadMargin)[:n]
		// What intra prediction finds beside the frame. Nothing changes it.
		fill(q.pix[:q.stride], 127)
		for y := range h {
			q.pix[q.at(-1, y)] = 129
		}
	}
	return p
}

// maxPictures bounds the pictures that are kept for later frames.
const maxPictures = 8

// recycle takes back a picture that nothing uses any more.
func (d *Decoder) recycle(p *picture) {
	d.pools.mu.Lock()
	defer d.pools.mu.Unlock()
	if p != nil && len(d.pools.pictures) < maxPictures {
		d.pools.pictures = append(d.pools.pictures, p)
	}
}

// decoded is a frame that may still be in work: a reference frame of later
// ones, or one to output.
type decoded struct {
	done  chan struct{} // closed when pic or err is set
	pic   *picture
	err   any // what decoding failed with
	users int // see retain
}

// wait waits until the frame is decoded.
func (f *decoded) wait() *picture {
	<-f.done
	return f.pic
}

// retain keeps the frame's memory until one more release.
func (d *Decoder) retain(f *decoded) {
	d.pools.mu.Lock()
	f.users++
	d.pools.mu.Unlock()
}

func (d *Decoder) release(f *decoded) {
	d.pools.mu.Lock()
	f.users--
	unused := f.users == 0
	d.pools.mu.Unlock()
	if unused {
		d.recycle(f.pic)
	}
}

// setRef makes f, which may be nil, a reference frame.
func (d *Decoder) setRef(i int, f *decoded) {
	if f != nil {
		d.retain(f)
	}
	old := d.refs[i]
	d.refs[i] = f
	if old != nil {
		d.release(old)
	}
}
