package tiff

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io"
	"math"
	"math/bits"

	"git.radon.win/radon/radgo/radlib/internal/ccitt"
	"git.radon.win/radon/radgo/radlib/internal/jpegrecode"
)

func init() {
	image.RegisterFormat("tiff", "II*\x00", Decode, DecodeConfig)
	image.RegisterFormat("tiff", "MM\x00*", Decode, DecodeConfig)
}

// check reports why page p cannot be decoded, or nil.
func (p *Page) check(maxPixels int64) error {
	if p.bpsErr != nil {
		return p.bpsErr
	}
	if p.sampleFormat != 1 {
		return fmt.Errorf("%w: SampleFormat %d", ErrUnsupported, p.sampleFormat)
	}
	if px := int64(p.Width) * int64(p.Height); px > maxPixels {
		return fmt.Errorf("%w: %dx%d pixels, limit %d", ErrTooLarge, p.Width, p.Height, maxPixels)
	}
	switch p.Compression {
	case CompressionNone, CompressionLZW, CompressionDeflate, CompressionPackBits, CompressionJPEG:
	case CompressionCCITTRLE, CompressionCCITTGroup3, CompressionCCITTGroup4:
		if p.BitsPerSample != 1 || p.SamplesPerPixel != 1 {
			return fmt.Errorf("%w: CCITT compression with %d samples of %d bits", ErrUnsupported, p.SamplesPerPixel, p.BitsPerSample)
		}
		if p.TileWidth > ccitt.MaxColumns {
			return fmt.Errorf("%w: CCITT rows of %d pixels, limit %d", ErrTooLarge, p.TileWidth, ccitt.MaxColumns)
		}
	default:
		return fmt.Errorf("%w: compression %d", ErrUnsupported, p.Compression)
	}
	if p.Compression == CompressionJPEG {
		if p.Planar {
			return fmt.Errorf("%w: planar JPEG", ErrUnsupported)
		}
		// image/jpeg decodes 8-bit samples only. The page's work bound
		// (see layout) scales with BitsPerSample, so it must be checked
		// here too.
		spp := p.SamplesPerPixel
		var ok bool
		switch p.Photometric {
		case PhotometricWhiteIsZero, PhotometricBlackIsZero:
			ok = spp == 1
		case PhotometricRGB:
			ok = spp == 3 || spp == 4
		case PhotometricYCbCr:
			ok = spp == 3
		case PhotometricSeparated:
			ok = spp == 4
		}
		if !ok || p.BitsPerSample != 8 {
			return fmt.Errorf("%w: JPEG with photometric %d and %d samples of %d bits", ErrUnsupported, p.Photometric, spp, p.BitsPerSample)
		}
		return nil
	}
	if p.Predictor != 1 && p.Predictor != 2 {
		return fmt.Errorf("%w: predictor %d", ErrUnsupported, p.Predictor)
	}
	if p.Predictor == 2 && p.BitsPerSample != 8 && p.BitsPerSample != 16 {
		return fmt.Errorf("%w: predictor with %d-bit samples", ErrUnsupported, p.BitsPerSample)
	}
	bps, spp := p.BitsPerSample, p.SamplesPerPixel
	ok := false
	switch p.Photometric {
	case PhotometricWhiteIsZero, PhotometricBlackIsZero:
		ok = (spp == 1 && (bps == 1 || bps == 2 || bps == 4 || bps == 8 || bps == 16)) ||
			(spp >= 2 && (bps == 8 || bps == 16))
	case PhotometricPalette:
		ok = spp == 1 && bps >= 1 && bps <= 8
		if ok && p.Palette == nil {
			return formatErr("palette page without a ColorMap")
		}
	case PhotometricRGB:
		ok = spp >= 3 && (bps == 8 || bps == 16)
	case PhotometricSeparated:
		ok = spp >= 4 && (bps == 8 || bps == 16)
	}
	if !ok {
		return fmt.Errorf("%w: photometric %d with %d samples of %d bits", ErrUnsupported, p.Photometric, spp, bps)
	}
	return nil
}

