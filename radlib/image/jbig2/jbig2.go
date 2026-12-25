// Package jbig2 decodes JBIG2 (ITU-T T.88, ISO/IEC 14492), the coding of
// black and white pictures that scanners and archives use for the pages of
// a PDF.
//
// [Decode] reads the embedded form: the segments of one page without a file
// header, as a PDF's JBIG2Decode filter has them, with the segments that
// pages share given apart ([Options].Globals). The JBIG2Decode images of a
// PDF are decoded by doc/pdf's Reader.DecodeImage, which uses this package.
//
//	img, err := jbig2.Decode(data, &jbig2.Options{Globals: globals})
//	if err != nil {
//		return err
//	}
//	black := img.Pix[y*img.Stride+x] == 1
//
// Decoded: generic regions (arithmetic coding with all four templates and
// adaptive pixels anywhere, and MMR), refinement regions, symbol
// dictionaries and text regions (arithmetic and Huffman coding, the standard
// tables and own ones, refined and aggregated symbols), pattern dictionaries
// and halftone regions; pages in stripes and of unknown height; regions of
// unknown length; all combination operators.
//
// Not supported (ErrUnsupported): files with a header of their own (.jb2),
// data of more than one page, and what the second edition added: the generic
// template with twelve adaptive pixels, and colour. A symbol dictionary or
// pattern dictionary in MMR coding whose symbols of one height are more than
// 2^17 pixels wide together is ErrFormat. There is no encoder.
//
// # Limits
//
//   - [DefaultMaxPixels]: a picture of at most 2^26 pixels, checked before
//     its memory is taken; Options.MaxPixels changes it. The page that the
//     data describes and each region may have at most twice the pixels of
//     the picture plus 2^20.
//   - Memory: a byte for each pixel of the page, of the region that is being
//     decoded and of the symbols and patterns kept for later segments,
//     together at most about seven for each pixel of the picture plus
//     70 MiB (ErrTooLarge).
//   - Time: 40 steps for each pixel of the picture plus 2^26. Coded pixels
//     count as 8 steps, refined ones as 24, copied ones as one; the picture
//     itself, coded once, takes about 9. Data that needs more is ErrTooLarge.
//
// # Concurrency
//
// Decode may be called from many goroutines. The returned image belongs to
// the caller, and the data is not kept.
//
// # Status
//
// Experimental: new in 0.7; may change in any release (API.md, "Stability
// and experimental packages").
//
// Written from the text of ITU-T T.88 alone. Pictures of every segment type
// above, made by the encoder in the tests, were given to PDFium, which
// decodes them to the same pixels.
package jbig2

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"

	"git.radon.win/radon/radgo/radlib/internal/ccitt"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

var (
	// ErrFormat reports data that is damaged, cut short or no JBIG2 page.
	ErrFormat = errors.New("jbig2: invalid data")
	// ErrTooLarge reports a picture over Options.MaxPixels, or data that
	// needs more memory or time than such a picture may take.
	ErrTooLarge = errors.New("jbig2: too large")
	// ErrUnsupported reports valid data that this package does not decode;
	// it matches errors.ErrUnsupported. See the package doc for the list.
	ErrUnsupported = errs.Unsupported("jbig2: unsupported feature")
)

// DefaultMaxPixels is the largest width times height that Decode decodes
// when Options.MaxPixels is zero: 2^26 pixels, a 24 x 36 inch sheet at 270
// dots an inch.
const DefaultMaxPixels = 1 << 26

// Options configure Decode. A nil *Options means all defaults.
type Options struct {
	// Globals holds segments that several pages share, which come before
	// those of the page: the data of the stream that JBIG2Globals names in
	// the DecodeParms of a PDF image. Nil if there are none.
	Globals []byte

	// Width and Height are the size of the picture in pixels, such as that
	// in the dictionary of a PDF image. The page is cut to it at the right
	// and at the bottom, or filled up with white. Zero means the page's own
	// width or height.
	Width, Height int

	// MaxPixels bounds width times height of the picture; more is
	// ErrTooLarge. Zero means DefaultMaxPixels. A negative value means no
	// limit, for trusted data only: a few bytes can then ask for all memory.
	MaxPixels int
}

