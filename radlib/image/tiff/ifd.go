package tiff

import (
	"encoding/binary"
	"fmt"
	"image/color"
	"io"
	"math"
)

// Decoder holds limits. The zero value is ready to use. A Decoder is not
// changed by its methods and may be used from many goroutines.
type Decoder struct {
	// MaxPixels bounds width times height of each page decoded, and
	// with it the work and memory of one page (see the package doc,
	// "Limits"). Zero means DefaultMaxPixels. A negative value means no
	// limit (beyond the pixels whose RGBA64 bytes an int can count), for
	// trusted input only: a file of a few hundred bytes can then declare
	// a page large enough to exhaust memory. Larger values are clamped
	// to that same count.
	MaxPixels int
	// MaxPages bounds the IFD chain Open reads. Zero means
	// DefaultMaxPages. A negative value means no limit (the chain is
	// still bounded by the file's size).
	MaxPages int
}

// noLimitPixels is the pixel limit for a negative MaxPixels: the most
// pixels whose RGBA64 bytes (8 per pixel) an int can count, so the image
// and buffer sizes derived from it fit an int on 32-bit platforms.
const noLimitPixels = math.MaxInt / 8

func (d *Decoder) maxPixels() int64 {
	switch {
	case d == nil || d.MaxPixels == 0:
		return DefaultMaxPixels
	case d.MaxPixels < 0:
		return noLimitPixels
	}
	return int64(min(d.MaxPixels, noLimitPixels))
}

func (d *Decoder) maxPages() int {
	switch {
	case d == nil || d.MaxPages == 0:
		return DefaultMaxPages
	case d.MaxPages < 0:
		return math.MaxInt
	}
	return d.MaxPages
}

// satMul returns a*b for a, b >= 0, or math.MaxInt64 when that overflows.
func satMul(a, b int64) int64 {
	if a != 0 && b > math.MaxInt64/a {
		return math.MaxInt64
	}
	return a * b
}

// satAdd returns a+b for a, b >= 0, or math.MaxInt64 when that overflows.
func satAdd(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// File is an open TIFF file: its pages, read by Open, and the reader
// their pixels come from. A File may be used from many goroutines if its
// io.ReaderAt may.
type File struct {
	// Pages are the file's IFDs in chain order. Pages a decoder cannot
	// read are still listed; File.Decode reports why.
	Pages []Page
	r     io.ReaderAt
	size  int64
	bo    binary.ByteOrder
	d     Decoder
	// Written by Open only: the Exif directories looked at, and how many
	// bytes of them.
	cameras  map[int64]bool
	exifRead int64
}

// TIFF field types.
const (
	tByte      = 1
	tASCII     = 2
	tShort     = 3
	tLong      = 4
	tRational  = 5
	tUndefined = 7
	tIFD       = 13
)

var typeSize = [...]int64{0, 1, 1, 2, 4, 8, 1, 1, 2, 4, 8, 4, 8, 4}

// entry is one IFD entry.
type entry struct {
	typ   uint16
	count int64
	off   int64 // offset of the value in the file
}

func formatErr(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrFormat}, a...)...)
}

// readAt reads n bytes at off, which must lie inside the file.
func (f *File) readAt(off, n int64) ([]byte, error) {
	if off < 0 || n < 0 || off > f.size || n > f.size-off {
		return nil, formatErr("%d bytes at %d past the end of the file", n, off)
	}
	if n > math.MaxInt {
		return nil, fmt.Errorf("%w: %d bytes at %d", ErrTooLarge, n, off)
	}
	b := make([]byte, n)
	if m, err := f.r.ReadAt(b, off); int64(m) < n {
		// The reader is shorter than the size Open was given.
		if err == nil || err == io.EOF {
			return nil, fmt.Errorf("%w: %d bytes at %d: %w", ErrFormat, n, off, io.ErrUnexpectedEOF)
		}
		return nil, fmt.Errorf("tiff: %w", err)
	}
	return b, nil
}