// Decode decodes page i. The image type follows the page: Gray, Gray16,
// Paletted, RGBA, NRGBA (unassociated alpha), RGBA64, NRGBA64 or CMYK
// (see the package doc). Errors: ErrFormat, ErrTooLarge, ErrUnsupported,
// or the reader's error. A strip or tile whose data decodes short leaves
// the rest of its pixels zero, as libtiff does; one whose data lies past
// the end of the file is ErrFormat.
func (f *File) Decode(i int) (image.Image, error) {
	if i < 0 || i >= len(f.Pages) {
		return nil, fmt.Errorf("tiff: page %d out of range", i)
	}
	p := &f.Pages[i]
	if err := p.check(f.d.maxPixels()); err != nil {
		return nil, err
	}
	l, err := f.layout(p)
	if err != nil {
		return nil, err
	}
	if p.Compression == CompressionJPEG {
		return f.decodeJPEG(p, l)
	}
	dst, put := newDest(p)
	spp := p.SamplesPerPixel
	planes := 1
	if p.Planar {
		planes = spp
	}
	bufs := make([][]byte, planes)
	budget := l.readBudget(f.size)
	var zr inflater
	var vals [16]uint32
	for cy := range l.down {
		for cx := range l.across {
			for pl := range planes {
				n := (pl*l.down+cy)*l.across + cx
				if bufs[pl] == nil {
					bufs[pl] = make([]byte, l.chunkBytes)
				}
				if err := f.chunk(p, l, n, bufs[pl], &budget, &zr); err != nil {
					return nil, err
				}
			}
			x0, y0 := cx*p.TileWidth, cy*p.TileHeight
			w, h := min(p.TileWidth, p.Width-x0), min(p.TileHeight, p.Height-y0)
			for y := range h {
				for x := range w {
					for s := range spp {
						if p.Planar {
							vals[s] = sample(bufs[s], int64(y)*l.rowBytes, x, p.BitsPerSample, f)
						} else {
							vals[s] = sample(bufs[0], int64(y)*l.rowBytes, x*spp+s, p.BitsPerSample, f)
						}
					}
					put(x0+x, y0+y, vals[:spp])
				}
			}
		}
	}
	return dst, nil
}

// layout is a page's chunk grid.
type layout struct {
	across, down int
	rowBytes     int64 // bytes in a row of one chunk (one plane)
	chunkBytes   int64
	workBound    int64 // bytes of decompression work allowed for the page
	offsets      []uint64
	counts       []uint64
}

// chunkAllowance is how much of the fixed cost of strips and tiles (see
// chunkCost) a page may have beyond its work bound, so that a small
// MaxPixels does not refuse a page of ordinary small ones.
const chunkAllowance = 1 << 30

// chunkCost is about what decoding one strip or tile costs before its
// first pixel, in bytes of decompression work.
func (p *Page) chunkCost() int64 {
	switch p.Compression {
	case CompressionJPEG:
		return 32 << 10 // two image/jpeg decoders
	case CompressionDeflate, CompressionLZW:
		return 4 << 10 // cleared tables
	}
	return 0
}

func (f *File) layout(p *Page) (layout, error) {
	var l layout
	if int64(p.TileWidth)*int64(p.TileHeight) > f.d.maxPixels() {
		return l, fmt.Errorf("%w: %dx%d tile or strip", ErrTooLarge, p.TileWidth, p.TileHeight)
	}
	l.across = (p.Width + p.TileWidth - 1) / p.TileWidth
	l.down = (p.Height + p.TileHeight - 1) / p.TileHeight
	planes := 1
	spp := int64(p.SamplesPerPixel)
	if p.Planar {
		planes, spp = p.SamplesPerPixel, 1
	}
	n := satMul(satMul(int64(l.across), int64(l.down)), int64(planes))
	if n > maxChunks {
		return l, fmt.Errorf("%w: %d strips or tiles", ErrTooLarge, n)
	}
	// Saturating: with no pixel limit a tile may hold more than 2^63 bytes.
	l.rowBytes = satAdd(satMul(satMul(int64(p.TileWidth), spp), int64(p.BitsPerSample)), 7) / 8
	l.chunkBytes = satMul(l.rowBytes, int64(p.TileHeight))
	// The buffers of one strip or tile (one per plane) are at most the
	// bytes of the largest image a page at the pixel limit decodes to
	// (RGBA64, 8 bytes a pixel), whatever SamplesPerPixel and
	// BitsPerSample say (up to 128 bytes a pixel).
	if bufMax := 8 * f.d.maxPixels(); satMul(l.chunkBytes, int64(planes)) > bufMax {
		return l, fmt.Errorf("%w: %d strip or tile buffers of %d bytes, limit %d in all", ErrTooLarge, planes, l.chunkBytes, bufMax)
	}
	// Strips or tiles that overhang the page (a huge tile on a small
	// page) cost work beyond the page's pixels; bound the total by what
	// a page at the pixel limit would cost.
	pixelBytes := (int64(p.SamplesPerPixel)*int64(p.BitsPerSample) + 7) / 8
	l.workBound = satAdd(satMul(4*f.d.maxPixels(), pixelBytes), 1<<20)
	work := l.chunkBytes
	if p.isCCITT() {
		// The work is in the pixels, not in the packed bytes: a row can
		// change colour at each one.
		work = satMul(work, 8)
	}
	if satMul(n, work) > l.workBound {
		return l, fmt.Errorf("%w: %d strips or tiles of %d bytes", ErrTooLarge, n, l.chunkBytes)
	}
	// Setting up the decoder costs the same for a strip or tile of one
	// pixel as for a large one.
	if fixed := satMul(n, p.chunkCost()); fixed > satAdd(l.workBound, chunkAllowance) {
		return l, fmt.Errorf("%w: %d strips or tiles of %d bytes", ErrTooLarge, n, l.chunkBytes)
	}
	var err error
	if p.offsets.count < n || (p.counts.count < n && p.counts.typ != 0) {
		return l, formatErr("%d strip or tile offsets for %d", p.offsets.count, n)
	}
	l.offsets, err = f.uints(entry{typ: p.offsets.typ, count: n, off: p.offsets.off}, n)
	if err != nil {
		return l, err
	}
	if p.counts.typ != 0 {
		l.counts, err = f.uints(entry{typ: p.counts.typ, count: n, off: p.counts.off}, n)
		if err != nil {
			return l, err
		}
	} else if n == 1 && p.Compression == CompressionNone {
		// A single uncompressed strip may leave out its byte count.
		l.counts = []uint64{uint64(l.chunkBytes)}
	} else {
		return l, formatErr("no strip or tile byte counts")
	}
	return l, nil
}