// failure is what fail panics with. Decode turns it into an error.
type failure struct {
	kind error
	what string
}

func fail(what string)     { panic(failure{ErrFormat, what}) }
func tooLarge(what string) { panic(failure{ErrTooLarge, what}) }
func refuse(what string)   { panic(failure{ErrUnsupported, what}) }

const (
	// maxSymbols bounds the symbols of a dictionary and of a region.
	maxSymbols = 1 << 20
	// maxSegments bounds the segments of a picture, and of what they refer
	// to together.
	maxSegments = 1 << 16
)

type decoder struct {
	maxPixels, work int64
	kept            int64 // pixels that may still be kept for later segments
	segments        map[uint32]*segment
	page            *bitmap
}

// spend counts work: about one for each pixel that is painted, and eight for
// one that is decoded.
func (d *decoder) spend(n int64) {
	if d.work -= n; d.work < 0 {
		tooLarge("it takes too long to decode")
	}
}

// keep counts the pixels of a bitmap that stays in memory.
func (d *decoder) keep(b *bitmap) { d.hold(int64(len(b.pix)) + 64) }

// hold counts bytes that stay in memory for later segments.
func (d *decoder) hold(n int64) {
	if d.kept -= n; d.kept < 0 {
		tooLarge("the symbols take too much memory")
	}
}

// segment is a part of the data, 7.2, and what it gave for others to use.
type segment struct {
	number uint32
	kind   int
	refs   []uint32
	data   []byte
	open   bool // its length was not known

	symbols         []*bitmap
	patterns        []*bitmap
	table           *huffTable
	region          *bitmap
	generic, refine []context // kept for the next dictionary
}

// Segment types, 7.3.
const (
	segSymbols   = 0
	segPatterns  = 16
	segPage      = 48
	segEndOfPage = 49
	segStripe    = 50
	segEndOfFile = 51
	segTables    = 53
)

// Decode decodes the page in data, segments without a file header. In the
// picture's palette 0 is white and 1 is black; a PDF's JBIG2Decode filter
// gives samples the other way round, with 0 for black.
//
// If the data is damaged after the start of the page, Decode returns what it
// decoded until then, with an error: the picture is not nil, and what is
// missing in it is white. All errors wrap ErrFormat, ErrTooLarge or
// ErrUnsupported.
func Decode(data []byte, opt *Options) (*image.Paletted, error) {
	if opt == nil {
		opt = &Options{}
	}
	if bytes.HasPrefix(data, fileID) {
		return nil, fmt.Errorf("%w: a file with a header", ErrUnsupported)
	}
	d := &decoder{segments: map[uint32]*segment{}}
	w, h := opt.Width, opt.Height
	err := d.try(func() { d.decode(data, opt, &w, &h) })
	if d.page == nil {
		return nil, err
	}
	return &image.Paletted{Pix: d.result(w, h), Stride: w, Rect: image.Rect(0, 0, w, h), Palette: color.Palette{color.White, color.Black}}, err
}

// fileID starts a file that is not embedded, annex D.4.
var fileID = []byte{0x97, 'J', 'B', '2', '\r', '\n', 0x1A, '\n'}

// try runs f and returns what it failed with.
func (d *decoder) try(f func()) (err error) {
	defer func() {
		if e := recover(); e != nil {
			f, ok := e.(failure)
			if !ok {
				panic(e)
			}
			err = fmt.Errorf("%w: %s", f.kind, f.what)
		}
	}()
	f()
	return nil
}