// Open reads the header and every IFD of the TIFF file in r, which is
// size bytes long. It does not read pixel data. Errors: ErrFormat,
// ErrUnsupported (BigTIFF), ErrTooLarge (more than MaxPages pages), or
// the reader's error.
func (d *Decoder) Open(r io.ReaderAt, size int64) (*File, error) {
	f := &File{r: r, size: size}
	if d != nil {
		f.d = *d
	}
	h, err := f.readAt(0, 8)
	if err != nil {
		return nil, formatErr("no header")
	}
	switch string(h[:2]) {
	case "II":
		f.bo = binary.LittleEndian
	case "MM":
		f.bo = binary.BigEndian
	default:
		return nil, formatErr("bad byte order mark")
	}
	switch f.bo.Uint16(h[2:]) {
	case 42:
	case 43:
		return nil, fmt.Errorf("%w: BigTIFF", ErrUnsupported)
	default:
		return nil, formatErr("bad version")
	}
	off := int64(f.bo.Uint32(h[4:]))
	seen := map[int64]bool{}
	for off != 0 {
		if seen[off] {
			return nil, formatErr("IFD loop at %d", off)
		}
		seen[off] = true
		if len(f.Pages) == f.d.maxPages() {
			return nil, fmt.Errorf("%w: more than %d pages", ErrTooLarge, f.d.maxPages())
		}
		p, next, err := f.readIFD(off)
		if err != nil {
			if len(f.Pages) > 0 {
				break // keep the pages before a broken link, as libtiff does
			}
			return nil, err
		}
		f.Pages = append(f.Pages, p)
		off = next
	}
	if len(f.Pages) == 0 {
		return nil, formatErr("no IFD")
	}
	return f, nil
}

// readIFD reads the IFD at off and fills a Page from its tags.
func (f *File) readIFD(off int64) (Page, int64, error) {
	b, err := f.readAt(off, 2)
	if err != nil {
		return Page{}, 0, err
	}
	n := int64(f.bo.Uint16(b))
	if n == 0 || n > maxIFDEntries {
		return Page{}, 0, formatErr("IFD of %d entries", n)
	}
	b, err = f.readAt(off+2, 12*n+4)
	if err != nil {
		return Page{}, 0, err
	}
	tags := make(map[uint16]entry, n)
	for i := range n {
		e := b[12*i:]
		tag, typ := f.bo.Uint16(e), f.bo.Uint16(e[2:])
		cnt := int64(f.bo.Uint32(e[4:]))
		if typ == 0 || int(typ) >= len(typeSize) {
			continue // unknown types are skipped, as the spec says
		}
		ent := entry{typ: typ, count: cnt, off: off + 2 + 12*i + 8}
		if cnt*typeSize[typ] > 4 {
			ent.off = int64(f.bo.Uint32(e[8:]))
		}
		if _, dup := tags[tag]; !dup {
			tags[tag] = ent
		}
	}
	next := int64(f.bo.Uint32(b[12*n:]))
	p, err := f.page(tags)
	return p, next, err
}

// uints reads an integer array value, at most max entries.
func (f *File) uints(e entry, max int64) ([]uint64, error) {
	switch e.typ {
	case tByte, tShort, tLong, tIFD, tUndefined:
	default:
		return nil, formatErr("type %d where an integer belongs", e.typ)
	}
	if e.count > max {
		return nil, formatErr("%d values, at most %d expected", e.count, max)
	}
	sz := typeSize[e.typ]
	b, err := f.readAt(e.off, e.count*sz)
	if err != nil {
		return nil, err
	}
	v := make([]uint64, e.count)
	for i := range v {
		switch sz {
		case 1:
			v[i] = uint64(b[i])
		case 2:
			v[i] = uint64(f.bo.Uint16(b[2*i:]))
		default:
			v[i] = uint64(f.bo.Uint32(b[4*i:]))
		}
	}
	return v, nil
}

// uint reads the first value of an integer tag, or def when absent.
func (f *File) uint(tags map[uint16]entry, tag uint16, def uint64) (uint64, error) {
	e, ok := tags[tag]
	if !ok || e.count == 0 {
		return def, nil
	}
	v, err := f.uints(entry{typ: e.typ, count: 1, off: e.off}, 1)
	if err != nil {
		return 0, err
	}
	return v[0], nil
}

// rational reads the first RATIONAL of a tag, or 0.
func (f *File) rational(tags map[uint16]entry, tag uint16) float64 {
	e, ok := tags[tag]
	if !ok || e.typ != tRational || e.count == 0 {
		return 0
	}
	b, err := f.readAt(e.off, 8)
	if err != nil {
		return 0
	}
	num, den := f.bo.Uint32(b), f.bo.Uint32(b[4:])
	if den == 0 {
		return 0
	}
	return float64(num) / float64(den)
}

// blobEntry returns a byte-valued tag's entry, or the zero entry when it
// is absent or not bytes. Open records only where the value is; the
// bytes are read when asked for.
func blobEntry(tags map[uint16]entry, tag uint16) entry {
	e, ok := tags[tag]
	if !ok || (e.typ != tByte && e.typ != tUndefined && e.typ != tASCII) {
		return entry{}
	}
	return e
}

