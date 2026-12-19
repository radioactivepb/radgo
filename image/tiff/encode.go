package tiff

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"io"
	"sort"
)

// Options are the settings for Encode. A nil *Options means no
// compression and no predictor.
type Options struct {
	// Compression is CompressionNone (the zero value means it too),
	// CompressionLZW or CompressionDeflate. Others are ErrUnsupported.
	Compression Compression
	// Predictor applies horizontal differencing (Predictor 2) before
	// LZW or Deflate, which shrinks photographs and gradients. It is
	// ignored without compression and for palette images.
	Predictor bool
}

// stripTarget is the uncompressed size Encode aims for per strip.
const stripTarget = 64 << 10

// Encode writes m as a single-page, little-endian baseline TIFF with
// strips. The layout follows m's type: *image.Gray and *image.Gray16 as
// BlackIsZero grey; *image.Paletted as a palette image (at most 256
// colours, all opaque; else as RGB with alpha); *image.CMYK as CMYK;
// *image.RGBA64 and *image.NRGBA64 as 16-bit RGB; every other image as
// 8-bit RGB. Alpha is written only when
// some pixel is not opaque: as unassociated alpha for NRGBA and NRGBA64
// and for images converted through color.NRGBAModel, as associated alpha
// for RGBA and RGBA64. The file must stay under 4 GiB (ErrTooLarge).
func Encode(w io.Writer, m image.Image, o *Options) error {
	var opt Options
	if o != nil {
		opt = *o
	}
	if opt.Compression == 0 {
		opt.Compression = CompressionNone
	}
	switch opt.Compression {
	case CompressionNone, CompressionLZW, CompressionDeflate:
	default:
		return fmt.Errorf("%w: writing compression %d", ErrUnsupported, opt.Compression)
	}
	b := m.Bounds()
	wd, ht := b.Dx(), b.Dy()
	if wd <= 0 || ht <= 0 {
		return fmt.Errorf("tiff: cannot encode an empty %dx%d image", wd, ht)
	}
	if wd > 1<<31-1 || ht > 1<<31-1 {
		return fmt.Errorf("%w: %dx%d", ErrTooLarge, wd, ht)
	}

	enc := newEncoding(m)
	rowBytes := int64(wd) * int64(enc.spp) * int64(enc.bps) / 8
	if int64(wd)*int64(ht)*int64(enc.spp)*int64(enc.bps)/8 > 1<<32-1 {
		return fmt.Errorf("%w: %d bytes of pixel data", ErrTooLarge, rowBytes*int64(ht))
	}
	rps := int(max(1, min(int64(ht), stripTarget/max(rowBytes, 1))))
	pred := opt.Predictor && opt.Compression != CompressionNone && enc.photometric != PhotometricPalette

	var strips [][]byte
	row := make([]byte, rowBytes)
	for y0 := 0; y0 < ht; y0 += rps {
		var raw bytes.Buffer
		for y := y0; y < min(y0+rps, ht); y++ {
			enc.row(row, b.Min.Y+y)
			if pred {
				predict(row, enc.spp, enc.bps)
			}
			raw.Write(row)
		}
		var s []byte
		switch opt.Compression {
		case CompressionLZW:
			s = lzwEncode(raw.Bytes())
		case CompressionDeflate:
			var z bytes.Buffer
			zw := zlib.NewWriter(&z)
			zw.Write(raw.Bytes())
			zw.Close()
			s = z.Bytes()
		default:
			s = raw.Bytes()
		}
		strips = append(strips, s)
	}

	// Layout: header, strips, IFD, out-of-line values.
	off := int64(8)
	offsets := make([]uint32, len(strips))
	counts := make([]uint32, len(strips))
	for i, s := range strips {
		offsets[i], counts[i] = uint32(off), uint32(len(s))
		off += int64(len(s))
	}
	off += off & 1
	ifdOff := off

	var t tagWriter
	t.long(tagWidth, uint32(wd))
	t.long(tagHeight, uint32(ht))
	bps := make([]uint16, enc.spp)
	for i := range bps {
		bps[i] = uint16(enc.bps)
	}
	t.shorts(tagBPS, bps...)
	t.shorts(tagCompression, uint16(opt.Compression))
	t.shorts(tagPhotometric, uint16(enc.photometric))
	t.longs(tagStripOffsets, offsets...)
	t.shorts(tagSPP, uint16(enc.spp))
	t.long(tagRowsPerStrip, uint32(rps))
	t.longs(tagStripCounts, counts...)
	t.rational(tagXRes, 72, 1)
	t.rational(tagYRes, 72, 1)
	t.shorts(tagPlanar, 1)
	t.shorts(tagResUnit, 2)
	if pred {
		t.shorts(tagPredictor, 2)
	}
	if enc.colorMap != nil {
		t.shorts(tagColorMap, enc.colorMap...)
	}
	if enc.alpha != AlphaNone {
		t.shorts(tagExtra, uint16(enc.alpha))
	}
	ifd := t.bytes(ifdOff)
	if ifdOff+int64(len(ifd)) > 1<<32-1 {
		return fmt.Errorf("%w: file over 4 GiB", ErrTooLarge)
	}

	hdr := []byte{'I', 'I', 42, 0}
	hdr = binary.LittleEndian.AppendUint32(hdr, uint32(ifdOff))
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	for _, s := range strips {
		if _, err := w.Write(s); err != nil {
			return err
		}
	}
	if pad := ifdOff - 8 - sum(counts); pad > 0 {
		if _, err := w.Write(make([]byte, pad)); err != nil {
			return err
		}
	}
	_, err := w.Write(ifd)
	return err
}