// decode decodes a page into d.page. It sets w and h where they are zero.
func (d *decoder) decode(data []byte, opt *Options, w, h *int) {
	segments := readSegments(opt.Globals)
	segments = append(segments[:len(segments):len(segments)], readSegments(data)...)
	pageSize(segments, w, h)
	most := int64(DefaultMaxPixels)
	switch {
	case opt.MaxPixels > 0:
		most = int64(opt.MaxPixels)
	case opt.MaxPixels < 0:
		most = math.MaxInt64
	}
	if *w < 1 || *h < 1 {
		fail(fmt.Sprintf("a picture of %d x %d pixels", *w, *h))
	}
	if *w > maxSide || *h > maxSide || int64(*w)*int64(*h) > min(most, math.MaxInt/4) {
		tooLarge(fmt.Sprintf("a picture of %d x %d pixels", *w, *h))
	}
	// Shared segments and the page may be a little larger than what is seen.
	n := int64(*w) * int64(*h)
	d.maxPixels, d.kept, d.work = 2*n+1<<20, 2*n+1<<26, 40*n+1<<26
	ended := false
	for _, s := range segments {
		switch {
		case s.kind == segEndOfPage:
			ended = true
		case !ended || s.kind == segPage:
			d.segment(s, *h)
		}
	}
	if d.page == nil {
		fail("there is no page")
	}
}

// pageSize sets w and h, where they are zero, to those of the page. One whose
// height is not known at its start has it in the last of its stripes.
func pageSize(segments []*segment, w, h *int) {
	if *w != 0 && *h != 0 {
		return
	}
	var pw, ph, end uint32
	seen := false
	for _, s := range segments {
		r := &bitReader{b: s.data}
		switch {
		case s.kind == segPage && !seen && len(s.data) >= 8:
			pw, ph, seen = r.bits(32), r.bits(32), true
		case s.kind == segStripe && len(s.data) >= 4:
			end = max(end, min(r.bits(32), 1<<31)+1)
		}
	}
	if !seen {
		fail("there is no page")
	}
	if ph == 0xFFFFFFFF {
		ph = end
	}
	if *w == 0 {
		*w = int(min(pw, 1<<30))
	}
	if *h == 0 {
		*h = int(min(ph, 1<<30))
	}
}

// result is the page, cut or filled up to w x h.
func (d *decoder) result(w, h int) []uint8 {
	if d.page.w == w && d.page.h == h {
		return d.page.pix
	}
	out := bitmap{w, h, make([]uint8, w*h)}
	for y := range min(h, d.page.h) {
		copy(out.row(y), d.page.row(y))
	}
	return out.pix
}

// readSegments splits data that has the headers of the segments and their
// data by turns. At a fault it ends early: what came before may be the page.
func readSegments(b []byte) (out []*segment) {
	r := &bitReader{b: b}
	defer func() {
		if e := recover(); e != nil {
			if _, ok := e.(failure); !ok {
				panic(e)
			}
		}
	}()
	refs := 0
	for len(r.rest()) >= 11 && len(out) < maxSegments {
		s := &segment{number: r.bits(32)}
		flags := int(r.bits(8))
		s.kind = flags & 63
		n := int(r.bits(3))
		if n == 7 {
			n = int(r.bits(29))
			r.take((n + 8) / 8)
		} else {
			r.bits(5)
		}
		if refs += n; refs > 4*maxSegments {
			return out
		}
		size := 32
		if s.number <= 256 {
			size = 8
		} else if s.number <= 65536 {
			size = 16
		}
		for range n {
			s.refs = append(s.refs, r.bits(size))
		}
		if flags&0x40 != 0 {
			r.bits(32)
		} else {
			r.bits(8)
		}
		length := r.bits(32)
		switch {
		case length == 0xFFFFFFFF && s.kind == 38:
			s.data, s.open = r.take(openLength(r.rest())), true
		case int64(length) > int64(len(r.rest())):
			s.data = r.rest() // cut off: what there is may be most of it
			out = append(out, s)
			return out
		default:
			s.data = r.take(int(length))
		}
		out = append(out, s)
	}
	return out
}