// readBudget is how many stored bytes a page's strips or tiles may read
// in all: twice the decoded bytes plus the file once. Strips that share
// their data, or byte counts far over the data they decode to, cannot
// make a small file cost much more than its pixels.
func (l layout) readBudget(fileSize int64) int64 {
	return satAdd(satMul(2*int64(len(l.offsets)), l.chunkBytes), satAdd(fileSize, 1<<16))
}

// raw reads chunk n's stored bytes, at most limit of them, and takes
// what it reads from *budget (ErrTooLarge when that runs out).
func (f *File) raw(l layout, n int, limit int64, budget *int64) ([]byte, error) {
	off, cnt := int64(l.offsets[n]), int64(l.counts[n])
	if off > f.size || cnt > f.size-off {
		return nil, formatErr("strip or tile %d past the end of the file", n)
	}
	cnt = min(cnt, limit)
	if cnt > *budget {
		return nil, fmt.Errorf("%w: strips or tiles read more than %d bytes in all", ErrTooLarge, l.readBudget(f.size))
	}
	*budget -= cnt
	return f.readAt(off, cnt)
}

// inflater is the zlib reader that a page's strips or tiles share: a new
// one for each would allocate its window every time.
type inflater struct {
	src bytes.Reader
	z   io.ReadCloser
}

// reset makes i.z read the stream in src.
func (i *inflater) reset(src []byte) (err error) {
	i.src.Reset(src)
	if i.z == nil {
		i.z, err = zlib.NewReader(&i.src)
		return err
	}
	return i.z.(zlib.Resetter).Reset(&i.src, nil)
}

// chunk reads and decompresses chunk n into dst, which it fills
// completely (zero past what the data gives) and undoes the predictor.
func (f *File) chunk(p *Page, l layout, n int, dst []byte, budget *int64, zr *inflater) error {
	// Compressed data never needs much more than the output (LZW at
	// worst 1.5 times); read no more than that, so a byte count cannot
	// make us read the file.
	limit := 2*int64(len(dst)) + chunkSlack
	if p.isCCITT() {
		// At worst a pixel costs 6 bits (horizontal mode for runs of
		// one pixel) and a row two EOLs with their fill and tag bits.
		limit = 6*int64(len(dst)) + 8*int64(p.TileHeight) + chunkSlack
	}
	src, err := f.raw(l, n, limit, budget)
	if err != nil {
		return err
	}
	if p.fillOrder2 {
		src = bytes.Clone(src)
		for i, b := range src {
			src[i] = bits.Reverse8(b)
		}
	}
	clear(dst)
	switch p.Compression {
	case CompressionNone:
		copy(dst, src)
	case CompressionPackBits:
		unpackBits(dst, src)
	case CompressionCCITTRLE, CompressionCCITTGroup3, CompressionCCITTGroup4:
		return p.unfax(dst, src, l, n)
	case CompressionLZW:
		if _, err := lzwDecode(dst, src); err != nil {
			return err
		}
	case CompressionDeflate:
		if err := zr.reset(src); err != nil {
			return formatErr("strip or tile %d: %v", n, err)
		}
		// A short or broken stream leaves the rest zero.
		io.ReadFull(zr.z, dst)
	}
	if p.Predictor == 2 {
		spp := p.SamplesPerPixel
		if p.Planar {
			spp = 1
		}
		undoPredictor(dst, l.rowBytes, spp, p.BitsPerSample, f)
	}
	return nil
}

