package subtitle

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"time"
)

// The subtitles of digital television, ETSI EN 300 743. A stream is made of
// segments that belong to pages. A subtitle service is a composition page,
// and it may share color tables and objects with others on an ancillary page.
// The page composition says which regions show and where; a region is a
// buffer of pseudo colors that objects are drawn into and that a color table
// (CLUT) turns into colors.

// Segment types.
const (
	dvbPage    = 0x10
	dvbRegion  = 0x11
	dvbColors  = 0x12
	dvbObject  = 0x13
	dvbDisplay = 0x14
	dvbEnd     = 0x80
)

// Limits of one decoder, besides maxSide and maxPixels, which the regions
// of a page are held to together.
const (
	maxDVBRefs   = 4096          // places of objects in all regions
	maxDVBListed = 64            // regions on a page
	maxDVBWork   = 4 * maxPixels // pixels filled and drawn for one packet
	dvbByteWork  = 16            // pixels that take as long as reading a byte of codes
)

type dvb struct {
	page, ancillary int // -1: not known

	width, height int         // of the display
	window        image.Point // where the page's places are counted from

	acquired bool // a page composition has come
	refresh  bool // the packet's page composition says that all is sent anew
	changed  bool // since the last Screen
	timeout  time.Duration
	listed   []dvbListed

	regions [256]*dvbArea
	area    int // pixels of all regions
	refs    int // objects of all regions
	cluts   [256]*dvbCLUT
}

type dvbListed struct {
	region byte
	x, y   int
}

type dvbArea struct {
	w, h    int
	depth   int // bits of a pixel: 2, 4 or 8
	clut    byte
	version byte
	pix     []byte // one byte for each pixel
	objects []dvbRef
}

type dvbRef struct {
	object uint16
	x, y   int
}

// dvbCLUT has the colors of one family for each depth, as red, green, blue
// and alpha.
type dvbCLUT struct {
	c2 [4][4]byte
	c4 [16][4]byte
	c8 [256][4]byte
}

// newDVB reads the setup of a track: the composition and the ancillary page
// (2 bytes each) and the type of subtitles.
func newDVB(setup []byte) *dvb {
	d := &dvb{page: -1, ancillary: -1}
	if len(setup) >= 4 {
		d.page = int(binary.BigEndian.Uint16(setup))
		d.ancillary = int(binary.BigEndian.Uint16(setup[2:]))
	}
	d.reset()
	return d
}

// reset forgets all that the stream has said.
func (g *dvb) reset() {
	*g = dvb{page: g.page, ancillary: g.ancillary, width: 720, height: 576}
}

// decode takes the segments of one PES packet, with or without the two bytes
// that a PES packet has before them, and returns the Screens that they make.
func (g *dvb) decode(b []byte, at time.Duration) ([]Screen, error) {
	if len(b) >= 2 && b[0] == 0x20 && b[1] == 0 {
		b = b[2:]
	}
	var out []Screen
	pixels, work := maxPixels, maxDVBWork
	g.refresh = false
	show := func() error {
		if !g.changed || !g.acquired {
			return nil
		}
		g.changed = false
		s, err := g.render(at, &pixels)
		if err != nil {
			return err
		}
		if len(out) >= 64 {
			return fmt.Errorf("%w: screens in one packet", ErrTooLarge)
		}
		out = append(out, s)
		return nil
	}
	var err error
	for len(b) > 0 && b[0] == 0x0f && err == nil {
		if len(b) < 6 {
			err = fmt.Errorf("%w: DVB segment cut short", ErrFormat)
			break
		}
		typ, page, n := b[1], int(binary.BigEndian.Uint16(b[2:])), int(binary.BigEndian.Uint16(b[4:]))
		if n > len(b)-6 {
			err = fmt.Errorf("%w: DVB segment cut short", ErrFormat)
			break
		}
		s := b[6 : 6+n]
		b = b[6+n:]
		// The ancillary page has only what several services share.
		if g.page >= 0 && page != g.page {
			if page != g.ancillary || typ != dvbColors && typ != dvbObject && typ != dvbEnd {
				continue
			}
		}
		switch typ {
		case dvbDisplay:
			err = g.display(s)
		case dvbPage:
			err = g.composition(s)
		case dvbRegion:
			err = g.region(s, &work)
		case dvbColors:
			err = g.colors(s, &work)
		case dvbObject:
			err = g.object(s, &work)
		case dvbEnd:
			err = show()
		}
	}
	if err == nil && len(b) > 0 && b[0] != 0x0f && b[0] != 0xff {
		err = fmt.Errorf("%w: not a DVB subtitle segment", ErrFormat)
	}
	// Not every stream marks the end of a display set.
	if e := show(); err == nil {
		err = e
	}
	return out, err
}

