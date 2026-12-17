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
	default:
		return fmt.Errorf("%w: compression %d", ErrUnsupported, p.Compression)
	}
	if p.Compression == CompressionJPEG {
		if p.Planar {
			return fmt.Errorf("%w: planar JPEG", ErrUnsupported)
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
	var vals [16]uint32
	for cy := range l.down {
		for cx := range l.across {
			for pl := range planes {
				n := (pl*l.down+cy)*l.across + cx
				if bufs[pl] == nil {
					bufs[pl] = make([]byte, l.chunkBytes)
				}
				if err := f.chunk(p, l, n, bufs[pl]); err != nil {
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
	offsets      []uint64
	counts       []uint64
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
	n := int64(l.across) * int64(l.down) * int64(planes)
	if n > maxChunks {
		return l, fmt.Errorf("%w: %d strips or tiles", ErrTooLarge, n)
	}
	l.rowBytes = (int64(p.TileWidth)*spp*int64(p.BitsPerSample) + 7) / 8
	l.chunkBytes = l.rowBytes * int64(p.TileHeight)
	// Strips or tiles that overhang the page (a huge tile on a small
	// page) cost work beyond the page's pixels; bound the total by what
	// a page at the pixel limit would cost.
	pixelBytes := (int64(p.SamplesPerPixel)*int64(p.BitsPerSample) + 7) / 8
	if n*l.chunkBytes > 4*f.d.maxPixels()*pixelBytes+1<<20 {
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

// raw reads chunk n's stored bytes, at most limit of them.
func (f *File) raw(l layout, n int, limit int64) ([]byte, error) {
	off, cnt := int64(l.offsets[n]), int64(l.counts[n])
	if off > f.size || cnt > f.size-off {
		return nil, formatErr("strip or tile %d past the end of the file", n)
	}
	return f.readAt(off, min(cnt, limit))
}

// chunk reads and decompresses chunk n into dst, which it fills
// completely (zero past what the data gives) and undoes the predictor.
func (f *File) chunk(p *Page, l layout, n int, dst []byte) error {
	// Compressed data never needs much more than the output; read no
	// more than that, so a byte count cannot make us read the file.
	src, err := f.raw(l, n, 2*int64(len(dst))+1<<16)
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
	case CompressionLZW:
		if _, err := lzwDecode(dst, src); err != nil {
			return err
		}
	case CompressionDeflate:
		zr, err := zlib.NewReader(bytes.NewReader(src))
		if err != nil {
			return formatErr("strip or tile %d: %v", n, err)
		}
		// A short or broken stream leaves the rest zero.
		io.ReadFull(zr, dst)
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
// each strip or tile is a JPEG stream, sharing the JPEGTables.
func (f *File) decodeJPEG(p *Page, l layout) (image.Image, error) {
	r := image.Rect(0, 0, p.Width, p.Height)
	var dst draw.Image
	if p.SamplesPerPixel == 1 {
		dst = image.NewGray(r)
	} else {
		dst = image.NewRGBA(r)
	}
	tables := p.jpegTables
	if len(tables) >= 4 && bytes.HasSuffix(tables, []byte{0xff, 0xd9}) {
		tables = tables[:len(tables)-2]
	}
	limit := int64(p.TileWidth)*int64(p.TileHeight)*int64(p.SamplesPerPixel)*2 + 1<<20
	for cy := range l.down {
		for cx := range l.across {
			n := cy*l.across + cx
			src, err := f.raw(l, n, limit)
			if err != nil {
				return nil, err
			}
			if len(tables) > 2 && len(src) > 2 {
				src = append(bytes.Clone(tables), src[2:]...) // drop the chunk's SOI
			}
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(src))
			if err != nil {
				return nil, fmt.Errorf("%w: JPEG strip or tile %d: %w", ErrFormat, n, err)
			}
			x0, y0 := cx*p.TileWidth, cy*p.TileHeight
			w, h := min(p.TileWidth, p.Width-x0), min(p.TileHeight, p.Height-y0)
			if cfg.Width < w || cfg.Height < h || int64(cfg.Width)*int64(cfg.Height) > int64(p.TileWidth)*int64(p.TileHeight) {
				return nil, formatErr("JPEG strip or tile %d is %dx%d, want %dx%d", n, cfg.Width, cfg.Height, w, h)
			}
			m, err := jpeg.Decode(bytes.NewReader(src))
			if err != nil {
				return nil, fmt.Errorf("%w: JPEG strip or tile %d: %w", ErrFormat, n, err)
			}
			draw.Draw(dst, image.Rect(x0, y0, x0+w, y0+h), m, m.Bounds().Min, draw.Src)
		}
	}
	return dst, nil
}

// maxStream is how many bytes Decode reads from a plain io.Reader.
func maxStream(maxPixels int64) int64 { return 8*maxPixels + 16<<20 }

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
		if p.SamplesPerPixel == 1 {
			return color.GrayModel
		}
		return color.RGBAModel
	}
	m, _ := newDest(&Page{Width: 1, Height: 1, BitsPerSample: p.BitsPerSample, SamplesPerPixel: p.SamplesPerPixel,
		Photometric: p.Photometric, Alpha: p.Alpha, Palette: p.Palette})
	return m.ColorModel()
}