func (p *Page) isCCITT() bool {
	return p.Compression >= CompressionCCITTRLE && p.Compression <= CompressionCCITTGroup4
}

// unfax decodes the CCITT data of chunk n into dst. White is 0 whatever
// the page's Photometric says, as in libtiff. Rows that the data does not
// have stay 0.
func (p *Page) unfax(dst, src []byte, l layout, n int) error {
	// The last strip holds only the rows the page still has, and a tile's
	// rows below the page are not needed.
	y0 := n / l.across * p.TileHeight
	c := ccitt.Params{Columns: p.TileWidth, Rows: min(p.TileHeight, p.Height-y0), BlackIs1: true, KeepEmptyRuns: true}
	switch p.Compression {
	case CompressionCCITTRLE:
		c.ByteAlign = true
	case CompressionCCITTGroup3:
		c.EndOfLine = true
		if p.t4Options&1 != 0 { // rows may be 2D
			c.K = 1
		}
		// Bit 1 says that uncompressed mode may be used. Bit 2, fill bits
		// before each EOL, needs nothing: they are skipped anyway.
		c.NoUncompressed = p.t4Options&2 == 0
		// A row damaged on the phone line repeats the row above it.
		c.DamagedRowsBeforeError = c.Rows
	case CompressionCCITTGroup4:
		c.K = -1
	}
	out, err := ccitt.Decode(src, c, int64(len(dst)))
	copy(dst, out)
	switch {
	case errors.Is(err, ccitt.ErrUncompressed):
		return fmt.Errorf("%w: CCITT uncompressed mode", ErrUnsupported)
	case err != nil:
		return formatErr("strip or tile %d: %v", n, err)
	}
	return nil
}

// undoPredictor reverses horizontal differencing in each row.
func undoPredictor(b []byte, rowBytes int64, spp, bps int, f *File) {
	for r := int64(0); r+rowBytes <= int64(len(b)); r += rowBytes {
		row := b[r : r+rowBytes]
		if bps == 8 {
			for i := spp; i < len(row); i++ {
				row[i] += row[i-spp]
			}
			continue
		}
		for i := 2 * spp; i+1 < len(row); i += 2 {
			v := f.bo.Uint16(row[i:]) + f.bo.Uint16(row[i-2*spp:])
			f.bo.PutUint16(row[i:], v)
		}
	}
}

// sample returns sample number idx of the row at rowOff.
func sample(b []byte, rowOff int64, idx, bps int, f *File) uint32 {
	switch bps {
	case 8:
		return uint32(b[rowOff+int64(idx)])
	case 16:
		return uint32(f.bo.Uint16(b[rowOff+2*int64(idx):]))
	}
	bit := int64(idx) * int64(bps)
	v := b[rowOff+bit/8]
	return uint32(v>>(8-bps-int(bit%8))) & (1<<bps - 1)
}

// newDest makes the destination image for a page and the function that
// stores one pixel's samples into it.
func newDest(p *Page) (image.Image, func(x, y int, s []uint32)) {
	r := image.Rect(0, 0, p.Width, p.Height)
	bps := p.BitsPerSample
	maxv := uint32(1)<<bps - 1
	scale8 := func(v uint32) uint8 { return uint8((v*255 + maxv/2) / maxv) }
	switch p.Photometric {
	case PhotometricWhiteIsZero, PhotometricBlackIsZero:
		inv := p.Photometric == PhotometricWhiteIsZero
		g := func(v uint32) uint32 {
			if inv {
				return maxv - v
			}
			return v
		}
		if p.SamplesPerPixel >= 2 && p.Alpha != AlphaNone {
			return rgbDest(r, bps, p.Alpha, func(s []uint32) (uint32, uint32, uint32, uint32) {
				v := g(s[0])
				return v, v, v, s[1]
			})
		}
		if bps == 16 {
			m := image.NewGray16(r)
			return m, func(x, y int, s []uint32) { m.SetGray16(x, y, color.Gray16{uint16(g(s[0]))}) }
		}
		m := image.NewGray(r)
		return m, func(x, y int, s []uint32) { m.Pix[y*m.Stride+x] = scale8(g(s[0])) }
	case PhotometricPalette:
		m := image.NewPaletted(r, p.Palette)
		return m, func(x, y int, s []uint32) { m.Pix[y*m.Stride+x] = uint8(s[0]) }
	case PhotometricSeparated:
		m := image.NewCMYK(r)
		return m, func(x, y int, s []uint32) {
			i := m.PixOffset(x, y)
			for k := range 4 {
				if bps == 16 {
					m.Pix[i+k] = uint8((s[k]*255 + 32767) / 65535)
				} else {
					m.Pix[i+k] = uint8(s[k])
				}
			}
		}
	}
	// RGB
	a := AlphaNone
	if p.SamplesPerPixel >= 4 {
		a = p.Alpha
	}
	return rgbDest(r, bps, a, func(s []uint32) (uint32, uint32, uint32, uint32) {
		if a == AlphaNone {
			return s[0], s[1], s[2], maxv
		}
		return s[0], s[1], s[2], s[3]
	})
}