func (g *dvb) display(s []byte) error {
	if len(s) < 5 {
		return fmt.Errorf("%w: DVB display definition", ErrFormat)
	}
	w, h := int(binary.BigEndian.Uint16(s[1:]))+1, int(binary.BigEndian.Uint16(s[3:]))+1
	if w > maxSide || h > maxSide {
		return fmt.Errorf("%w: a DVB display of %dx%d", ErrFormat, w, h)
	}
	var window image.Point
	if s[0]&0x08 != 0 {
		if len(s) < 13 {
			return fmt.Errorf("%w: DVB display window", ErrFormat)
		}
		window = image.Pt(int(binary.BigEndian.Uint16(s[5:])), int(binary.BigEndian.Uint16(s[9:])))
		if window.X >= w || window.Y >= h {
			return fmt.Errorf("%w: DVB display window", ErrFormat)
		}
	}
	g.width, g.height, g.window = w, h, window
	return nil
}

func (g *dvb) composition(s []byte) error {
	if len(s) < 2 || (len(s)-2)%6 != 0 {
		return fmt.Errorf("%w: DVB page composition", ErrFormat)
	}
	if (len(s)-2)/6 > maxDVBListed {
		return fmt.Errorf("%w: regions on a DVB page", ErrTooLarge)
	}
	state := s[1] >> 2 & 3
	if state == 2 { // a new epoch: all is to be defined again
		g.regions, g.area, g.refs, g.cluts = [256]*dvbArea{}, 0, 0, [256]*dvbCLUT{}
	}
	g.refresh = state != 0
	g.timeout = time.Duration(s[0]) * time.Second
	g.listed = g.listed[:0]
	for s = s[2:]; len(s) >= 6; s = s[6:] {
		g.listed = append(g.listed, dvbListed{s[0], int(binary.BigEndian.Uint16(s[2:])), int(binary.BigEndian.Uint16(s[4:]))})
	}
	g.acquired, g.changed = true, true
	return nil
}

