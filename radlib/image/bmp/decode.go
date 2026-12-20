package bmp

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"math"
)

func init() {
	image.RegisterFormat("bmp", "BM", Decode, DecodeConfig)
}

// result is what one decoding pass produced.
type result struct {
	img      *image.NRGBA
	rows     int  // rows complete, in file order
	complete bool // every row present (or the RLE stream ended)
}

// DecodeImage decodes a whole BMP file. The result is always NRGBA, in the
// file's colour space (see Info.Profile). A file cut short is not an
// error: rows not present are transparent, as in both browsers, and
// DecodePrefix tells how much arrived. Errors are ErrFormat, ErrTooLarge
// (with the Info) and ErrUnsupported.
func (d *Decoder) DecodeImage(data []byte) (*image.NRGBA, *Info, error) {
	return d.decodeAll(data, 0)
}

// DecodeDIB decodes a headerless DIB (info header first) under the rules
// of kind. For DIBIcon, Info.Height is the image height (half the stored
// height) and the AND mask has been applied. Errors are as DecodeImage,
// plus ErrUnsupported for a zero kind.
func (d *Decoder) DecodeDIB(data []byte, kind DIBKind) (*image.NRGBA, *Info, error) {
	if kind == 0 {
		return nil, nil, fmt.Errorf("%w: DIBKind 0", ErrUnsupported)
	}
	return d.decodeAll(data, kind)
}

func (d *Decoder) decodeAll(data []byte, kind DIBKind) (*image.NRGBA, *Info, error) {
	h, err := d.parse(data, kind)
	if err != nil {
		if h != nil {
			return nil, &h.Info, err
		}
		return nil, nil, err
	}
	r, err := d.pixels(h, data)
	if err != nil {
		return nil, &h.Info, err
	}
	return r.img, &h.Info, nil
}

// DecodePrefix decodes a prefix of a BMP file that is still arriving, for
// progressive display. It returns the image allocated at full size, the
// rectangle of rows decoded so far (bottom rows first for bottom-up files;
// the run of complete rows for RLE), and io.ErrUnexpectedEOF while more
// data is needed. A nil error means the image is complete and valid is
// its bounds. Before the headers are complete it returns a nil image and
// io.ErrUnexpectedEOF. BI_JPEG and BI_PNG images give a nil image until
// all their data is present, as biSizeImage gives it; one whose
// biSizeImage is 0 gives io.ErrUnexpectedEOF however much data there is
// (DecodeImage decodes it). Callers re-run it on longer prefixes. Each
// call allocates the image at full size and scans every pixel, so its
// cost is proportional to width times height, not to len(data).
//
// Rows decoded opaque can turn transparent in a later call: a 32-bit
// image whose alpha channel was zero so far is shown opaque, until a
// pixel with non-zero alpha shows that the channel is real (DESIGN.md,
// "Alpha"). valid always covers every row decoded, so redrawing it
// shows the change.
func (d *Decoder) DecodePrefix(data []byte) (img *image.NRGBA, valid image.Rectangle, info *Info, err error) {
	if len(data) < 2 && bytes.HasPrefix([]byte("BM"), data) {
		return nil, image.Rectangle{}, nil, io.ErrUnexpectedEOF
	}
	h, err := d.parse(data, 0)
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, image.Rectangle{}, nil, io.ErrUnexpectedEOF
		}
		if h != nil {
			return nil, image.Rectangle{}, &h.Info, err
		}
		return nil, image.Rectangle{}, nil, err
	}
	if h.Compression == CompressionJPEG || h.Compression == CompressionPNG {
		if h.sizeImage == 0 || h.DataOffset+h.sizeImage > int64(len(data)) {
			return nil, image.Rectangle{}, &h.Info, io.ErrUnexpectedEOF
		}
	}
	r, err := d.pixels(h, data)
	if err != nil {
		return nil, image.Rectangle{}, &h.Info, err
	}
	if r.complete {
		return r.img, r.img.Rect, &h.Info, nil
	}
	if h.TopDown {
		valid = image.Rect(0, 0, h.Width, r.rows)
	} else {
		valid = image.Rect(0, h.Height-r.rows, h.Width, h.Height)
	}
	if r.rows == 0 {
		valid = image.Rectangle{}
	}
	return r.img, valid, &h.Info, io.ErrUnexpectedEOF
}