// rgbDest makes an RGBA-family image of 8 or 16 bits per channel.
func rgbDest(r image.Rectangle, bps int, a Alpha, get func([]uint32) (uint32, uint32, uint32, uint32)) (image.Image, func(x, y int, s []uint32)) {
	if bps == 16 {
		if a == AlphaUnassociated {
			m := image.NewNRGBA64(r)
			return m, func(x, y int, s []uint32) {
				cr, cg, cb, ca := get(s)
				m.SetNRGBA64(x, y, color.NRGBA64{uint16(cr), uint16(cg), uint16(cb), uint16(ca)})
			}
		}
		m := image.NewRGBA64(r)
		return m, func(x, y int, s []uint32) {
			cr, cg, cb, ca := get(s)
			cr, cg, cb = min(cr, ca), min(cg, ca), min(cb, ca)
			m.SetRGBA64(x, y, color.RGBA64{uint16(cr), uint16(cg), uint16(cb), uint16(ca)})
		}
	}
	if a == AlphaUnassociated {
		m := image.NewNRGBA(r)
		return m, func(x, y int, s []uint32) {
			cr, cg, cb, ca := get(s)
			i := m.PixOffset(x, y)
			m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = uint8(cr), uint8(cg), uint8(cb), uint8(ca)
		}
	}
	m := image.NewRGBA(r)
	return m, func(x, y int, s []uint32) {
		cr, cg, cb, ca := get(s)
		// Associated alpha: a colour above alpha is invalid; clamp.
		cr, cg, cb = min(cr, ca), min(cg, ca), min(cb, ca)
		i := m.PixOffset(x, y)
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = uint8(cr), uint8(cg), uint8(cb), uint8(ca)
	}
}

// decodeJPEG decodes a page with JPEG compression (TIFF Technical Note 2):
// each strip or tile is a JPEG stream, sharing the JPEGTables. The page's
// Photometric says what the components are, whatever the stream's own
// markers say (see colourMarkers).
func (f *File) decodeJPEG(p *Page, l layout) (image.Image, error) {
	dst := newJPEGDest(p)
	raw, err := f.blob(p.jpegTables, maxJPEGTables)
	if err != nil {
		return nil, err
	}
	tables, err := compactTables(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: JPEGTables: %v", ErrFormat, err)
	}
	limit := satAdd(satMul(satMul(int64(p.TileWidth), int64(p.TileHeight)), 2*int64(p.SamplesPerPixel)), chunkSlack)
	budget := l.readBudget(f.size)
	// image/jpeg parses the tables with every strip or tile, twice
	// (DecodeConfig and Decode). Their size is bounded by compactTables;
	// their total is charged to the page's work bound (see layout).
	work := l.workBound
	var buf, marked []byte
	for cy := range l.down {
		for cx := range l.across {
			n := cy*l.across + cx
			src, err := f.raw(l, n, limit, &budget)
			if err != nil {
				return nil, err
			}
			cost := 2 * int64(len(tables)+len(src))
			if cost > work {
				return nil, fmt.Errorf("%w: JPEG strips or tiles parse more than %d bytes in all", ErrTooLarge, l.workBound)
			}
			work -= cost
			if len(tables) > 0 && len(src) > 2 {
				buf = append(append(buf[:0], tables...), src[2:]...) // the tables in place of the chunk's SOI
				src = buf
			}
			marked = colourMarkers(marked[:0], src, p)
			src = marked
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(src))
			if err != nil {
				return nil, fmt.Errorf("%w: JPEG strip or tile %d: %w", ErrFormat, n, err)
			}
			// Charge the decoded samples too: a JPEG of a few hundred
			// bytes can declare 8192x8192 pixels, and every tile may
			// point at the same one.
			cost = int64(cfg.Width) * int64(cfg.Height) * jpegComponents(cfg.ColorModel)
			if cost > work {
				return nil, fmt.Errorf("%w: JPEG strips or tiles decode more than %d bytes in all", ErrTooLarge, l.workBound)
			}
			work -= cost
			x0, y0 := cx*p.TileWidth, cy*p.TileHeight
			w, h := min(p.TileWidth, p.Width-x0), min(p.TileHeight, p.Height-y0)
			if nc := jpegComponents(cfg.ColorModel); nc != int64(p.SamplesPerPixel) {
				return nil, formatErr("JPEG strip or tile %d has %d components, want %d", n, nc, p.SamplesPerPixel)
			}
			if cfg.Width < w || cfg.Height < h || int64(cfg.Width)*int64(cfg.Height) > int64(p.TileWidth)*int64(p.TileHeight) {
				return nil, formatErr("JPEG strip or tile %d is %dx%d, want %dx%d", n, cfg.Width, cfg.Height, w, h)
			}
			m, err := decodeStream(src, cfg, cost, &work)
			if errors.Is(err, ErrTooLarge) {
				return nil, fmt.Errorf("%w: the scans of JPEG strips or tiles cover more than %d bytes in all", ErrTooLarge, l.workBound)
			}
			if err != nil {
				return nil, fmt.Errorf("%w: JPEG strip or tile %d: %w", ErrFormat, n, err)
			}
			if err := putJPEG(dst, p, image.Rect(x0, y0, x0+w, y0+h), m); err != nil {
				return nil, fmt.Errorf("%w: JPEG strip or tile %d: %v", ErrFormat, n, err)
			}
		}
	}
	return dst, nil
}