func (g *dvb) region(s []byte, work *int) error {
	if len(s) < 10 {
		return fmt.Errorf("%w: DVB region", ErrFormat)
	}
	id, version, fill := s[0], s[1]>>4, s[1]&0x08 != 0
	w, h := int(binary.BigEndian.Uint16(s[2:])), int(binary.BigEndian.Uint16(s[4:]))
	var depth int
	var background byte
	switch s[6] >> 2 & 7 {
	case 1:
		depth, background = 2, s[9]>>2&3
	case 2:
		depth, background = 4, s[9]>>4
	case 3:
		depth, background = 8, s[8]
	default:
		return fmt.Errorf("%w: DVB region depth", ErrFormat)
	}
	if w < 1 || h < 1 || w > maxSide || h > maxSide {
		return fmt.Errorf("%w: a DVB region of %dx%d", ErrFormat, w, h)
	}
	var objects []dvbRef
	for p := s[10:]; len(p) > 0; {
		if len(p) < 6 {
			return fmt.Errorf("%w: DVB region objects", ErrFormat)
		}
		kind, provider := p[2]>>6, p[2]>>4&3
		o := dvbRef{
			object: binary.BigEndian.Uint16(p),
			x:      int(binary.BigEndian.Uint16(p[2:]) & 0x0fff),
			y:      int(binary.BigEndian.Uint16(p[4:]) & 0x0fff),
		}
		p = p[6:]
		if kind == 1 || kind == 2 { // characters, with their two colors
			if len(p) < 2 {
				return fmt.Errorf("%w: DVB region objects", ErrFormat)
			}
			p = p[2:]
			continue // their font is not part of the stream
		}
		if kind == 0 && provider == 0 {
			objects = append(objects, o)
		}
	}

	r := g.regions[id]
	isNew := r == nil || r.w != w || r.h != h || r.depth != depth
	area, refs := g.area, g.refs
	if r != nil {
		area, refs = area-r.w*r.h, refs-len(r.objects)
	}
	if area += w * h; area > maxPixels {
		return fmt.Errorf("%w: DVB regions", ErrTooLarge)
	}
	if refs += len(objects); refs > maxDVBRefs {
		return fmt.Errorf("%w: DVB objects", ErrTooLarge)
	}
	// A region that is sent again with the same version has not changed,
	// unless all that is in it is sent again too.
	if isNew || fill && (version != r.version || g.refresh) {
		if *work -= w * h; *work < 0 {
			return fmt.Errorf("%w: too many pixels in one packet", ErrTooLarge)
		}
		if isNew {
			r = &dvbArea{w: w, h: h, depth: depth, pix: make([]byte, w*h)}
			g.regions[id] = r
		}
		for i := range r.pix {
			r.pix[i] = background
		}
		g.changed = true
	}
	if r.clut != s[7] {
		r.clut, g.changed = s[7], true
	}
	r.version, r.objects = version, objects
	g.area, g.refs = area, refs
	return nil
}

func (g *dvb) colors(s []byte, work *int) error {
	if len(s) < 2 {
		return fmt.Errorf("%w: DVB color table", ErrFormat)
	}
	c := g.cluts[s[0]]
	if c == nil {
		if *work -= len(dvbDefaults.c8); *work < 0 {
			return fmt.Errorf("%w: DVB color tables", ErrTooLarge)
		}
		c = new(dvbCLUT)
		*c = dvbDefaults
		g.cluts[s[0]] = c
	}
	g.changed = true
	for s = s[2:]; len(s) > 0; {
		if len(s) < 4 {
			return fmt.Errorf("%w: DVB color table", ErrFormat)
		}
		id, flags := int(s[0]), s[1]
		var y, cr, cb, t byte
		if flags&1 != 0 { // all 8 bits of each value
			if len(s) < 6 {
				return fmt.Errorf("%w: DVB color table", ErrFormat)
			}
			y, cr, cb, t = s[2], s[3], s[4], s[5]
			s = s[6:]
		} else { // their upper bits
			v := binary.BigEndian.Uint16(s[2:])
			y, cr, cb, t = byte(v>>10)<<2, byte(v>>6&15)<<4, byte(v>>2&15)<<4, byte(v&3)<<6
			s = s[4:]
		}
		var color [4]byte // Y of 0 is fully transparent
		if y != 0 {
			r, gr, b := yuv(y, cb, cr, false)
			color = [4]byte{r, gr, b, 255 - t}
		}
		if flags&0x80 != 0 && id < len(c.c2) {
			c.c2[id] = color
		}
		if flags&0x40 != 0 && id < len(c.c4) {
			c.c4[id] = color
		}
		if flags&0x20 != 0 {
			c.c8[id] = color
		}
	}
	return nil
}

// dvbMaps turn pseudo colors of fewer bits into those of a region with more.
type dvbMaps struct {
	from2to4, from2to8 [4]byte
	from4to8           [16]byte
}