// pixels decodes the pixel data of a parsed header.
func (d *Decoder) pixels(h *header, data []byte) (result, error) {
	if h.Compression == CompressionJPEG || h.Compression == CompressionPNG {
		return d.embedded(h, data)
	}
	img := image.NewNRGBA(image.Rect(0, 0, h.Width, h.Height))
	var r result
	r.img = img
	var alpha alphaState
	switch h.Compression {
	case CompressionRLE4, CompressionRLE8, CompressionRLE24:
		r.rows, r.complete = h.rle(img, data)
	default:
		r.rows, r.complete = h.raw(img, data, &alpha)
	}
	if h.Masks[3] != 0 && r.rows > 0 {
		y0, y1 := h.rowRange(r.rows)
		alpha.finish(img, y0, y1)
	}
	if h.kind == DIBIcon && !(h.Masks[3] != 0 && alpha.seen) {
		h.andMask(img, data, r.rows)
	}
	h.HasAlpha = hasAlpha(img)
	return r, nil
}

// rowRange returns the image rows that hold the first n rows in file
// order.
func (h *header) rowRange(n int) (y0, y1 int) {
	if h.TopDown {
		return 0, n
	}
	return h.Height - n, h.Height
}

func (h *header) imageRow(y int) int {
	if h.TopDown {
		return y
	}
	return h.Height - 1 - y
}

// alphaState tracks the zero-alpha rule: an alpha channel that is zero
// everywhere means opaque.
type alphaState struct{ seen bool }

func (a *alphaState) finish(img *image.NRGBA, y0, y1 int) {
	for y := y0; y < y1; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+4*img.Rect.Dx()]
		for i := 0; i < len(row); i += 4 {
			if !a.seen {
				row[i+3] = 255
			} else if row[i+3] == 0 {
				row[i], row[i+1], row[i+2] = 0, 0, 0
			}
		}
	}
}

func hasAlpha(img *image.NRGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 255 {
			return true
		}
	}
	return false
}

// raw decodes uncompressed and bit-field rows. It returns the number of
// whole rows present and whether all were.
func (h *header) raw(img *image.NRGBA, data []byte, a *alphaState) (int, bool) {
	need := (int64(h.Width)*int64(h.BitCount) + 7) / 8
	var ch [4]channel
	for i := range ch {
		ch[i] = newChannel(h.Masks[i])
	}
	bpp := h.BitCount
	for y := 0; y < h.Height; y++ {
		off := h.DataOffset + int64(y)*h.stride
		if off+need > int64(len(data)) {
			return y, false
		}
		src := data[off : off+need]
		yi := h.imageRow(y)
		dst := img.Pix[yi*img.Stride : yi*img.Stride+4*h.Width]
		switch bpp {
		case 1, 2, 4, 8:
			ppb := 8 / bpp
			mask := byte(1)<<bpp - 1
			for x := 0; x < h.Width; x++ {
				shift := uint(8 - bpp*(x%ppb+1))
				idx := int(src[x/ppb]>>shift) & int(mask)
				c := [4]byte{0, 0, 0, 255}
				if idx < h.paletteN {
					c = h.palette[idx]
				}
				copy(dst[4*x:], c[:])
			}
		case 24:
			for x := 0; x < h.Width; x++ {
				s := src[3*x:]
				dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = s[2], s[1], s[0], 255
			}
		case 16, 32:
			for x := 0; x < h.Width; x++ {
				var v uint32
				if bpp == 16 {
					v = le16(src[2*x:])
				} else {
					v = le32(src[4*x:])
				}
				p := dst[4*x:]
				p[0], p[1], p[2] = ch[0].get(v), ch[1].get(v), ch[2].get(v)
				if ch[3].mask != 0 {
					p[3] = ch[3].get(v)
					if p[3] != 0 {
						a.seen = true
					}
				} else {
					p[3] = 255
				}
			}
		}
	}
	return h.Height, true
}