// newJPEGDest makes the destination image of a JPEG page: Gray, RGBA,
// NRGBA (RGB with unassociated alpha) or CMYK.
func newJPEGDest(p *Page) draw.Image {
	r := image.Rect(0, 0, p.Width, p.Height)
	switch {
	case p.SamplesPerPixel == 1:
		return image.NewGray(r)
	case p.Photometric == PhotometricSeparated:
		return image.NewCMYK(r)
	case p.SamplesPerPixel == 4 && p.Alpha == AlphaUnassociated:
		return image.NewNRGBA(r)
	}
	return image.NewRGBA(r)
}

// putJPEG copies the decoded strip or tile m to the rectangle r of dst.
func putJPEG(dst draw.Image, p *Page, r image.Rectangle, m image.Image) error {
	if p.SamplesPerPixel != 4 {
		draw.Draw(dst, r, m, m.Bounds().Min, draw.Src)
		if g, ok := dst.(*image.Gray); ok && p.Photometric == PhotometricWhiteIsZero {
			for y := r.Min.Y; y < r.Max.Y; y++ {
				row := g.Pix[g.PixOffset(r.Min.X, y):g.PixOffset(r.Max.X, y)]
				for i := range row {
					row[i] = ^row[i]
				}
			}
		}
		return nil
	}
	// image/jpeg gives four components marked as not transformed (see
	// colourMarkers) as CMYK, inverted as Adobe's files store it. Here
	// they are the stored values, so invert them back.
	c, ok := m.(*image.CMYK)
	if !ok {
		return fmt.Errorf("four components decoded as %T", m)
	}
	var pix []byte
	var offset func(x, y int) int
	switch dst := dst.(type) {
	case *image.CMYK:
		pix, offset = dst.Pix, dst.PixOffset
	case *image.NRGBA:
		pix, offset = dst.Pix, dst.PixOffset
	case *image.RGBA:
		pix, offset = dst.Pix, dst.PixOffset
	}
	_, rgb := dst.(*image.RGBA)
	for y := range r.Dy() {
		s := c.Pix[c.PixOffset(c.Rect.Min.X, c.Rect.Min.Y+y):][:4*r.Dx()]
		d := pix[offset(r.Min.X, r.Min.Y+y):][:4*r.Dx()]
		for i := range d {
			d[i] = ^s[i]
		}
		if !rgb {
			continue
		}
		for i := 0; i < len(d); i += 4 {
			switch p.Alpha {
			case AlphaNone: // the fourth sample is not alpha
				d[i+3] = 255
			default: // associated: a colour above alpha is invalid
				d[i], d[i+1], d[i+2] = min(d[i], d[i+3]), min(d[i+1], d[i+3]), min(d[i+2], d[i+3])
			}
		}
	}
	return nil
}

