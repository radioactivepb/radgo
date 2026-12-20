package bmp

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/bits"

	"git.radon.win/radon/radlib-go/v2/image/icc"
)

// Profile returns the colour profile browsers apply to the pixels: the
// parsed embedded profile, a matrix/TRC profile built from Calibrated
// (with a D65 white point, through icc.NewRGB), or icc.SRGB() for every
// other ColorSpace. An embedded or calibrated profile that does not parse
// or build gives icc.SRGB() and the error, so callers can log it and
// still convert (both browsers fall back to sRGB). A nil Info gives
// icc.SRGB().
func (in *Info) Profile() (*icc.Profile, error) {
	if in == nil {
		return icc.SRGB(), nil
	}
	switch in.ColorSpace {
	case ColorSpaceEmbedded:
		if in.ICC == nil {
			return icc.SRGB(), nil
		}
		p, err := icc.Parse(in.ICC)
		if err != nil {
			return icc.SRGB(), err
		}
		return p, nil
	case ColorSpaceCalibratedRGB:
		c := in.Calibrated
		p, err := icc.NewRGB([2]float64{0.3127, 0.3290}, c.Red, c.Green, c.Blue, c.Gamma)
		if err != nil {
			return icc.SRGB(), err
		}
		return p, nil
	}
	return icc.SRGB(), nil
}

// DIBKind says where a headerless DIB comes from, which changes the
// browser rules applied to it. The zero value is rejected.
type DIBKind uint8

const (
	// DIBIcon is an ICO or CUR entry: the stored height covers the colour
	// (XOR) bitmap and the 1 bpp AND mask that follows it, OS/2 headers
	// and top-down rows are invalid, 32 bpp BITMAPINFOHEADER alpha is
	// honoured, and the AND mask makes pixels transparent when the colour
	// data has no alpha (Chromium and Firefox).
	DIBIcon DIBKind = 1 + iota
	// DIBClipboard is CF_DIB or CF_DIBV5 data: a standalone DIB with no
	// file header; the pixel data follows the masks and colour table
	// directly.
	DIBClipboard
)

// Decoder holds limits and options. The zero value is ready to use and
// behaves as Chromium does. A Decoder is not modified by its methods, so
// one may be used from many goroutines at once.
type Decoder struct {
	// MaxPixels bounds width times height. Zero means DefaultMaxPixels.
	// A negative value means no limit (beyond the pixels whose NRGBA
	// bytes an int can count), for trusted input only: a file of a few
	// dozen bytes can then declare an image of 16 GiB. MaxDimension
	// applies regardless.
	MaxPixels int
	// AllowEmbedded decodes BI_JPEG and BI_PNG pixel data with the
	// standard library's image/jpeg and image/png (the embedded image must
	// have the header's size, else ErrFormat). False, the zero value,
	// rejects them with ErrUnsupported, as Chromium and Firefox do.
	AllowEmbedded bool
}

// noLimitPixels is the pixel limit for a negative MaxPixels: the most
// pixels whose NRGBA bytes an int can count.
const noLimitPixels = math.MaxInt / 4

func (d *Decoder) maxPixels() int64 {
	switch {
	case d == nil || d.MaxPixels == 0:
		return DefaultMaxPixels
	case d.MaxPixels < 0:
		return noLimitPixels
	}
	return int64(min(d.MaxPixels, noLimitPixels))
}

const (
	fileHeaderLen = 14
	maxInfoHeader = 124
)

// Colour space types (bV4CSType).
const (
	csCalibrated = 0
	csSRGB       = 0x73524742 // 'sRGB'
	csWindows    = 0x57696e20 // 'Win '
	csLinked     = 0x4c494e4b // 'LINK'
	csEmbedded   = 0x4d424544 // 'MBED'
)

// header is a parse result plus the offsets the pixel decoders need.
type header struct {
	Info
	kind      DIBKind // 0 for a file
	base      int64   // offset of the info header (14 for a file, 0 for a DIB)
	palette   [256][4]byte
	paletteN  int
	storedH   int   // height as stored (doubled for icons)
	stride    int64 // bytes per uncompressed row
	sizeImage int64 // biSizeImage
	// profileEnd is where a V5 embedded profile of at most
	// MaxProfileBytes ends, or 0.
	profileEnd int64
}

