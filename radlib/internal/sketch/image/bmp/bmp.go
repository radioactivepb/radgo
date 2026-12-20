package bmp

import (
	"errors"
	"image"
	"io"

	"git.radon.win/radon/radgo/radlib/image/icc"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

const sketch = "bmp: API sketch, not implemented"

// DefaultMaxPixels is the largest width times height a Decoder with no
// MaxPixels allows: 2^26 pixels, 256 MiB as NRGBA. It matches
// jpegmeta.DefaultMaxPixels.
const DefaultMaxPixels = 1 << 26

// MaxDimension is the largest width or height accepted, whatever MaxPixels
// says. Chromium rejects 65536 and up in either direction and Firefox
// rejects widths over 65535.
const MaxDimension = 65535

// MaxProfileBytes bounds an embedded V5 colour profile. A larger one is
// ignored (the image decodes as sRGB), not an error.
const MaxProfileBytes = 4 << 20

var (
	// ErrFormat reports data that is not a BMP (or DIB) or whose headers
	// are inconsistent: a bad magic, an info header size no browser
	// accepts, a zero or negative width, a zero height, a bit depth not
	// allowed with the compression, overlapping bit masks, or pixel data
	// that starts inside the headers.
	ErrFormat = errors.New("bmp: invalid BMP")

	// ErrTooLarge reports an image whose headers declare more than the
	// Decoder's MaxPixels, or a width or height over MaxDimension. The
	// Info is returned with it.
	ErrTooLarge = errors.New("bmp: image too large")

	// ErrUnsupported reports a valid variant that browsers refuse and so
	// does this package: OS/2 Huffman 1D, BI_JPEG and BI_PNG without
	// Decoder.AllowEmbedded, and a zero DIBKind.
	ErrUnsupported = errs.Unsupported("bmp: unsupported BMP variant")
)

// HeaderKind is the info header variant, chosen from its size field. The
// zero value is not a valid header.
type HeaderKind uint8

const (
	// HeaderInvalid is the zero value: no recognised header.
	HeaderInvalid HeaderKind = iota
	HeaderOS2V1              // 12 bytes: BITMAPCOREHEADER, OS21XBITMAPHEADER; 16-bit width and height
	HeaderOS2V2              // 16 to 64 bytes, a multiple of 4 or 42 or 46 (not 40, 52, 56): OS22XBITMAPHEADER
	HeaderInfo               // 40 bytes: BITMAPINFOHEADER (Windows V3)
	HeaderV2                 // 52 bytes: BITMAPV2INFOHEADER, RGB masks in the header
	HeaderV3                 // 56 bytes: BITMAPV3INFOHEADER, RGBA masks in the header
	HeaderV4                 // 108 bytes: BITMAPV4HEADER, adds the colour space
	HeaderV5                 // 124 bytes: BITMAPV5HEADER, adds intent and ICC profile
)

// Compression is the pixel encoding. OS/2 2.x reuses the numbers 3 and 4,
// so the stored value is mapped with the bit depth: 3 at 1 bpp is
// CompressionHuffman1D and 4 at 24 bpp is CompressionRLE24, as in Chromium.
type Compression uint8

const (
	CompressionRGB            Compression = iota // BI_RGB (0): uncompressed, palette below 16 bpp
	CompressionRLE8                              // BI_RLE8 (1)
	CompressionRLE4                              // BI_RLE4 (2)
	CompressionBitfields                         // BI_BITFIELDS (3): RGB masks, 16 or 32 bpp
	CompressionJPEG                              // BI_JPEG (4): a JPEG file as the pixel data
	CompressionPNG                               // BI_PNG (5): a PNG file as the pixel data
	CompressionAlphaBitfields                    // BI_ALPHABITFIELDS (6, Windows CE): RGBA masks
	CompressionRLE24                             // OS/2 2.x RLE at 24 bpp (stored 4)
	CompressionHuffman1D                         // OS/2 2.x 1 bpp Huffman (stored 3); rejected
)

// ColorSpace is the V4/V5 bV4CSType field.
type ColorSpace uint8

const (
	// ColorSpaceNone: the header has no colour-space field (before V4).
	// Browsers treat the pixels as sRGB.
	ColorSpaceNone ColorSpace = iota
	// ColorSpaceCalibratedRGB (LCS_CALIBRATED_RGB, 0): endpoints and gamma
	// in the header; see Calibrated.
	ColorSpaceCalibratedRGB
	// ColorSpaceSRGB ('sRGB').
	ColorSpaceSRGB
	// ColorSpaceWindows ('Win '), the system default, which is sRGB.
	ColorSpaceWindows
	// ColorSpaceLinked (PROFILE_LINKED, 'LINK'): the profile is a file
	// name. Never opened (both browsers refuse it on security grounds);
	// the pixels are treated as sRGB.
	ColorSpaceLinked
	// ColorSpaceEmbedded (PROFILE_EMBEDDED, 'MBED', V5 only): Info.ICC.
	ColorSpaceEmbedded
	// ColorSpaceUnknown: any other value; treated as sRGB.
	ColorSpaceUnknown
)

// Calibrated is the LCS_CALIBRATED_RGB description. Both browsers read the
// first two 2.30 fixed-point numbers of each CIEXYZ endpoint as x, y
// chromaticities (ignoring the third), assume a D65 white point, and use
// each 16.16 gamma as a decoding exponent. This package reports the values
// the same way so that Info.Profile matches them.
type Calibrated struct {
	Red, Green, Blue [2]float64 // x, y
	Gamma            [3]float64 // red, green, blue decoding exponents
}

// Info describes a BMP or DIB. Fields not present in the header variant
// are zero.
type Info struct {
	Width, Height int  // pixels; Height is positive even for top-down files
	TopDown       bool // stored height was negative (Windows V3+ only)
	Header        HeaderKind
	HeaderSize    int // the info header size field
	BitCount      int // as stored: 0 (BI_JPEG, BI_PNG), 1, 2, 4, 8, 16, 24 or 32
	Compression   Compression
	// PaletteSize is the number of colour table entries read: biClrUsed,
	// or 2^BitCount when that is zero or larger, cut to what fits before
	// the pixel data. Indexes at or past it decode as opaque black.
	PaletteSize int
	// Masks are the red, green, blue and alpha masks applied at 16 and 32
	// bpp after the browser rules: the defaults (5-5-5 and 8-8-8) without
	// BI_BITFIELDS, masks trimmed to BitCount, and Masks[3] zero when
	// alpha is ignored (see DESIGN.md "Alpha").
	Masks [4]uint32
	// DataOffset is where the pixel data starts (bfOffBits for files).
	DataOffset    int64
	XPelsPerMeter int
	YPelsPerMeter int

	ColorSpace ColorSpace
	Calibrated Calibrated // valid when ColorSpace is ColorSpaceCalibratedRGB
	// Intent is the V5 rendering intent mapped to icc (LCS_GM_BUSINESS
	// Saturation, LCS_GM_GRAPHICS RelativeColorimetric, LCS_GM_IMAGES
	// Perceptual, LCS_GM_ABS_COLORIMETRIC AbsoluteColorimetric).
	// Perceptual when absent or unknown.
	Intent icc.Intent
	// ICC is the embedded profile (V5 PROFILE_EMBEDDED; its offset counts
	// from the start of the info header). Nil when absent, out of range,
	// or larger than MaxProfileBytes.
	ICC []byte

	// HasAlpha reports that the decoded image has a pixel with alpha
	// below 255 (RLE skips, AND masks and alpha masks included). Parse
	// leaves it false; the decode functions set it.
	HasAlpha bool
}

// Profile returns the colour profile browsers apply to the pixels: the
// parsed embedded profile, a matrix/TRC profile built from Calibrated, or
// icc.SRGB() for every other ColorSpace. An embedded or calibrated
// profile that does not parse or build gives icc.SRGB() and the error, so
// callers can log it and still convert (both browsers fall back to sRGB).
// A nil Info gives icc.SRGB().
//
// Building the calibrated profile needs the add-only icc.NewRGB proposed
// in DESIGN.md.
func (in *Info) Profile() (*icc.Profile, error) { panic(sketch) }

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
	// file header; the pixel data follows the masks and palette directly.
	DIBClipboard
)