func sum(v []uint32) int64 {
	var s int64
	for _, x := range v {
		s += int64(x)
	}
	return s
}

// predict applies horizontal differencing to one row, in place.
func predict(row []byte, spp, bps int) {
	if bps == 8 {
		for i := len(row) - 1; i >= spp; i-- {
			row[i] -= row[i-spp]
		}
		return
	}
	for i := len(row) - 2; i >= 2*spp; i -= 2 {
		v := binary.LittleEndian.Uint16(row[i:]) - binary.LittleEndian.Uint16(row[i-2*spp:])
		binary.LittleEndian.PutUint16(row[i:], v)
	}
}

// encoding is how an image's rows are laid out.
type encoding struct {
	photometric Photometric
	spp, bps    int
	alpha       Alpha
	colorMap    []uint16
	row         func(dst []byte, y int)
}

func newEncoding(m image.Image) encoding {
	b := m.Bounds()
	le := binary.LittleEndian
	switch m := m.(type) {
	case *image.Gray:
		return encoding{photometric: PhotometricBlackIsZero, spp: 1, bps: 8, row: func(dst []byte, y int) {
			copy(dst, m.Pix[m.PixOffset(b.Min.X, y):])
		}}
	case *image.Gray16:
		return encoding{photometric: PhotometricBlackIsZero, spp: 1, bps: 16, row: func(dst []byte, y int) {
			for x := range b.Dx() {
				le.PutUint16(dst[2*x:], m.Gray16At(b.Min.X+x, y).Y)
			}
		}}
	case *image.Paletted:
		// A TIFF palette has no alpha: a palette with a colour that is
		// not opaque is written as RGBA below.
		if len(m.Palette) > 0 && len(m.Palette) <= 256 && opaquePalette(m.Palette) {
			cm := make([]uint16, 3*256)
			for i, c := range m.Palette {
				r, g, bl, _ := c.RGBA()
				cm[i], cm[256+i], cm[512+i] = uint16(r), uint16(g), uint16(bl)
			}
			return encoding{photometric: PhotometricPalette, spp: 1, bps: 8, colorMap: cm, row: func(dst []byte, y int) {
				copy(dst, m.Pix[m.PixOffset(b.Min.X, y):m.PixOffset(b.Min.X, y)+b.Dx()])
			}}
		}
	case *image.CMYK:
		return encoding{photometric: PhotometricSeparated, spp: 4, bps: 8, row: func(dst []byte, y int) {
			copy(dst, m.Pix[m.PixOffset(b.Min.X, y):m.PixOffset(b.Min.X, y)+4*b.Dx()])
		}}
	case *image.RGBA64, *image.NRGBA64:
		a := AlphaNone
		if !opaque(m) {
			a = AlphaAssociated
			if _, ok := m.(*image.NRGBA64); ok {
				a = AlphaUnassociated
			}
		}
		spp := 3
		if a != AlphaNone {
			spp = 4
		}
		return encoding{photometric: PhotometricRGB, spp: spp, bps: 16, alpha: a, row: func(dst []byte, y int) {
			for x := range b.Dx() {
				var c [4]uint16
				if a == AlphaUnassociated {
					n := m.(*image.NRGBA64).NRGBA64At(b.Min.X+x, y)
					c = [4]uint16{n.R, n.G, n.B, n.A}
				} else {
					r, g, bl, al := m.At(b.Min.X+x, y).RGBA()
					c = [4]uint16{uint16(r), uint16(g), uint16(bl), uint16(al)}
				}
				for s := range spp {
					le.PutUint16(dst[2*(spp*x+s):], c[s])
				}
			}
		}}
	case *image.RGBA:
		a := AlphaNone
		spp := 3
		if !m.Opaque() {
			a, spp = AlphaAssociated, 4
		}
		return encoding{photometric: PhotometricRGB, spp: spp, bps: 8, alpha: a, row: func(dst []byte, y int) {
			src := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := range b.Dx() {
				copy(dst[spp*x:spp*x+spp], src[4*x:4*x+spp])
			}
		}}
	}
	// Everything else through NRGBA.
	a := AlphaNone
	spp := 3
	if !opaque(m) {
		a, spp = AlphaUnassociated, 4
	}
	return encoding{photometric: PhotometricRGB, spp: spp, bps: 8, alpha: a, row: func(dst []byte, y int) {
		for x := range b.Dx() {
			c := color.NRGBAModel.Convert(m.At(b.Min.X+x, y)).(color.NRGBA)
			copy(dst[spp*x:spp*x+spp], []byte{c.R, c.G, c.B, c.A}[:spp])
		}
	}}
}