func le16(b []byte) uint32 { return uint32(binary.LittleEndian.Uint16(b)) }
func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

func formatErr(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrFormat}, a...)...)
}

var errShortHeader = fmt.Errorf("%w: headers cut short: %w", ErrFormat, io.ErrUnexpectedEOF)

// headerKind maps an info header size to its kind, as Chromium accepts
// them.
func headerKind(size uint32) HeaderKind {
	switch size {
	case 12:
		return HeaderOS2V1
	case 40:
		return HeaderInfo
	case 52:
		return HeaderV2
	case 56:
		return HeaderV3
	case 108:
		return HeaderV4
	case 124:
		return HeaderV5
	case 42, 46:
		return HeaderOS2V2
	}
	if size >= 16 && size <= 64 && size%4 == 0 {
		return HeaderOS2V2
	}
	return HeaderInvalid
}

// Parse reads the file header, info header, masks and colour table of a
// BMP file without decoding pixels. It reads data only up to the pixel
// data offset, plus the embedded profile range of a V5 header. Errors are
// ErrFormat (wrapping io.ErrUnexpectedEOF when data ends inside the
// headers), ErrUnsupported, and ErrTooLarge, which is returned with the
// Info.
func (d *Decoder) Parse(data []byte) (*Info, error) {
	h, err := d.parse(data, 0)
	if h == nil {
		return nil, err
	}
	return &h.Info, err
}

