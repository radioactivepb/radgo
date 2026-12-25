package paint

import (
	"encoding/binary"
	"hash/maphash"
	"image"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"git.radon.win/radon/radgo/internal/frozen"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// Only the contents of a picture tell whether the card has it, but reading
// all of a large one takes milliseconds, and an app that repaints a text
// cursor on its background picture needs a few pixels of it. So a large
// picture has a hash for each of its tiles, and the painter remembers from
// where in memory it came. A picture that is at the same place again is the
// one on the card as far as the hashes of its tiles are the same, and only
// the tiles that are drawn matter. The place is no more than a hint where
// to look.
//
// A picture of any size that the app has frozen (Surface.Freeze) isn't read
// again at all, once all of it was.
const (
	largePicture = 1 << 16 // pixels
	tileW, tileH = 256, 32
	mostPlaces   = 1024
)

// place is where the pixels of a Surface are. It holds no pointer, which
// would keep them there.
type place struct {
	first        uintptr
	stride, w, h int
}

// placed is a picture that was at a place.
type placed struct {
	*picture
	frozen uint64 // frozen.Of when all of it was read
}

func placeOf(s *gfx.Surface) place {
	return place{uintptr(unsafe.Pointer(unsafe.SliceData(s.Pix))), s.Stride, s.W, s.H}
}

// tilesOf returns the numbers of the tiles that part of a picture touches.
func tilesOf(part image.Rectangle) image.Rectangle {
	return image.Rect(part.Min.X/tileW, part.Min.Y/tileH, (part.Max.X+tileW-1)/tileW, (part.Max.Y+tileH-1)/tileH)
}

// Reading a picture that fills a 4K window takes one core longer than the
// rest of the frame. Several get more out of the memory, up to about this
// many.
const (
	mostReaders = 4
	readerShare = 1 << 18 // pixels that are worth another reader
)

// tiles returns the hashes of the tiles numbered in n, row by row. The rows
// of a large part are shared out among several goroutines.
func (p *Painter) tiles(s *gfx.Surface, n image.Rectangle) []uint64 {
	all := make([]uint64, n.Dx()*n.Dy())
	if len(all) == 0 {
		return all
	}
	// A Surface with too few pixels panics here, where the app can recover.
	_ = s.Pix[(min(n.Max.Y*tileH, s.H)-1)*s.Stride+4*s.W-1]
	readers := min(len(all)*tileW*tileH/readerShare+1, mostReaders, n.Dy(), runtime.GOMAXPROCS(0))
	var next atomic.Int32
	read := func() {
		rows := make([]uint64, n.Dx()*tileH)
		for {
			i := int(next.Add(1)) - 1
			if i >= n.Dy() {
				return
			}
			p.tileRow(all[i*n.Dx():][:n.Dx()], rows, s, n.Min.X, n.Min.Y+i)
		}
	}
	var wg sync.WaitGroup
	for range readers - 1 {
		wg.Add(1)
		go func() { defer wg.Done(); read() }()
	}
	read()
	wg.Wait()
	return all
}

// tileRow sets to to the hashes of the tiles from tx on in the row ty of
// tiles. Memory is read from front to back, which is much faster than tile by
// tile. The slice rows is for the hashes of the rows of pixels, those of a
// tile together.
func (p *Painter) tileRow(to, rows []uint64, s *gfx.Surface, tx, ty int) {
	high := min(tileH, s.H-ty*tileH)
	for y := range high {
		row := s.Pix[(ty*tileH+y)*s.Stride:][:4*s.W]
		for i := range to {
			at := 4 * (tx + i) * tileW
			rows[i*tileH+y] = maphash.Bytes(p.seed, row[at:min(at+4*tileW, len(row))])
		}
	}
	for i := range to {
		to[i] = hashWords(p.seed, rows[i*tileH:][:high])
	}
}

func hashWords(seed maphash.Seed, words []uint64) uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	var b [8]byte
	for _, w := range words {
		binary.LittleEndian.PutUint64(b[:], w)
		h.Write(b[:])
	}
	return h.Sum64()
}

// placed returns the picture on the card that was last at the place of s,
// if c's frame can use it and it has the same pixels in part, or nil.
func (p *Painter) placed(c *Canvas, s *gfx.Surface, part image.Rectangle) *picture {
	at := placeOf(s)
	usable := func() (*picture, uint64) {
		y := p.places[at]
		x := y.picture
		// The frame that brings it may be submitted after this one, or
		// never.
		if x == nil || x.by != nil && x.by != c && !c.uploaded[x] {
			return nil, 0
		}
		return x, y.frozen
	}
	use := func(x *picture) *picture {
		if x.used = p.clock; x.page != nil {
			x.page.used = p.clock
		}
		return x
	}
	p.mu.Lock()
	x, promise := usable()
	if now := frozen.Of(s); x == nil || now != 0 {
		defer p.mu.Unlock()
		if x == nil || now != promise {
			return nil // to be read as a whole, for the next time
		}
		return use(x)
	}
	p.mu.Unlock()
	n := tilesOf(part)
	columns := tilesOf(image.Rect(0, 0, s.W, s.H)).Dx()
	for i, h := range p.tiles(s, n) {
		if h != x.tiles[(n.Min.Y+i/n.Dx())*columns+n.Min.X+i%n.Dx()] {
			return nil
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if y, _ := usable(); y != x {
		return nil // it went meanwhile
	}
	return use(x)
}

// sampledPart returns the pixels of an image of the size that can be read
// when box is painted with it through m, from device to image pixels, or
// some more. It isn't empty.
func sampledPart(m gfx.Affine, kind uint32, box image.Rectangle, size image.Point) image.Rectangle {
	x0, y0 := float64(box.Min.X)+0.5, float64(box.Min.Y)+0.5
	x1, y1 := float64(box.Max.X)-0.5, float64(box.Max.Y)-0.5
	axis := func(a, b, c float64, n int, tile bool) (int, int) {
		lo := min(a*x0, a*x1) + min(b*y0, b*y1) + c
		hi := max(a*x0, a*x1) + max(b*y0, b*y1) + c
		const most = 1 << 30
		if !(lo > -most && hi < most) {
			return 0, n
		}
		// A smooth sample reads half a pixel to both sides. One pixel more
		// is for what the shader rounds.
		from, to := int(math.Floor(lo))-2, int(math.Floor(hi))+3
		if tile && kind&clampEdges == 0 {
			if to-from >= n {
				return 0, n
			}
			k := from % n
			if k < 0 {
				k += n
			}
			if from, to = k, to-from+k; to > n {
				return 0, n
			}
			return from, to
		}
		// Outside of it are the edge's pixels or nothing. Reading none
		// counts as reading the edge.
		from, to = min(max(from, 0), n-1), min(max(to, 1), n)
		return from, to
	}
	u0, u1 := axis(m.A, m.C, m.E, size.X, kind&tileX != 0)
	v0, v1 := axis(m.B, m.D, m.F, size.Y, kind&tileY != 0)
	return image.Rect(u0, v0, u1, v1)
}