// openLength finds the end of a generic region whose length is not stored,
// 7.2.7.
func openLength(b []byte) int {
	if len(b) < 19 {
		fail("the data ends too early")
	}
	end := [2]byte{0xFF, 0xAC}
	if b[17]&1 != 0 {
		end = [2]byte{0, 0}
	}
	for i := 18; i+6 <= len(b); i++ {
		if b[i] == end[0] && b[i+1] == end[1] {
			return i + 6
		}
	}
	return len(b)
}

func (d *decoder) segment(s *segment, h int) {
	d.segments[s.number] = s
	switch s.kind {
	case segSymbols:
		d.symbolDict(s)
	case segPatterns:
		d.patternDict(s)
	case segTables:
		s.table = readTable(s.data)
	case segPage:
		if d.page != nil {
			refuse("more than one page")
		}
		r := &bitReader{b: s.data}
		pw, unknown := r.size(), r.peek(24) == 0xFFFFFF
		ph := r.size()
		r.bits(32)
		r.bits(32)
		flags := r.bits(8)
		if unknown {
			ph = h
		}
		d.page = d.newBitmap(pw, ph)
		if flags&4 != 0 {
			d.page.fill()
		}
	case 4, 6, 7, 20, 22, 23, 36, 38, 39, 40, 42, 43:
		d.region(s)
	}
	s.data = nil
}

// region decodes a region segment and lays it on the page, or keeps it for
// another to refine.
func (d *decoder) region(s *segment) {
	r := &bitReader{b: s.data}
	w, h := r.size(), r.size()
	x, y := int(int32(r.bits(32))), int(int32(r.bits(32)))
	op := int(r.bits(8))
	if op&8 != 0 {
		refuse("colour")
	}
	op &= 7
	if x < -maxSide || y < -maxSide || x > maxSide || y > maxSide {
		fail("a region lies too far away")
	}
	if s.open && len(s.data) >= 4 { // its height is after the data
		n := len(s.data) - 4
		h = min(h, (&bitReader{b: s.data[n:]}).size())
		r.b = s.data[:n]
	}
	if s.kind&3 != 0 && d.page == nil {
		fail("there is no page")
	}
	var b *bitmap
	switch s.kind &^ 3 {
	case 4:
		b = d.textSegment(s, r, w, h)
	case 20:
		b = d.halftone(s, r, w, h)
	case 36:
		flags := int(r.bits(8))
		tmpl := flags >> 1 & 3
		switch {
		case flags&1 != 0:
			b = d.mmr(r, w, h)
		case flags&16 != 0:
			refuse("twelve adaptive pixels")
		default:
			at := readAT(r, len(templates[tmpl].at))
			b = d.generic(newArith(r.rest()), genericContexts(), w, h, tmpl, at, flags&8 != 0, nil)
		}
	default:
		flags := int(r.bits(8))
		var at [][2]int
		if flags&1 == 0 {
			at = readRefineAT(r)
		}
		var ref *bitmap
		dx, dy := 0, 0
		for _, k := range s.refs {
			if q := d.segments[k]; q != nil && q.region != nil {
				ref = q.region
			}
		}
		if ref == nil {
			if d.page == nil {
				fail("there is no page")
			}
			ref, dx, dy = d.page, -x, -y
		}
		b = d.refine(newArith(r.rest()), refineContexts(), w, h, flags&1, ref, dx, dy, at, flags&2 != 0)
	}
	if s.kind&3 == 0 {
		d.keep(b)
		s.region = b
		return
	}
	d.lay(d.page, b, x, y, op)
}