func (g *dvb) object(s []byte, work *int) error {
	if len(s) < 3 {
		return fmt.Errorf("%w: DVB object", ErrFormat)
	}
	id, method, keep := binary.BigEndian.Uint16(s), s[2]>>2&3, s[2]&2 != 0
	// Looking for the places of the object takes time too.
	if *work -= 1 + g.refs; *work < 0 {
		return fmt.Errorf("%w: DVB objects", ErrTooLarge)
	}
	used := false
	for _, r := range g.regions {
		if r != nil {
			for _, o := range r.objects {
				used = used || o.object == id
			}
		}
	}
	if !used {
		return nil
	}

	var top, bottom, bitmap []byte
	var w, h int
	switch method {
	case 0: // runs of pixels, in two fields
		if len(s) < 7 {
			return fmt.Errorf("%w: DVB object", ErrFormat)
		}
		n, m := int(binary.BigEndian.Uint16(s[3:])), int(binary.BigEndian.Uint16(s[5:]))
		if n+m > len(s)-7 {
			return fmt.Errorf("%w: DVB object", ErrFormat)
		}
		top, bottom = s[7:7+n], s[7+n:7+n+m]
		if m == 0 {
			bottom = top
		}
	case 2: // a compressed bitmap
		var err error
		if bitmap, w, h, err = dvbBitmap(s[3:], work); err != nil {
			return err
		}
	default: // characters
		return nil
	}

	for _, r := range g.regions {
		if r == nil {
			continue
		}
		for _, o := range r.objects {
			if o.object != id {
				continue
			}
			g.changed = true
			if method == 2 {
				if *work -= w * h; *work < 0 {
					return fmt.Errorf("%w: too many pixels in one packet", ErrTooLarge)
				}
				for y := range h {
					for x, v := range bitmap[y*(w+1)+1:][:w] {
						r.run(o.x+x, o.y+y, 1, v, 8, keep, nil)
					}
				}
				continue
			}
			maps := dvbMaps{
				from2to4: [4]byte{0, 7, 8, 15},
				from2to8: [4]byte{0, 0x77, 0x88, 0xff},
			}
			for i := range maps.from4to8 {
				maps.from4to8[i] = byte(i) * 0x11
			}
			if err := r.field(top, o.x, o.y, keep, &maps, work); err != nil {
				return err
			}
			if err := r.field(bottom, o.x, o.y+1, keep, &maps, work); err != nil {
				return err
			}
		}
	}
	return nil
}

// field draws the lines of one field of an object, every other line of the
// region from (left, y) on.
func (r *dvbArea) field(b []byte, left, y int, keep bool, maps *dvbMaps, work *int) error {
	if *work -= dvbByteWork * len(b); *work < 0 {
		return fmt.Errorf("%w: DVB objects", ErrTooLarge)
	}
	x := left
	for len(b) > 0 {
		kind := b[0]
		b = b[1:]
		var table []byte
		switch kind {
		case 0x10, 0x11, 0x12:
			bits := 2 << (kind - 0x10)
			br := bitReader{b: b}
			for {
				n, v, ok := br.run(bits)
				if !ok {
					break
				}
				drawn := r.run(x, y, n, v, bits, keep, maps)
				x += n
				if *work -= drawn; *work < 0 {
					return fmt.Errorf("%w: too many pixels in one packet", ErrTooLarge)
				}
			}
			b = b[min((br.at+7)/8, len(b)):]
			continue
		case 0x20:
			if len(b) < 2 {
				return fmt.Errorf("%w: DVB map table", ErrFormat)
			}
			maps.from2to4 = [4]byte{b[0] >> 4, b[0] & 15, b[1] >> 4, b[1] & 15}
			b = b[2:]
			continue
		case 0x21:
			table = maps.from2to8[:]
		case 0x22:
			table = maps.from4to8[:]
		case 0xf0: // the end of a line
			x, y = left, y+2
			continue
		default:
			return fmt.Errorf("%w: DVB pixel data of type %#x", ErrFormat, kind)
		}
		if len(b) < len(table) {
			return fmt.Errorf("%w: DVB map table", ErrFormat)
		}
		b = b[copy(table, b):]
	}
	return nil
}