// rle decodes RLE4, RLE8 and OS/2 RLE24 data. Pixels the stream skips stay
// transparent; runs past the end of a row are cut there. It returns the
// number of rows complete and whether the stream ended (end of bitmap, or
// past the last row).
func (h *header) rle(img *image.NRGBA, data []byte) (int, bool) {
	i := h.DataOffset
	n := int64(len(data))
	x, y := 0, 0
	put := func(c [4]byte) {
		if x < h.Width && y < h.Height {
			yi := h.imageRow(y)
			copy(img.Pix[yi*img.Stride+4*x:], c[:])
		}
		x++
	}
	idx := func(v byte) [4]byte {
		if int(v) < h.paletteN {
			return h.palette[v]
		}
		return [4]byte{0, 0, 0, 255}
	}
	for y < h.Height {
		if i+2 > n {
			return y, false
		}
		c, v := int(data[i]), data[i+1]
		if c > 0 {
			switch h.Compression {
			case CompressionRLE8:
				i += 2
				col := idx(v)
				for range min(c, h.Width-x+1) {
					put(col)
				}
			case CompressionRLE4:
				i += 2
				hi, lo := idx(v>>4), idx(v&15)
				for k := range min(c, h.Width-x+1) {
					if k%2 == 0 {
						put(hi)
					} else {
						put(lo)
					}
				}
			case CompressionRLE24:
				if i+4 > n {
					return y, false
				}
				col := [4]byte{data[i+3], data[i+2], data[i+1], 255}
				i += 4
				for range min(c, h.Width-x+1) {
					put(col)
				}
			}
			continue
		}
		i += 2
		switch v {
		case 0: // end of line
			x, y = 0, y+1
		case 1: // end of bitmap
			return h.Height, true
		case 2: // delta
			if i+2 > n {
				return y, false
			}
			x += int(data[i])
			y += int(data[i+1])
			i += 2
		default: // absolute run of v pixels, padded to 16 bits
			cnt := int64(v)
			var size int64
			switch h.Compression {
			case CompressionRLE8:
				size = cnt
			case CompressionRLE4:
				size = (cnt + 1) / 2
			default:
				size = 3 * cnt
			}
			if i+size > n {
				return y, false
			}
			src := data[i : i+size]
			i += size + size&1
			for k := range int(min(cnt, int64(h.Width-x+1))) {
				switch h.Compression {
				case CompressionRLE8:
					put(idx(src[k]))
				case CompressionRLE4:
					b := src[k/2]
					if k%2 == 0 {
						b >>= 4
					}
					put(idx(b & 15))
				default:
					put([4]byte{src[3*k+2], src[3*k+1], src[3*k], 255})
				}
			}
		}
	}
	return h.Height, true
}

// andMask applies an icon's 1 bpp AND mask: a set bit makes the pixel
// transparent. Rows not present in data are left as they are.
func (h *header) andMask(img *image.NRGBA, data []byte, rows int) {
	if h.Compression != CompressionRGB && h.Compression != CompressionBitfields && h.Compression != CompressionAlphaBitfields {
		return
	}
	stride := (int64(h.Width) + 31) / 32 * 4
	base := h.DataOffset + h.stride*int64(h.Height)
	for y := 0; y < rows; y++ {
		off := base + int64(y)*stride
		if off+(int64(h.Width)+7)/8 > int64(len(data)) {
			break
		}
		yi := h.imageRow(y)
		dst := img.Pix[yi*img.Stride:]
		for x := 0; x < h.Width; x++ {
			if data[off+int64(x/8)]&(0x80>>(x%8)) != 0 {
				copy(dst[4*x:4*x+4], []byte{0, 0, 0, 0})
			}
		}
	}
	h.HasAlpha = hasAlpha(img)
}

// embedded decodes BI_JPEG and BI_PNG pixel data.
func (d *Decoder) embedded(h *header, data []byte) (result, error) {
	end := int64(len(data))
	if h.sizeImage > 0 && h.DataOffset+h.sizeImage < end {
		end = h.DataOffset + h.sizeImage
	}
	if h.DataOffset > end {
		return result{}, formatErr("embedded image missing")
	}
	src := data[h.DataOffset:end]
	cfgFn, decFn := png.DecodeConfig, png.Decode
	if h.Compression == CompressionJPEG {
		cfgFn, decFn = jpeg.DecodeConfig, jpeg.Decode
	}
	cfg, err := cfgFn(bytes.NewReader(src))
	if err != nil {
		return result{}, fmt.Errorf("%w: embedded image: %w", ErrFormat, err)
	}
	if cfg.Width != h.Width || cfg.Height != h.Height {
		return result{}, formatErr("embedded image is %dx%d, header says %dx%d", cfg.Width, cfg.Height, h.Width, h.Height)
	}
	m, err := decFn(bytes.NewReader(src))
	if err != nil {
		return result{}, fmt.Errorf("%w: embedded image: %w", ErrFormat, err)
	}
	img, ok := m.(*image.NRGBA)
	if !ok || img.Rect.Min != (image.Point{}) {
		img = image.NewNRGBA(image.Rect(0, 0, h.Width, h.Height))
		draw.Draw(img, img.Rect, m, m.Bounds().Min, draw.Src)
	}
	h.HasAlpha = hasAlpha(img)
	return result{img: img, rows: h.Height, complete: true}, nil
}