// colourMarkers appends to dst the JPEG stream src with the markers that
// make image/jpeg read its components as the page says they are. TIFF
// Technical Note 2 puts the colour space in the Photometric tag, and
// libtiff goes by that alone; image/jpeg guesses it from JFIF and Adobe
// markers, which a strip or tile need not have and which may disagree.
// Grey needs nothing, nor does a page without the tag.
func colourMarkers(dst, src []byte, p *Page) []byte {
	if p.SamplesPerPixel == 1 || p.noPhotometric || len(src) < 2 || src[0] != 0xff || src[1] != 0xd8 {
		return append(dst, src...)
	}
	dst = append(dst, 0xff, 0xd8)
	if p.Photometric == PhotometricYCbCr {
		dst = append(dst, 0xff, 0xe0, 0, 7, 'J', 'F', 'I', 'F', 0)
	} else { // Adobe APP14, transform 0: components as stored
		dst = append(dst, 0xff, 0xee, 0, 14, 'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, 0)
	}
	// Leave out the stream's own JFIF and Adobe markers.
	i := 2
	for i+4 <= len(src) && src[i] == 0xff {
		m := src[i+1]
		if m == 0xff { // fill byte
			i++
			continue
		}
		n := int(src[i+2])<<8 | int(src[i+3])
		if m == 0xda || n < 2 || i+2+n > len(src) {
			break
		}
		if m != 0xe0 && m != 0xee {
			dst = append(dst, src[i:i+2+n]...)
		}
		i += 2 + n
	}
	return append(dst, src[i:]...)
}

// freeScans is how many scans of a JPEG strip or tile its decoded samples
// pay for. A progressive JPEG has about ten.
const freeScans = 16

// decodeStream decodes one strip or tile, whose samples (cfg's pixels times
// its components) the caller has taken from *work. It takes there what the
// stream costs beyond that, and gives ErrTooLarge when that runs out.
func decodeStream(src []byte, cfg image.Config, samples int64, work *int64) (image.Image, error) {
	charge := func(n int64) error {
		if n > *work {
			return ErrTooLarge
		}
		*work -= n
		return nil
	}
	// A scan of a few bytes can pass over the whole image. 0xff is never
	// followed by 0xda in coded data, so this counts every scan. Each works
	// on whole units, of up to 32 x 32 pixels.
	if scans := int64(bytes.Count(src, []byte{0xff, 0xda})); scans > freeScans {
		area := int64(cfg.Width+31) &^ 31 * (int64(cfg.Height+31) &^ 31)
		if err := charge(satMul(scans-freeScans, area)); err != nil {
			return nil, err
		}
	}
	// image/jpeg goes first, so that whatever it decodes stays as it is, also
	// where the restart interval is counted wrongly, as image/jpeg does.
	m, err := jpeg.Decode(bytes.NewReader(src))
	if err == nil || !jpegrecode.Needed(src) {
		return m, err
	}
	// Recode takes a stream that lost its end; here that is damage.
	if bytes.LastIndex(src, []byte{0xff, 0xd9}) < bytes.LastIndex(src, []byte{0xff, 0xda}) {
		return nil, err
	}
	// Valid, but image/jpeg fails on it (#144): another pass over the stream
	// and its samples.
	if err := charge(satAdd(int64(len(src)), samples)); err != nil {
		return nil, err
	}
	out, err := jpegrecode.Recode(src, int64(cfg.Width)*int64(cfg.Height))
	if err != nil {
		return nil, err
	}
	return jpeg.Decode(bytes.NewReader(out))
}

// jpegComponents is the number of components image/jpeg decodes for a
// stream of colour model m.
func jpegComponents(m color.Model) int64 {
	switch m {
	case color.GrayModel:
		return 1
	case color.YCbCrModel, color.RGBAModel:
		return 3
	}
	return 4 // CMYK
}

// chunkSlack is how many stored bytes a strip or tile may have beyond
// twice its decoded size: headers and end markers of a tiny strip.
const chunkSlack = 4 << 10

// compactTables reduces a JPEGTables value (SOI, DQT and DHT segments,
// EOI) to SOI plus the last DQT and DHT definition of each table, so
// what is handed to image/jpeg with each strip or tile is at most about
// 2.7 KiB however the value is padded. It is parsed once per page.
// Other segments (COM, APPn) are dropped.
func compactTables(b []byte) ([]byte, error) {
	if len(b) == 0 {
		return nil, nil
	}
	if len(b) < 2 || b[0] != 0xff || b[1] != 0xd8 {
		return nil, errors.New("no SOI")
	}
	var dqt [4][]byte // per table id: precision/id byte and values
	var dht [2][4][]byte
	for i := 2; i < len(b); {
		if b[i] != 0xff {
			return nil, errors.New("bad marker")
		}
		if i+1 >= len(b) {
			return nil, errors.New("truncated marker")
		}
		m := b[i+1]
		if m == 0xff { // fill byte
			i++
			continue
		}
		if m == 0xd9 { // EOI
			break
		}
		if i+4 > len(b) {
			return nil, errors.New("truncated segment")
		}
		n := int(b[i+2])<<8 | int(b[i+3])
		if n < 2 || i+2+n > len(b) {
			return nil, errors.New("bad segment length")
		}
		seg := b[i+4 : i+2+n]
		i += 2 + n
		switch m {
		case 0xdb: // DQT: one or more tables
			for len(seg) > 0 {
				size := 65
				if seg[0]>>4 != 0 {
					size = 129
				}
				id := seg[0] & 15
				if len(seg) < size || id > 3 {
					return nil, errors.New("bad DQT")
				}
				dqt[id] = seg[:size]
				seg = seg[size:]
			}
		case 0xc4: // DHT: one or more tables
			for len(seg) > 0 {
				if len(seg) < 17 {
					return nil, errors.New("bad DHT")
				}
				class, id := seg[0]>>4, seg[0]&15
				total := 0
				for _, c := range seg[1:17] {
					total += int(c)
				}
				size := 17 + total
				if class > 1 || id > 3 || total > 256 || len(seg) < size {
					return nil, errors.New("bad DHT")
				}
				dht[class][id] = seg[:size]
				seg = seg[size:]
			}
		}
	}
	out := []byte{0xff, 0xd8}
	put := func(marker byte, v []byte) {
		if v != nil {
			out = append(out, 0xff, marker, byte((len(v)+2)>>8), byte(len(v)+2))
			out = append(out, v...)
		}
	}
	for _, v := range dqt {
		put(0xdb, v)
	}
	for _, c := range dht {
		for _, v := range c {
			put(0xc4, v)
		}
	}
	if len(out) == 2 {
		return nil, nil // nothing to share
	}
	return out, nil
}

// maxStream is how many bytes Decode reads from a plain io.Reader. It
// stays below math.MaxInt64, so one more byte can be asked for.
func maxStream(maxPixels int64) int64 {
	return min(satAdd(8*maxPixels, 16<<20), math.MaxInt64-1)
}

// open makes a File from r: directly when r is an io.ReaderAt and an
// io.Seeker, else from the stream read into memory.
func (d *Decoder) open(r io.Reader) (*File, error) {
	if ra, ok := r.(interface {
		io.ReaderAt
		io.Seeker
	}); ok {
		cur, err1 := ra.Seek(0, io.SeekCurrent)
		end, err2 := ra.Seek(0, io.SeekEnd)
		if err1 == nil && err2 == nil && cur == 0 {
			return d.Open(ra, end)
		}
		if err1 == nil {
			ra.Seek(cur, io.SeekStart)
		}
	}
	lim := maxStream(d.maxPixels())
	b, err := io.ReadAll(io.LimitReader(r, lim+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > lim {
		return nil, fmt.Errorf("%w: stream longer than %d bytes", ErrTooLarge, lim)
	}
	return d.Open(bytes.NewReader(b), int64(len(b)))
}

// Decode reads the first page of a TIFF file from r with the default
// limits. It is registered with image.Decode as "tiff". When r is an
// io.ReaderAt and io.Seeker at offset 0 (an *os.File, a *bytes.Reader),
// only the parts of the file the page uses are read; otherwise the
// stream is read into memory, at most 8*DefaultMaxPixels + 16 MiB bytes
// (ErrTooLarge past that).
func Decode(r io.Reader) (image.Image, error) {
	var d Decoder
	f, err := d.open(r)
	if err != nil {
		return nil, err
	}
	return f.Decode(0)
}

// DecodeConfig returns the first page's size and the colour model of the
// image Decode returns.
func DecodeConfig(r io.Reader) (image.Config, error) {
	var d Decoder
	f, err := d.open(r)
	if err != nil {
		return image.Config{}, err
	}
	p := &f.Pages[0]
	if err := p.check(math.MaxInt64); err != nil && !errors.Is(err, ErrTooLarge) {
		return image.Config{}, err
	}
	return image.Config{ColorModel: p.colorModel(), Width: p.Width, Height: p.Height}, nil
}

func (p *Page) colorModel() color.Model {
	if p.Compression == CompressionJPEG {
		q := *p
		q.Width, q.Height = 1, 1
		return newJPEGDest(&q).ColorModel()
	}
	m, _ := newDest(&Page{Width: 1, Height: 1, BitsPerSample: p.BitsPerSample, SamplesPerPixel: p.SamplesPerPixel,
		Photometric: p.Photometric, Alpha: p.Alpha, Palette: p.Palette})
	return m.ColorModel()
}