// textSegment reads the header of a text region segment, 7.4.3, and decodes
// it.
func (d *decoder) textSegment(s *segment, r *bitReader, w, h int) *bitmap {
	flags := int(r.bits(16))
	t := &textRegion{refine: flags&2 != 0, w: w, h: h, logStrips: flags >> 2 & 3, corner: flags >> 4 & 3,
		transposed: flags&64 != 0, op: flags >> 7 & 3, black: flags&512 != 0,
		offset: int(int8((flags>>10&31)<<3)) >> 3, template: flags >> 15 & 1, symbols: d.symbolsOf(s)}
	huff := flags&1 != 0
	hflags := 0
	if huff {
		hflags = int(r.bits(16))
	}
	if t.refine && t.template == 0 {
		t.at = readRefineAT(r)
	}
	t.instances = r.size()
	t.codeLen = codeLen(len(t.symbols))
	if !huff {
		t.a, t.cx = newArith(r.rest()), newTextContexts(t.codeLen)
		return d.text(t)
	}
	tables := d.tablesOf(s)
	t.tab = textTables{
		fs:    tables.pick(hflags&3, 6, 7),
		ds:    tables.pick(hflags>>2&3, 8, 9, 10),
		dt:    tables.pick(hflags>>4&3, 11, 12, 13),
		rdw:   tables.pick(hflags>>6&3, 14, 15),
		rdh:   tables.pick(hflags>>8&3, 14, 15),
		rdx:   tables.pick(hflags>>10&3, 14, 15),
		rdy:   tables.pick(hflags>>12&3, 14, 15),
		rsize: tables.pick((hflags>>14&1)*3, 1),
	}
	d.spend(64 * int64(len(t.symbols)))
	t.tab.id = readSymbolCodes(r, len(t.symbols))
	t.huff, t.cx = r, newTextContexts(0)
	return d.text(t)
}

// symbolsOf gathers the symbols of the dictionaries that s refers to.
func (d *decoder) symbolsOf(s *segment) (out []*bitmap) {
	for _, k := range s.refs {
		if q := d.segments[k]; q != nil && q != s {
			if len(out)+len(q.symbols) > maxSymbols {
				tooLarge("too many symbols")
			}
			d.spend(8 * int64(len(q.symbols)))
			out = append(out, q.symbols...)
		}
	}
	return slices.Clip(out)
}

// lastDict is the last dictionary that s refers to.
func (d *decoder) lastDict(s *segment) (last *segment) {
	for _, k := range s.refs {
		if q := d.segments[k]; q != nil && q != s && q.kind == segSymbols {
			last = q
		}
	}
	return last
}

// tableList are the tables that a segment refers to. It uses them in turn.
type tableList struct{ own []*huffTable }

func (d *decoder) tablesOf(s *segment) *tableList {
	l := &tableList{}
	for _, k := range s.refs {
		if q := d.segments[k]; q != nil && q.table != nil {
			l.own = append(l.own, q.table)
		}
	}
	return l
}

// pick returns the standard table that choice stands for, or the next own one
// for 3.
func (l *tableList) pick(choice int, numbers ...int) *huffTable {
	switch {
	case choice < len(numbers):
		return standard(numbers[choice])
	case choice == 3 && len(l.own) > 0:
		t := l.own[0]
		l.own = l.own[1:]
		return t
	}
	fail("a Huffman table is missing")
	return nil
}

// mmr decodes a bitmap in MMR coding, 6.2.6, from r, and takes whole bytes.
func (d *decoder) mmr(r *bitReader, w, h int) *bitmap {
	b := d.newBitmap(w, h)
	if w == 0 || h == 0 {
		return b
	}
	d.spend(2 * area(w, h))
	data, used, err := ccitt.DecodeMMR(r.rest(), w, h)
	if err != nil {
		fail(err.Error())
	}
	r.take(used)
	stride := (w + 7) / 8
	for y := range h {
		from := data[y*stride:][:stride]
		for x := range b.row(y) {
			b.pix[y*w+x] = from[x>>3] >> (7 - x&7) & 1
		}
	}
	return b
}
