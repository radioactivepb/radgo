package ico

import (
	"errors"
	"image"
	"math"
)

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
	// MaxPixels bounds one decoded entry. Zero means DefaultMaxPixels.
	// A negative value means no limit (beyond the pixels whose NRGBA
	// bytes an int can count), for trusted input only: an entry of a few
	// dozen bytes can then declare an image of gigabytes.
	MaxPixels int
	// MaxEntries bounds the directory. Zero means DefaultMaxEntries. A
	// negative value means no limit (the format allows 65535 entries).
	MaxEntries int
}

// PixelSize returns the device pixel size for an image of cssPx CSS
// pixels at devicePixelRatio scale: ceil(cssPx*scale), at least 1.
// A scale that is not finite and positive counts as 1.
func PixelSize(cssPx int, scale float64) int {
	if !(scale > 0) || math.IsInf(scale, 0) {
		scale = 1
	}
	return max(1, int(math.Ceil(float64(cssPx)*scale)))
}