// parse reads the headers of a file (kind 0) or a DIB. On ErrTooLarge it
// returns the header with the error.
func (d *Decoder) parse(data []byte, kind DIBKind) (*header, error) {
	h := &header{kind: kind}
	if kind == 0 {
		if len(data) < 2 || data[0] != 'B' || data[1] != 'M' {
			return nil, formatErr("not a BMP file")
		}
		if len(data) < fileHeaderLen {
			return nil, errShortHeader
		}
		h.base = fileHeaderLen
		h.DataOffset = int64(le32(data[10:]))
	} else if kind != DIBIcon && kind != DIBClipboard {
		return nil, fmt.Errorf("%w: DIBKind %d", ErrUnsupported, kind)
	}
	b := data[h.base:]
	if len(b) < 4 {
		return nil, errShortHeader
	}
	hs := le32(b)
	h.HeaderSize = int(min(hs, 1<<20))
	h.Header = headerKind(hs)
	if h.Header == HeaderInvalid {
		return nil, formatErr("info header size %d", hs)
	}
	if len(b) < int(hs) {
		return nil, errShortHeader
	}
	b = b[:hs]
	os2 := h.Header == HeaderOS2V1 || h.Header == HeaderOS2V2
	if kind == DIBIcon && os2 {
		return nil, formatErr("OS/2 header in an icon")
	}

	var w, ht int64
	var stored uint32
	if h.Header == HeaderOS2V1 {
		w, ht = int64(le16(b[4:])), int64(le16(b[6:]))
		h.BitCount = int(le16(b[10:]))
	} else {
		w = int64(int32(le32(b[4:])))
		ht = int64(int32(le32(b[8:])))
		h.BitCount = int(le16(b[14:]))
		if hs >= 20 {
			stored = le32(b[16:])
		}
		if hs >= 24 {
			h.sizeImage = int64(le32(b[20:]))
		}
		if hs >= 32 {
			h.XPelsPerMeter = int(int32(le32(b[24:])))
			h.YPelsPerMeter = int(int32(le32(b[28:])))
		}
	}
	if w <= 0 {
		return nil, formatErr("width %d", w)
	}
	if ht == 0 || ht == -1<<31 {
		return nil, formatErr("height %d", ht)
	}
	if ht < 0 {
		if os2 || kind == DIBIcon {
			return nil, formatErr("top-down rows in an OS/2 header or icon")
		}
		h.TopDown = true
		ht = -ht
	}
	h.storedH = int(ht)
	if kind == DIBIcon {
		ht /= 2
		if ht == 0 {
			return nil, formatErr("icon height %d", h.storedH)
		}
	}
	h.Width, h.Height = int(w), int(ht)

	// Compression, with OS/2 2.x's reuse of 3 and 4.
	switch {
	case h.Header == HeaderOS2V2 && stored == 3:
		if h.BitCount != 1 {
			return nil, formatErr("OS/2 compression 3 at %d bpp", h.BitCount)
		}
		return nil, fmt.Errorf("%w: OS/2 Huffman 1D", ErrUnsupported)
	case h.Header == HeaderOS2V2 && stored == 4:
		h.Compression = CompressionRLE24
	case stored <= 6:
		h.Compression = Compression(stored)
		if os2 && stored > 2 {
			return nil, formatErr("compression %d in an OS/2 header", stored)
		}
	default:
		return nil, formatErr("compression %d", stored)
	}

	// Bit depth against header and compression.
	okDepth := false
	switch h.BitCount {
	case 1, 4, 8, 24:
		okDepth = true
	case 2, 16, 32:
		okDepth = !os2
	case 0:
		okDepth = h.Compression == CompressionJPEG || h.Compression == CompressionPNG
	}
	if !okDepth {
		return nil, formatErr("%d bits per pixel", h.BitCount)
	}
	switch h.Compression {
	case CompressionRLE8:
		okDepth = h.BitCount == 8
	case CompressionRLE4:
		okDepth = h.BitCount == 4
	case CompressionRLE24:
		okDepth = h.BitCount == 24
	case CompressionBitfields, CompressionAlphaBitfields:
		okDepth = h.BitCount == 16 || h.BitCount == 32
	case CompressionJPEG, CompressionPNG:
		okDepth = h.BitCount == 0
	}
	if !okDepth {
		return nil, formatErr("compression %d at %d bpp", stored, h.BitCount)
	}
	if h.TopDown && (h.Compression == CompressionRLE4 || h.Compression == CompressionRLE8) {
		return nil, formatErr("top-down RLE")
	}

	// Colour space (V4, V5).
	if hs >= 108 {
		switch le32(b[56:]) {
		case csCalibrated:
			h.ColorSpace = ColorSpaceCalibratedRGB
			fx := func(o int) float64 { return float64(le32(b[o:])) / (1 << 30) }
			h.Calibrated.Red = [2]float64{fx(60), fx(64)}
			h.Calibrated.Green = [2]float64{fx(72), fx(76)}
			h.Calibrated.Blue = [2]float64{fx(84), fx(88)}
			for i := range 3 {
				h.Calibrated.Gamma[i] = float64(le32(b[96+4*i:])) / 65536
			}
		case csSRGB:
			h.ColorSpace = ColorSpaceSRGB
		case csWindows:
			h.ColorSpace = ColorSpaceWindows
		case csLinked:
			h.ColorSpace = ColorSpaceLinked
		case csEmbedded:
			if hs >= 124 {
				h.ColorSpace = ColorSpaceEmbedded
			} else {
				h.ColorSpace = ColorSpaceUnknown
			}
		default:
			h.ColorSpace = ColorSpaceUnknown
		}
	}
	if hs >= 124 {
		switch le32(b[108:]) {
		case 1:
			h.Intent = icc.Saturation
		case 2:
			h.Intent = icc.RelativeColorimetric
		case 8:
			h.Intent = icc.AbsoluteColorimetric
		}
		if h.ColorSpace == ColorSpaceEmbedded {
			off := h.base + int64(le32(b[112:]))
			n := int64(le32(b[116:]))
			if n > 0 && n <= MaxProfileBytes && off >= h.base+int64(hs) {
				h.profileEnd = off + n
				if off+n <= int64(len(data)) {
					h.ICC = append([]byte(nil), data[off:off+n]...)
				}
			}
		}
	}

	// Masks: in the header (V2+), after a 40-byte header for BITFIELDS
	// and ALPHABITFIELDS, or the defaults.
	p := h.base + int64(hs) // next byte after the info header
	var masks [4]uint32
	explicit := h.Compression == CompressionBitfields || h.Compression == CompressionAlphaBitfields
	if !os2 && hs >= 52 {
		masks[0], masks[1], masks[2] = le32(b[40:]), le32(b[44:]), le32(b[48:])
	}
	if !os2 && hs >= 56 {
		masks[3] = le32(b[52:])
	}
	if explicit && hs < 52 {
		if h.Header != HeaderInfo {
			return nil, formatErr("bit fields with a %d-byte header", hs)
		}
		n := int64(12)
		if h.Compression == CompressionAlphaBitfields {
			n = 16
		}
		if int64(len(data)) < p+n {
			return nil, errShortHeader
		}
		for i := range int(n / 4) {
			masks[i] = le32(data[p+4*int64(i):])
		}
		p += n
	}
	if h.BitCount == 16 || h.BitCount == 32 {
		if !explicit {
			if h.BitCount == 16 {
				masks[0], masks[1], masks[2] = 0x7c00, 0x03e0, 0x001f
			} else {
				masks[0], masks[1], masks[2] = 0xff0000, 0xff00, 0xff
			}
			if os2 || hs < 56 {
				masks[3] = 0
			}
			if kind == DIBIcon && h.BitCount == 32 && hs < 56 {
				masks[3] = 0xff000000
			}
		}
		if h.BitCount == 16 {
			for i := range masks {
				masks[i] &= 0xffff
			}
		}
		for i := range 4 {
			for j := i + 1; j < 4; j++ {
				if masks[i]&masks[j] != 0 {
					return nil, formatErr("overlapping bit masks")
				}
			}
		}
		h.Masks = masks
	}

	// Colour table.
	entry := int64(4)
	if h.Header == HeaderOS2V1 {
		entry = 3
	}
	var clrUsed int64
	if hs >= 36 {
		clrUsed = int64(le32(b[32:]))
	}
	tableStart := p
	if h.BitCount >= 1 && h.BitCount <= 8 {
		n := int64(1) << h.BitCount
		if clrUsed > 0 && clrUsed < n {
			n = clrUsed
		}
		if kind == 0 {
			if h.DataOffset < tableStart {
				return nil, formatErr("pixel data at %d, inside the headers", h.DataOffset)
			}
			n = min(n, (h.DataOffset-tableStart)/entry)
		}
		if int64(len(data)) < tableStart+n*entry {
			return nil, errShortHeader
		}
		for i := range n {
			e := data[tableStart+i*entry:]
			h.palette[i] = [4]byte{e[2], e[1], e[0], 255}
		}
		h.paletteN = int(n)
		h.PaletteSize = int(n)
		p = tableStart + n*entry
	} else if kind != 0 && clrUsed > 0 {
		// A DIB above 8 bpp may carry an optional colour table before
		// its pixels.
		if clrUsed > 256 {
			return nil, formatErr("colour table of %d entries", clrUsed)
		}
		p += clrUsed * entry
	}
	if kind == 0 {
		if h.DataOffset < p {
			return nil, formatErr("pixel data at %d, inside the headers", h.DataOffset)
		}
	} else {
		h.DataOffset = p
	}

	h.stride = (int64(h.Width)*int64(h.BitCount) + 31) / 32 * 4
	if h.Width > MaxDimension || h.Height > MaxDimension {
		return h, fmt.Errorf("%w: %dx%d, over %d in a direction", ErrTooLarge, h.Width, h.Height, MaxDimension)
	}
	if px := int64(h.Width) * int64(h.Height); px > d.maxPixels() {
		return h, fmt.Errorf("%w: %dx%d pixels, limit %d", ErrTooLarge, h.Width, h.Height, d.maxPixels())
	}
	if (h.Compression == CompressionJPEG || h.Compression == CompressionPNG) && !d.AllowEmbedded {
		return h, fmt.Errorf("%w: BI_JPEG or BI_PNG pixel data", ErrUnsupported)
	}
	return h, nil
}

// channel is one bit-field channel: shift, width and an 8-bit table.
type channel struct {
	mask  uint32
	shift uint
	width uint
}

func newChannel(mask uint32) channel {
	if mask == 0 {
		return channel{}
	}
	s := uint(bits.TrailingZeros32(mask))
	return channel{mask: mask, shift: s, width: uint(bits.Len32(mask >> s))}
}

// get scales the channel of v to 8 bits: round(x*255/(2^n-1)) for n up to
// 8 bits, the top 8 bits for wider ones (Chromium).
func (c channel) get(v uint32) uint8 {
	if c.mask == 0 {
		return 0
	}
	x := (v & c.mask) >> c.shift
	if c.width > 8 {
		return uint8(x >> (c.width - 8))
	}
	m := uint32(1)<<c.width - 1
	return uint8((x*255 + m/2) / m)
}