// maxOffsetGap bounds the bytes Decode reads before the pixel data: the
// largest headers and colour table plus room for a profile placed before
// the pixels. A file whose pixel data starts later is refused by Decode
// with ErrTooLarge (DecodeImage, which is given all the bytes, reads it).
const maxOffsetGap = fileHeaderLen + maxInfoHeader + 16 + 4*256 + MaxProfileBytes

// readHeaders reads a BMP file's headers and colour table from r.
func (d *Decoder) readHeaders(r io.Reader) ([]byte, *header, error) {
	buf := make([]byte, fileHeaderLen+4)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrFormat, noEOF(err))
	}
	if buf[0] != 'B' || buf[1] != 'M' {
		return nil, nil, formatErr("not a BMP file")
	}
	hs := le32(buf[fileHeaderLen:])
	if headerKind(hs) == HeaderInvalid {
		return nil, nil, formatErr("info header size %d", hs)
	}
	off := int64(le32(buf[10:]))
	need := int64(fileHeaderLen) + int64(hs) + 16 // masks after a 40-byte header
	if off > maxOffsetGap {
		return nil, nil, fmt.Errorf("%w: pixel data offset %d", ErrTooLarge, off)
	}
	need = max(need, off)
	buf, err := readMore(r, buf, need)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, nil, err
	}
	h, err := d.parse(buf, 0)
	return buf, h, err
}

func noEOF(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// readMore reads from r until buf holds n bytes or r ends; an early end
// is io.ErrUnexpectedEOF.
func readMore(r io.Reader, buf []byte, n int64) ([]byte, error) {
	if int64(len(buf)) >= n {
		return buf, nil
	}
	more, err := io.ReadAll(io.LimitReader(r, n-int64(len(buf))))
	buf = append(buf, more...)
	if err != nil {
		return buf, err
	}
	if int64(len(buf)) < n {
		return buf, io.ErrUnexpectedEOF
	}
	return buf, nil
}

// dataEnd is the offset past which Decode reads nothing: the pixel data
// as the headers bound it, and a V5 profile that ends within
// MaxProfileBytes after it.
func (h *header) dataEnd(maxPixels int64) int64 {
	w, ht := int64(h.Width), int64(h.Height)
	var n int64
	switch h.Compression {
	case CompressionRLE4, CompressionRLE8:
		n = 2*w*ht + 4*ht + 4
	case CompressionRLE24:
		n = 4*w*ht + 4*ht + 4
	case CompressionJPEG, CompressionPNG:
		// maxPixels is at most math.MaxInt/4, so this cannot wrap.
		limit := 4*maxPixels + min(1<<20, math.MaxInt64-4*maxPixels)
		if n == 0 || n > limit {
			n = limit
		}
	default:
		n = h.stride * ht
	}
	end := h.DataOffset + min(n, math.MaxInt64-h.DataOffset)
	if pe := h.profileEnd; pe > end && pe-end <= MaxProfileBytes {
		end = pe
	}
	return end
}

// Decode reads a BMP file from r with the default limits. It reads only
// the bytes the headers say the image needs (DESIGN.md "Limits"), never
// the rest of r. It is registered with image.Decode as "bmp". As with
// DecodeImage, pixel data cut short is not an error: the missing rows
// are transparent.
func Decode(r io.Reader) (image.Image, error) {
	m, _, err := DecodeMax(r, 0)
	if err != nil {
		return nil, err
	}
	return m, nil
}

// DecodeConfig returns the size and color.NRGBAModel of a BMP file,
// reading only its headers and colour table.
func DecodeConfig(r io.Reader) (image.Config, error) {
	var d Decoder
	_, h, err := d.readHeaders(r)
	if h == nil {
		return image.Config{}, err
	}
	if err != nil && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
		return image.Config{}, err
	}
	return image.Config{ColorModel: color.NRGBAModel, Width: h.Width, Height: h.Height}, nil
}

// DecodeMax is Decode with a limit of maxPixels (width times height) in
// place of DefaultMaxPixels, and with the Info. maxPixels of zero means
// DefaultMaxPixels, and a negative value no limit, as for
// [Decoder].MaxPixels. Over the limit it returns ErrTooLarge and the
// Info, having read only the headers.
func DecodeMax(r io.Reader, maxPixels int) (image.Image, *Info, error) {
	d := Decoder{MaxPixels: maxPixels}
	buf, h, err := d.readHeaders(r)
	if err != nil {
		if h != nil {
			return nil, &h.Info, err
		}
		return nil, nil, err
	}
	buf, err = readMore(r, buf, h.dataEnd(d.maxPixels()))
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, &h.Info, err
	}
	m, info, err := d.DecodeImage(buf)
	if err != nil {
		return nil, info, err
	}
	return m, info, nil
}