// Decoder holds limits and options. The zero value is ready to use and
// behaves as Chromium does.
type Decoder struct {
	// MaxPixels bounds width times height. Zero or less means
	// DefaultMaxPixels. MaxDimension applies regardless.
	MaxPixels int64
	// AllowEmbedded decodes BI_JPEG and BI_PNG pixel data with the
	// standard library's image/jpeg and image/png (the embedded image must
	// have the header's size, else ErrFormat). False, the zero value,
	// rejects them with ErrUnsupported, as Chromium and Firefox do.
	AllowEmbedded bool
}

// Parse reads the file header, info header, masks and colour table of a
// BMP file without decoding pixels. It reads data only up to the pixel
// data offset, plus the embedded profile range of a V5 header.
func (d *Decoder) Parse(data []byte) (*Info, error) { panic(sketch) }

// DecodeImage decodes a whole BMP file. The result is always NRGBA, in the
// file's colour space (see Info.Profile). A file cut short is not an
// error: rows not present are transparent, as in both browsers, and
// DecodePrefix tells how much arrived. Errors are ErrFormat, ErrTooLarge
// (with the Info) and ErrUnsupported.
func (d *Decoder) DecodeImage(data []byte) (*image.NRGBA, *Info, error) { panic(sketch) }

// DecodePrefix decodes a prefix of a BMP file that is still arriving, for
// progressive display. It returns the image allocated at full size, the
// rectangle of rows decoded so far (bottom rows first for bottom-up files;
// the run of complete rows for RLE), and io.ErrUnexpectedEOF while more
// data is needed. A nil error means the image is complete and valid is
// its bounds. Before the headers are complete it returns a nil image and
// io.ErrUnexpectedEOF. The work is proportional to len(data); callers
// re-run it on longer prefixes (see image/incremental).
func (d *Decoder) DecodePrefix(data []byte) (img *image.NRGBA, valid image.Rectangle, info *Info, err error) {
	panic(sketch)
}

// DecodeDIB decodes a headerless DIB (info header first) under the rules
// of kind. For DIBIcon, Info.Height is the image height (half the stored
// height) and the AND mask has been applied. Errors are as DecodeImage,
// plus ErrUnsupported for a zero kind.
func (d *Decoder) DecodeDIB(data []byte, kind DIBKind) (*image.NRGBA, *Info, error) {
	panic(sketch)
}

// Decode reads a BMP file from r with the default limits. It reads only
// the bytes the headers say the image needs (see DESIGN.md "Limits"),
// never the rest of r. It is not yet registered with image.Decode.
func Decode(r io.Reader) (image.Image, error) { panic(sketch) }

// DecodeConfig returns the size and image/color.NRGBAModel of a BMP file,
// reading only its headers.
func DecodeConfig(r io.Reader) (image.Config, error) { panic(sketch) }

// DecodeMax is Decode with a limit of maxPixels (width times height) in
// place of DefaultMaxPixels, and with the Info. maxPixels of zero or less
// means DefaultMaxPixels. Over the limit it returns ErrTooLarge and the
// Info, having read only the headers.
func DecodeMax(r io.Reader, maxPixels int) (image.Image, *Info, error) { panic(sketch) }