func opaque(m image.Image) bool {
	if o, ok := m.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := m.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

// tagWriter collects IFD entries and lays them out.
type tagWriter struct {
	tags []wtag
}

type wtag struct {
	tag, typ uint16
	count    uint32
	data     []byte // little-endian value bytes
}

func (t *tagWriter) add(tag, typ uint16, count int, data []byte) {
	t.tags = append(t.tags, wtag{tag, typ, uint32(count), data})
}

func (t *tagWriter) shorts(tag uint16, v ...uint16) {
	var b []byte
	for _, x := range v {
		b = binary.LittleEndian.AppendUint16(b, x)
	}
	t.add(tag, tShort, len(v), b)
}

func (t *tagWriter) long(tag uint16, v uint32) { t.longs(tag, v) }

func (t *tagWriter) longs(tag uint16, v ...uint32) {
	var b []byte
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, x)
	}
	t.add(tag, tLong, len(v), b)
}

func (t *tagWriter) rational(tag uint16, num, den uint32) {
	b := binary.LittleEndian.AppendUint32(nil, num)
	t.add(tag, tRational, 1, binary.LittleEndian.AppendUint32(b, den))
}

// bytes lays out the IFD at offset off: entries sorted by tag, the next
// IFD offset 0, then the values that do not fit in 4 bytes.
func (t *tagWriter) bytes(off int64) []byte {
	sort.Slice(t.tags, func(i, j int) bool { return t.tags[i].tag < t.tags[j].tag })
	n := len(t.tags)
	extra := off + 2 + 12*int64(n) + 4
	var head, tail []byte
	head = binary.LittleEndian.AppendUint16(head, uint16(n))
	for _, e := range t.tags {
		head = binary.LittleEndian.AppendUint16(head, e.tag)
		head = binary.LittleEndian.AppendUint16(head, e.typ)
		head = binary.LittleEndian.AppendUint32(head, e.count)
		if len(e.data) <= 4 {
			v := make([]byte, 4)
			copy(v, e.data)
			head = append(head, v...)
			continue
		}
		head = binary.LittleEndian.AppendUint32(head, uint32(extra+int64(len(tail))))
		tail = append(tail, e.data...)
		if len(tail)&1 == 1 {
			tail = append(tail, 0)
		}
	}
	head = binary.LittleEndian.AppendUint32(head, 0)
	return append(head, tail...)
}

// opaquePalette reports whether every colour of p is opaque.
func opaquePalette(p color.Palette) bool {
	for _, c := range p {
		if _, _, _, a := c.RGBA(); a != 0xffff {
			return false
		}
	}
	return true
}
