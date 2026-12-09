package ico

import (
	"errors"
	"image"
	"io"
	"math"
)

const sketch = "ico: API sketch, not implemented"

// DefaultMaxPixels bounds one decoded entry when a Decoder sets no limit.
// Directory sizes stop at 256, but PNG entries and BMP entries whose
// directory size byte is 0 can be larger.
const DefaultMaxPixels = 1 << 24

// DefaultMaxEntries bounds the directory when a Decoder sets no limit.
const DefaultMaxEntries = 4096

var (
	// ErrFormat reports data that is not an ICO or CUR file: shorter than
	// the directory, a type that is not 1 or 2, no entries, an
	// entry whose data starts inside the directory, or an entry whose
	// decoded size does not match the directory (see Decoder.DecodeEntry).
	ErrFormat = errors.New("ico: invalid ICO or CUR")

	// ErrTooLarge reports a directory over MaxEntries or an entry over
	// MaxPixels.
	ErrTooLarge = errors.New("ico: image too large")

	// ErrRange reports an entry index outside Info.Entries.
	ErrRange = errors.New("ico: entry index out of range")
)

// Kind is the file type from the directory header. The zero value is not
// a valid file.
type Kind uint8

const (
	KindIcon   Kind = 1 // ICO
	KindCursor Kind = 2 // CUR
)

// Encoding is how an entry's image is stored, known from its first bytes.
type Encoding uint8

const (
	// EncodingUnknown: the entry's first bytes are not in the data yet.
	EncodingUnknown Encoding = iota
	EncodingBMP              // a DIB: info header, palette, XOR bitmap, AND mask
	EncodingPNG              // a whole PNG file
)

// Entry is one directory entry.
type Entry struct {
	// Width and Height are the directory's size; a stored 0 means 256.
	Width, Height int
	// Colors is the stored colour count byte (0 means 256 or more, or
	// not given).
	Colors int
	// BitCount is the directory's bit depth for icons, or, when that is 0,
	// the smallest depth for Colors (Chromium). Cursors store the hot spot
	// there instead, so BitCount is 0 for them. It is only used to rank
	// entries; the entry's own header decides how it decodes.
	BitCount int
	// HotSpot is the cursor hot spot in entry pixels (zero for icons).
	HotSpot image.Point
	// Offset and Size locate the entry's data in the file.
	Offset, Size int64
	// Encoding is set by Parse when the entry's first bytes are present.
	Encoding Encoding
}

// Info is a parsed directory.
type Info struct {
	Kind Kind
	// Entries are in directory order.
	Entries []Entry
}

// Decoder holds limits. The zero value is ready to use.
type Decoder struct {
	// MaxPixels bounds one decoded entry. Zero or less means
	// DefaultMaxPixels.
	MaxPixels int64
	// MaxEntries bounds the directory. Zero or less means
	// DefaultMaxEntries.
	MaxEntries int
}

// Parse reads the directory. Entries whose data lies past the end of data
// are kept (a file still arriving, or a truncated one); DecodeEntry
// reports them.
func (d *Decoder) Parse(data []byte) (*Info, error) { panic(sketch) }

// DecodeEntry decodes entry i of the file in data. A BMP entry is decoded
// as bmp.DIBIcon; a PNG entry with image/png and converted to NRGBA. The
// decoded size must equal the directory size, except that a stored 0
// (read as 256) accepts the entry's own size, as Firefox does. Errors:
// ErrRange, ErrFormat, ErrTooLarge, the image/bmp errors, and
// io.ErrUnexpectedEOF when the entry's data is not all present.
func (d *Decoder) DecodeEntry(data []byte, i int) (*image.NRGBA, error) { panic(sketch) }

// Largest returns the index of the entry an image element shows: the
// largest area, then the highest BitCount, then the first in directory
// order. It returns -1 for no entries.
func Largest(entries []Entry) int { panic(sketch) }

// Select returns the index of the entry Chromium would use for a favicon
// of px by px device pixels (components/favicon_base
// select_favicon_frames.cc), and its score in [0, 1]:
//   - an exact px by px entry scores 1;
//   - otherwise, best first: entries at least px in both directions and
//     under 8*px in both (downscaled; the closest wins), then entries
//     smaller than px in a direction (upscaled; the closest wins), then
//     entries with an edge of 8*px or more ("huge", a different style).
//
// Candidates are taken in Largest order, so ties go to the larger then
// deeper entry. px of zero or less returns Largest with score 1. It
// returns -1, 0 for no entries.
func Select(entries []Entry, px int) (index int, score float64) { panic(sketch) }

// PixelSize returns the device pixel size for an image of cssPx CSS
// pixels at devicePixelRatio scale: ceil(cssPx*scale), at least 1.
// A scale that is not finite and positive counts as 1.
func PixelSize(cssPx int, scale float64) int {
	if !(scale > 0) || math.IsInf(scale, 0) {
		scale = 1
	}
	return max(1, int(math.Ceil(float64(cssPx)*scale)))
}

// Decode reads an ICO or CUR file from r and returns its Largest entry.
// It reads the directory, then only up to the end of that entry.
// It is the function registered with image.Decode.
func Decode(r io.Reader) (image.Image, error) { panic(sketch) }

// DecodeConfig returns the Largest entry's directory size and
// color.NRGBAModel, reading only the directory.
func DecodeConfig(r io.Reader) (image.Config, error) { panic(sketch) }

// DecodeMax is Decode with a limit of maxPixels in place of
// DefaultMaxPixels, and with the Info. maxPixels of zero or less means
// DefaultMaxPixels.
func DecodeMax(r io.Reader, maxPixels int) (image.Image, *Info, error) { panic(sketch) }

func init() {
	image.RegisterFormat("ico", "\x00\x00\x01\x00", Decode, DecodeConfig)
	image.RegisterFormat("ico", "\x00\x00\x02\x00", Decode, DecodeConfig)
}
