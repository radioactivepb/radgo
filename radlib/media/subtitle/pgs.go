package subtitle

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"time"
)

// Segment types of PGS (the "HDMV presentation graphics" of Blu-ray).
const (
	pgsPalette     = 0x14
	pgsObject      = 0x15
	pgsComposition = 0x16
	pgsWindow      = 0x17
	pgsEnd         = 0x80
)

const (
	maxObjects     = 64
	maxObjectBytes = 16 << 20
	maxPlaced      = 16
)

type pgsImage struct {
	w, h int
	rle  []byte
	size int // of rle when complete
}

type placed struct {
	object int
	x, y   int
	forced bool
	crop   image.Rectangle // empty: all of the object
}

// pgs holds what the segments of one epoch have said so far.
type pgs struct {
	objects  map[int]*pgsImage
	held     int // bytes of objects
	palettes map[int]*[256][4]byte

	// The composition that the next end segment shows.
	set           bool
	start         time.Duration
	width, height int
	palette       int
	places        []placed
}

// decode takes segments, each a type, a length and data, and returns a
// Screen at each end segment.
func (g *pgs) decode(b []byte, at time.Duration) ([]Screen, error) {
	var out []Screen
	pixels := maxPixels // of all Screens of these segments
	for len(b) >= 3 {
		typ, n := b[0], int(binary.BigEndian.Uint16(b[1:]))
		if n > len(b)-3 {
			return out, fmt.Errorf("%w: PGS segment cut short", ErrFormat)
		}
		s := b[3 : 3+n]
		b = b[3+n:]
		var err error
		switch typ {
		case pgsComposition:
			err = g.composition(s, at)
		case pgsPalette:
			err = g.setPalette(s)
		case pgsObject:
			err = g.object(s)
		case pgsEnd:
			if !g.set {
				continue
			}
			g.set = false
			screen, e := g.render(&pixels)
			if e != nil {
				return out, e
			}
			if len(out) >= 64 {
				return out, fmt.Errorf("%w: screens in one packet", ErrTooLarge)
			}
			out = append(out, screen)
		}
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

func (g *pgs) composition(s []byte, at time.Duration) error {
	if len(s) < 11 {
		return fmt.Errorf("%w: PGS composition", ErrFormat)
	}
	g.width, g.height = int(binary.BigEndian.Uint16(s)), int(binary.BigEndian.Uint16(s[2:]))
	if s[7]&0xc0 != 0 { // an epoch or an acquisition point stands alone
		g.objects, g.palettes, g.held = nil, nil, 0
	}
	g.set, g.start, g.palette = true, at, int(s[9])
	g.places = g.places[:0]
	n := int(s[10])
	s = s[11:]
	for range n {
		if len(s) < 8 || len(g.places) >= maxPlaced {
			return fmt.Errorf("%w: PGS composition objects", ErrFormat)
		}
		p := placed{
			object: int(binary.BigEndian.Uint16(s)), forced: s[3]&0x40 != 0,
			x: int(binary.BigEndian.Uint16(s[4:])), y: int(binary.BigEndian.Uint16(s[6:])),
		}
		cropped := s[3]&0x80 != 0
		s = s[8:]
		if cropped {
			if len(s) < 8 {
				return fmt.Errorf("%w: PGS cropping", ErrFormat)
			}
			x, y := int(binary.BigEndian.Uint16(s)), int(binary.BigEndian.Uint16(s[2:]))
			p.crop = image.Rect(x, y, x+int(binary.BigEndian.Uint16(s[4:])), y+int(binary.BigEndian.Uint16(s[6:])))
			s = s[8:]
		}
		g.places = append(g.places, p)
	}
	return nil
}

func (g *pgs) setPalette(s []byte) error {
	if len(s) < 2 {
		return fmt.Errorf("%w: PGS palette", ErrFormat)
	}
	if g.palettes == nil {
		g.palettes = map[int]*[256][4]byte{}
	}
	p := g.palettes[int(s[0])]
	if p == nil {
		if len(g.palettes) >= maxObjects {
			return fmt.Errorf("%w: PGS palettes", ErrTooLarge)
		}
		p = new([256][4]byte)
		g.palettes[int(s[0])] = p
	}
	// Entries are kept as Y, Cb, Cr, alpha.
	for s = s[2:]; len(s) >= 5; s = s[5:] {
		p[s[0]] = [4]byte{s[1], s[3], s[2], s[4]}
	}
	return nil
}

func (g *pgs) object(s []byte) error {
	if len(s) < 4 {
		return fmt.Errorf("%w: PGS object", ErrFormat)
	}
	id, flags := int(binary.BigEndian.Uint16(s)), s[3]
	s = s[4:]
	o := g.objects[id]
	if flags&0x80 != 0 { // the first piece
		if len(s) < 7 {
			return fmt.Errorf("%w: PGS object", ErrFormat)
		}
		size := int(s[0])<<16 | int(s[1])<<8 | int(s[2]) - 4
		w, h := int(binary.BigEndian.Uint16(s[3:])), int(binary.BigEndian.Uint16(s[5:]))
		if size < 0 || w < 1 || h < 1 || w > maxSide || h > maxSide {
			return fmt.Errorf("%w: a PGS object of %dx%d", ErrFormat, w, h)
		}
		if g.objects == nil {
			g.objects = map[int]*pgsImage{}
		}
		if o != nil {
			g.held -= len(o.rle)
		} else if len(g.objects) >= maxObjects {
			return fmt.Errorf("%w: PGS objects", ErrTooLarge)
		}
		o = &pgsImage{w: w, h: h, size: size}
		g.objects[id] = o
		s = s[7:]
	}
	if o == nil {
		return nil // the start was before a seek
	}
	if len(o.rle)+len(s) > o.size {
		s = s[:o.size-len(o.rle)]
	}
	if g.held += len(s); g.held > maxObjectBytes {
		return fmt.Errorf("%w: PGS objects", ErrTooLarge)
	}
	o.rle = append(o.rle, s...)
	return nil
}

// render draws the composition. It takes the pixels it needs from left.
func (g *pgs) render(left *int) (Screen, error) {
	out := Screen{Start: g.start, Width: g.width, Height: g.height}
	palette := g.palettes[g.palette]
	if palette == nil {
		return out, nil
	}
	// The colors of this palette as they are shown.
	var colors [256][4]byte
	for i, c := range palette {
		if c[3] != 0 {
			r, gr, b := yuv(c[0], c[1], c[2], g.height > 576)
			colors[i] = [4]byte{r, gr, b, c[3]}
		}
	}
	for _, p := range g.places {
		o := g.objects[p.object]
		if o == nil {
			continue
		}
		area := image.Rect(0, 0, o.w, o.h)
		if !p.crop.Empty() {
			area = area.Intersect(p.crop)
		}
		if area.Empty() {
			continue
		}
		if *left -= o.w * o.h; *left < 0 {
			return out, fmt.Errorf("%w: too many pixels in one packet", ErrTooLarge)
		}
		img := image.NewNRGBA(image.Rect(0, 0, o.w, o.h))
		pgsRLE(img, o.rle, &colors)
		if area != img.Rect {
			cut := image.NewNRGBA(image.Rect(0, 0, area.Dx(), area.Dy()))
			for y := range area.Dy() {
				copy(cut.Pix[y*cut.Stride:], img.Pix[img.PixOffset(area.Min.X, area.Min.Y+y):][:area.Dx()*4])
			}
			img = cut
		}
		out.Pictures = append(out.Pictures, Picture{X: p.x, Y: p.y, Image: img, Forced: p.forced})
	}
	return out, nil
}

// pgsRLE draws an object: runs of palette entries, each line ended by a run
// of length 0.
func pgsRLE(img *image.NRGBA, b []byte, colors *[256][4]byte) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	x, y := 0, 0
	for len(b) > 0 && y < h {
		n, c := 1, b[0]
		b = b[1:]
		if c == 0 {
			if len(b) == 0 {
				return
			}
			f := b[0]
			b = b[1:]
			if f == 0 {
				x, y = 0, y+1
				continue
			}
			n = int(f & 0x3f)
			if f&0x40 != 0 {
				if len(b) == 0 {
					return
				}
				n = n<<8 | int(b[0])
				b = b[1:]
			}
			if f&0x80 != 0 {
				if len(b) == 0 {
					return
				}
				c = b[0]
				b = b[1:]
			}
		}
		n = min(n, w-x)
		if v := colors[c]; v[3] != 0 {
			row := img.Pix[y*img.Stride+x*4:][:n*4]
			for i := 0; i < len(row); i += 4 {
				copy(row[i:], v[:])
			}
		}
		x += n
	}
}

// SUPReader reads a .sup file, which is a PGS track on its own.
//
// Experimental: new in 1.3.
type SUPReader struct {
	r    *bufio.Reader
	g    pgs
	next []Screen
	err  error
	buf  []byte
}

// NewSUPReader returns a reader of the .sup file that r gives.
//
// Experimental: new in 1.3.
func NewSUPReader(r io.Reader) *SUPReader {
	return &SUPReader{r: bufio.NewReader(r)}
}

// Next returns the next Screen, with its End set from the one after it, or
// io.EOF.
func (s *SUPReader) Next() (Screen, error) {
	for len(s.next) < 2 && s.err == nil {
		var h [13]byte
		if _, err := io.ReadFull(s.r, h[:]); err != nil {
			if err == io.ErrUnexpectedEOF {
				err = fmt.Errorf("%w: a .sup file cut short", ErrFormat)
			}
			s.err = err
			break
		}
		if h[0] != 'P' || h[1] != 'G' {
			s.err = fmt.Errorf("%w: not a .sup file", ErrFormat)
			break
		}
		pts := time.Duration(binary.BigEndian.Uint32(h[2:])) * time.Second / 90000
		n := int(binary.BigEndian.Uint16(h[11:]))
		if cap(s.buf) < 3+n {
			s.buf = make([]byte, 3+n)
		}
		b := s.buf[:3+n]
		copy(b, h[10:13])
		if _, err := io.ReadFull(s.r, b[3:]); err != nil {
			s.err = fmt.Errorf("%w: a .sup file cut short", ErrFormat)
			break
		}
		screens, err := s.g.decode(b, pts)
		s.next = append(s.next, screens...)
		if err != nil {
			s.err = err
		}
	}
	if len(s.next) == 0 {
		return Screen{}, s.err
	}
	out := s.next[0]
	s.next = s.next[1:]
	if len(s.next) > 0 {
		out.End = s.next[0].Start
	}
	return out, nil
}
