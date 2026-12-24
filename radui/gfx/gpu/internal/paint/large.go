package paint

import (
	"encoding/binary"
	"hash/maphash"
	"image"
	"math"
	"unsafe"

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

func placeOf(s *gfx.Surface) place {
	return place{uintptr(unsafe.Pointer(unsafe.SliceData(s.Pix))), s.Stride, s.W, s.H}
}

// tilesOf returns the numbers of the tiles that part of a picture touches.
func tilesOf(part image.Rectangle) image.Rectangle {
	return image.Rect(part.Min.X/tileW, part.Min.Y/tileH, (part.Max.X+tileW-1)/tileW, (part.Max.Y+tileH-1)/tileH)
}

// tiles returns the hashes of the tiles numbered in n, row by row. Memory is
// read from front to back, which is much faster than tile by tile.
func (p *Painter) tiles(s *gfx.Surface, n image.Rectangle) []uint64 {
	all := make([]uint64, 0, n.Dx()*n.Dy())
	rows := make([]uint64, n.Dx()*tileH) // of pixels: those of a tile are together
	for ty := n.Min.Y; ty < n.Max.Y; ty++ {
		high := min(tileH, s.H-ty*tileH)
		for y := range high {
			row := s.Pix[(ty*tileH+y)*s.Stride:][:4*s.W]
			for tx := n.Min.X; tx < n.Max.X; tx++ {
				rows[(tx-n.Min.X)*tileH+y] = maphash.Bytes(p.seed, row[4*tx*tileW:min(4*(tx+1)*tileW, len(row))])
			}
		}
		for tx := range n.Dx() {
			all = append(all, hashWords(p.seed, rows[tx*tileH:][:high]))
		}
	}
	return all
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
	usable := func() *picture {
		x := p.places[at]
		// The frame that brings it may be submitted after this one, or
		// never.
		if x == nil || x.by != nil && x.by != c && !c.uploaded[x] {
			return nil
		}
		return x
	}
	p.mu.Lock()
	x := usable()
	p.mu.Unlock()
	if x == nil {
		return nil
	}
	n := tilesOf(part)
	columns := tilesOf(image.Rect(0, 0, s.W, s.H)).Dx()
	for i, h := range p.tiles(s, n) {
		if h != x.tiles[(n.Min.Y+i/n.Dx())*columns+n.Min.X+i%n.Dx()] {
			return nil
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if usable() != x {
		return nil // it went meanwhile
	}
	x.used = p.clock
	return x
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