// blob reads a byte-valued entry of at most max bytes: nil when absent,
// ErrTooLarge when longer.
func (f *File) blob(e entry, max int64) ([]byte, error) {
	if e.typ == 0 || e.count == 0 {
		return nil, nil
	}
	if e.count > max {
		return nil, fmt.Errorf("%w: %d-byte metadata value, limit %d", ErrTooLarge, e.count, max)
	}
	return f.readAt(e.off, e.count)
}

// ICC reads page i's embedded colour profile (tag 34675): nil when it
// has none. Each call reads it from the file into a new slice. Errors:
// ErrTooLarge over 16 MiB, ErrFormat when it lies past the end of the
// file, or the reader's error.
func (f *File) ICC(i int) ([]byte, error) {
	if i < 0 || i >= len(f.Pages) {
		return nil, fmt.Errorf("tiff: page %d out of range", i)
	}
	return f.blob(f.Pages[i].icc, maxMetaBytes)
}

// XMP reads page i's XMP packet (tag 700): nil when it has none. Each
// call reads it from the file into a new slice. Errors as for ICC.
func (f *File) XMP(i int) ([]byte, error) {
	if i < 0 || i >= len(f.Pages) {
		return nil, fmt.Errorf("tiff: page %d out of range", i)
	}
	return f.blob(f.Pages[i].xmp, maxMetaBytes)
}

// Tags this package reads.
const (
	tagWidth        = 256
	tagHeight       = 257
	tagBPS          = 258
	tagCompression  = 259
	tagPhotometric  = 262
	tagFillOrder    = 266
	tagStripOffsets = 273
	tagSPP          = 277
	tagRowsPerStrip = 278
	tagStripCounts  = 279
	tagXRes         = 282
	tagYRes         = 283
	tagPlanar       = 284
	tagT4Options    = 292
	tagResUnit      = 296
	tagPredictor    = 317
	tagColorMap     = 320
	tagTileWidth    = 322
	tagTileHeight   = 323
	tagTileOffsets  = 324
	tagTileCounts   = 325
	tagExtra        = 338
	tagSampleFormat = 339
	tagJPEGTables   = 347
	tagXMP          = 700
	tagICC          = 34675

	// Tags that only say what a page is (Page.Reduced and the like).
	tagNewSubfileType = 254
	tagSubfileType    = 255
	tagOrientation    = 274
	tagSubIFDs        = 330
	tagExifIFD        = 34665
	tagDNGVersion     = 50706
)

// kind fills in what the tags say a page is. A tag that cannot be read
// counts as absent: none of these is needed to decode the page.
func (f *File) kind(tags map[uint16]entry, p *Page) {
	value := func(tag uint16) uint64 {
		v, err := f.uint(tags, tag, 0)
		if err != nil {
			return 0
		}
		return v
	}
	sub := value(tagNewSubfileType)
	p.Reduced = sub&1 != 0 || value(tagSubfileType) == 2
	p.Mask = sub&4 != 0
	p.Orientation = 1
	if o := value(tagOrientation); o >= 1 && o <= 8 {
		p.Orientation = int(o)
	}
	_, p.HasSubIFDs = tags[tagSubIFDs]
	_, p.DNG = tags[tagDNGVersion]
	if off := value(tagExifIFD); off != 0 {
		p.Camera = f.camera(int64(off))
	}
}

// camera reports whether the Exif directory at off has a tag that says how
// a picture was taken. Pages may share a directory, which is read once, and
// directories that overlap are not read without end: past as many bytes of
// them as the file has, and a megabyte more, the answer is false.
func (f *File) camera(off int64) bool {
	if found, ok := f.cameras[off]; ok {
		return found
	}
	found := false
	if b, err := f.readAt(off, 2); err == nil {
		n := int64(f.bo.Uint16(b))
		if n <= maxIFDEntries && f.exifRead+12*n <= f.size+1<<20 {
			f.exifRead += 12 * n
			if b, err = f.readAt(off+2, 12*n); err == nil {
				for i := int64(0); i < n && !found; i++ {
					switch f.bo.Uint16(b[12*i:]) {
					case 0x829A, 0x829D, 0x8827, 0x920A: // ExposureTime, FNumber, ISO, FocalLength
						found = true
					}
				}
			}
		}
	}
	if f.cameras == nil {
		f.cameras = map[int64]bool{}
	}
	f.cameras[off] = found
	return found
}