// run sets n pixels of a line to the pseudo color v of the given bits, and
// returns how many were inside the region. With keep, color 1 leaves what is
// there.
func (r *dvbArea) run(x, y, n int, v byte, bits int, keep bool, maps *dvbMaps) int {
	if y >= r.h || x >= r.w {
		return 0
	}
	n = min(n, r.w-x)
	if keep && v == 1 {
		return n
	}
	switch {
	case bits == r.depth:
	case bits == 2 && r.depth == 4:
		v = maps.from2to4[v&3]
	case bits == 2:
		v = maps.from2to8[v&3]
	case bits == 4 && r.depth == 8:
		v = maps.from4to8[v&15]
	case r.depth == 4: // 8 bits to 4
		v >>= 4
	default: // 4 or 8 bits to 2: the top bit, and whether any of 3 more is set
		if bits == 8 {
			v >>= 4
		}
		low := byte(0)
		if v&7 != 0 {
			low = 1
		}
		v = v>>3<<1 | low
	}
	line := r.pix[y*r.w+x:][:n]
	for i := range line {
		line[i] = v
	}
	return n
}

// bitReader reads pixel code strings. Past its end it reads zeros, which end
// every string.
type bitReader struct {
	b  []byte
	at int // in bits
}

func (b *bitReader) read(n int) int {
	v := 0
	for range n {
		v <<= 1
		if i := b.at / 8; i < len(b.b) {
			v |= int(b.b[i] >> (7 - b.at%8) & 1)
		}
		b.at++
	}
	return v
}

// run reads one code of a string of 2, 4 or 8 bits per pixel: n pixels of
// the pseudo color v. ok is false at the end of the string.
func (b *bitReader) run(bits int) (n int, v byte, ok bool) {
	if b.at/8 >= len(b.b) {
		return 0, 0, false
	}
	if c := b.read(bits); c != 0 {
		return 1, byte(c), true
	}
	switch bits {
	case 2:
		if b.read(1) == 1 {
			n = b.read(3) + 3
			return n, byte(b.read(2)), true
		}
		if b.read(1) == 1 {
			return 1, 0, true
		}
		switch b.read(2) {
		case 1:
			return 2, 0, true
		case 2:
			n = b.read(4) + 12
			return n, byte(b.read(2)), true
		case 3:
			n = b.read(8) + 29
			return n, byte(b.read(2)), true
		}
	case 4:
		if b.read(1) == 0 {
			if n = b.read(3); n != 0 {
				return n + 2, 0, true
			}
			break
		}
		if b.read(1) == 0 {
			n = b.read(2) + 4
			return n, byte(b.read(4)), true
		}
		switch b.read(2) {
		case 0:
			return 1, 0, true
		case 1:
			return 2, 0, true
		case 2:
			n = b.read(4) + 9
			return n, byte(b.read(4)), true
		default:
			n = b.read(8) + 25
			return n, byte(b.read(4)), true
		}
	default:
		if b.read(1) == 0 {
			if n = b.read(7); n != 0 {
				return n, 0, true
			}
			break
		}
		n = b.read(7)
		return n, byte(b.read(8)), true
	}
	return 0, 0, false
}

// dvbBitmap unpacks an object of the progressive kind: its width, its height
// and zlib data of lines as PNG has them, 8 bits a pixel. The result has the
// filter's byte before each line.
func dvbBitmap(s []byte, work *int) ([]byte, int, int, error) {
	if len(s) < 6 {
		return nil, 0, 0, fmt.Errorf("%w: DVB bitmap", ErrFormat)
	}
	w, h, n := int(binary.BigEndian.Uint16(s)), int(binary.BigEndian.Uint16(s[2:])), int(binary.BigEndian.Uint16(s[4:]))
	if w < 1 || h < 1 || w > maxSide || h > maxSide || w*h > maxPixels || n > len(s)-6 {
		return nil, 0, 0, fmt.Errorf("%w: a DVB bitmap of %dx%d", ErrFormat, w, h)
	}
	if *work -= (w + 1) * h; *work < 0 {
		return nil, 0, 0, fmt.Errorf("%w: too many pixels in one packet", ErrTooLarge)
	}
	z, err := zlib.NewReader(bytes.NewReader(s[6 : 6+n]))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("%w: DVB bitmap: %w", ErrFormat, err)
	}
	out := make([]byte, (w+1)*h)
	if _, err := io.ReadFull(z, out); err != nil {
		return nil, 0, 0, fmt.Errorf("%w: DVB bitmap: %w", ErrFormat, err)
	}
	var above []byte
	for y := range h {
		filter, line := out[y*(w+1)], out[y*(w+1)+1:][:w]
		var left, corner byte
		for x := range line {
			var up byte
			if above != nil {
				up = above[x]
			}
			switch filter {
			case 0:
			case 1:
				line[x] += left
			case 2:
				line[x] += up
			case 3:
				line[x] += byte((int(left) + int(up)) / 2)
			case 4:
				line[x] += paeth(left, up, corner)
			default:
				return nil, 0, 0, fmt.Errorf("%w: DVB bitmap filter %d", ErrFormat, filter)
			}
			left, corner = line[x], up
		}
		above = line
	}
	return out, w, h, nil
}