// page fills a Page from an IFD's tags. Errors here are structural; what
// is unsupported is reported by File.Decode.
func (f *File) page(tags map[uint16]entry) (Page, error) {
	var p Page
	var err error
	get := func(tag uint16, def uint64) int {
		if err != nil {
			return 0
		}
		var v uint64
		v, err = f.uint(tags, tag, def)
		return int(min(v, math.MaxInt32))
	}
	p.Width = get(tagWidth, 0)
	p.Height = get(tagHeight, 0)
	p.SamplesPerPixel = get(tagSPP, 1)
	comp := get(tagCompression, 1)
	if comp == 32946 {
		comp = int(CompressionDeflate)
	}
	p.Compression = Compression(comp)
	p.Photometric = Photometric(get(tagPhotometric, 0))
	p.noPhotometric = tags[tagPhotometric].count == 0
	p.fillOrder2 = get(tagFillOrder, 1) == 2
	if p.Compression == CompressionCCITTGroup3 {
		p.t4Options = get(tagT4Options, 0)
	}
	p.Predictor = get(tagPredictor, 1)
	p.Planar = get(tagPlanar, 1) == 2
	p.sampleFormat = get(tagSampleFormat, 1)
	p.ResolutionUnit = get(tagResUnit, 2)
	if err != nil {
		return p, err
	}
	if p.Width == 0 || p.Height == 0 {
		return p, formatErr("missing or zero ImageWidth or ImageLength")
	}
	if p.SamplesPerPixel == 0 || p.SamplesPerPixel > 16 {
		return p, formatErr("%d samples per pixel", p.SamplesPerPixel)
	}
	p.BitsPerSample = 1
	if e, ok := tags[tagBPS]; ok {
		v, err := f.uints(e, 16)
		if err != nil {
			return p, err
		}
		if len(v) > 0 {
			p.BitsPerSample = int(min(v[0], 64))
			for _, x := range v[1:] {
				if x != v[0] {
					p.bpsErr = fmt.Errorf("%w: different bits per sample %v", ErrUnsupported, v)
				}
			}
		}
	}
	extra := 0
	if e, ok := tags[tagExtra]; ok {
		if v, err := f.uints(e, 16); err == nil && len(v) > 0 {
			extra = len(v)
			switch v[0] {
			case 1:
				p.Alpha = AlphaAssociated
			case 2:
				p.Alpha = AlphaUnassociated
			}
		}
	}
	if p.noPhotometric {
		// Required, but left out by some writers: take what libtiff
		// takes.
		switch {
		case p.SamplesPerPixel-extra == 3:
			p.Photometric = PhotometricRGB
		case p.isCCITT():
			p.Photometric = PhotometricWhiteIsZero
		default:
			p.Photometric = PhotometricBlackIsZero
		}
	}
	p.XResolution = f.rational(tags, tagXRes)
	p.YResolution = f.rational(tags, tagYRes)
	f.kind(tags, &p)
	p.icc = blobEntry(tags, tagICC)
	p.xmp = blobEntry(tags, tagXMP)
	p.jpegTables = blobEntry(tags, tagJPEGTables)

	// A tile width makes the page tiled, as in libtiff, which also takes
	// the strip tags for the tile ones: old SGI writers listed their
	// tiles under StripOffsets and StripByteCounts.
	either := func(tag, other uint16) entry {
		if e, ok := tags[tag]; ok {
			return e
		}
		return tags[other]
	}
	_, hasWidth := tags[tagTileWidth]
	if _, hasOffsets := tags[tagTileOffsets]; hasWidth || hasOffsets {
		p.Tiled = true
		p.offsets = either(tagTileOffsets, tagStripOffsets)
		p.counts = either(tagTileCounts, tagStripCounts)
		if p.offsets.typ == 0 {
			return p, formatErr("no strip or tile offsets")
		}
		p.TileWidth = get(tagTileWidth, 0)
		p.TileHeight = get(tagTileHeight, 0)
		if err != nil {
			return p, err
		}
		if p.TileWidth == 0 || p.TileHeight == 0 {
			return p, formatErr("tiles without a tile size")
		}
	} else {
		var ok bool
		p.offsets, ok = tags[tagStripOffsets]
		if !ok {
			return p, formatErr("no strip or tile offsets")
		}
		p.counts = tags[tagStripCounts]
		p.TileWidth = p.Width
		p.TileHeight = min(get(tagRowsPerStrip, math.MaxUint32), p.Height)
		if err != nil {
			return p, err
		}
		if p.TileHeight == 0 {
			p.TileHeight = p.Height
		}
	}
	if p.Photometric == PhotometricPalette && p.BitsPerSample <= 8 && p.BitsPerSample > 0 {
		if e, ok := tags[tagColorMap]; ok {
			n := 1 << p.BitsPerSample
			v, err := f.uints(e, 3*int64(n))
			if err == nil && len(v) == 3*n {
				p.Palette = make(color.Palette, n)
				for i := range n {
					p.Palette[i] = color.RGBA{uint8(v[i] >> 8), uint8(v[n+i] >> 8), uint8(v[2*n+i] >> 8), 255}
				}
			}
		}
	}
	return p, nil
}