// paeth is PNG's predictor: of the three neighbours the one closest to
// left+up-corner.
func paeth(left, up, corner byte) byte {
	p := int(left) + int(up) - int(corner)
	a, b, c := abs(p-int(left)), abs(p-int(up)), abs(p-int(corner))
	switch {
	case a <= b && a <= c:
		return left
	case b <= c:
		return up
	}
	return corner
}

func abs(v int) int { return max(v, -v) }

// render draws the page. It takes the pixels it needs from left.
func (g *dvb) render(at time.Duration, left *int) (Screen, error) {
	out := Screen{Start: at, Width: g.width, Height: g.height}
	if g.timeout > 0 {
		out.End = at + g.timeout
	}
	for _, p := range g.listed {
		r := g.regions[p.region]
		if r == nil {
			continue
		}
		if *left -= r.w * r.h; *left < 0 {
			return out, fmt.Errorf("%w: too many pixels in one packet", ErrTooLarge)
		}
		clut := g.cluts[r.clut]
		if clut == nil {
			clut = &dvbDefaults
		}
		colors := clut.c8[:]
		switch r.depth {
		case 2:
			colors = clut.c2[:]
		case 4:
			colors = clut.c4[:]
		}
		img := image.NewNRGBA(image.Rect(0, 0, r.w, r.h))
		seen := byte(0) // the alphas together
		for i, v := range r.pix {
			c := colors[int(v)&(len(colors)-1)]
			if c[3] != 0 {
				copy(img.Pix[i*4:], c[:])
				seen |= c[3]
			}
		}
		if seen != 0 { // a region that shows nothing is left out
			out.Pictures = append(out.Pictures, Picture{X: g.window.X + p.x, Y: g.window.Y + p.y, Image: img})
		}
	}
	return out, nil
}

// dvbDefaults are the colors that a table has until the stream says
// otherwise (clause 10).
var dvbDefaults = func() (c dvbCLUT) {
	part := func(set int, v byte) byte {
		if set != 0 {
			return v
		}
		return 0
	}
	c.c2 = [4][4]byte{{}, {255, 255, 255, 255}, {0, 0, 0, 255}, {127, 127, 127, 255}}
	for i := 1; i < 16; i++ {
		v := byte(255)
		if i >= 8 {
			v = 127
		}
		c.c4[i] = [4]byte{part(i&1, v), part(i&2, v), part(i&4, v), 255}
	}
	for i := 1; i < 256; i++ {
		// A primary color from the entry's bit for its weak share and
		// from the one for its strong share.
		primary := func(bit int, weak, strong byte) byte {
			return part(i&(1<<bit), weak) + part(i&(0x10<<bit), strong)
		}
		var weak, strong, base byte
		alpha := byte(255)
		switch i & 0x88 {
		case 0x00:
			if i&0x70 == 0 {
				weak, strong, alpha = 255, 0, 64
			} else {
				weak, strong = 85, 170
			}
		case 0x08:
			weak, strong, alpha = 85, 170, 128
		case 0x80:
			weak, strong, base = 43, 85, 127
		case 0x88:
			weak, strong = 43, 85
		}
		c.c8[i] = [4]byte{base + primary(0, weak, strong), base + primary(1, weak, strong), base + primary(2, weak, strong), alpha}
	}
	return c
}()
