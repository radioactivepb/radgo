package xcursor

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"slices"
	"time"
)

// Default limits; see Options.
const (
	// DefaultMaxSide is the largest image width or height, in pixels.
	// libXcursor accepts up to 32767; real themes stay at or below 256.
	DefaultMaxSide = 1024
	// DefaultMaxImages is the largest number of images (frames at all
	// sizes) in one file.
	DefaultMaxImages = 4096
	// DefaultMaxPixels bounds the pixels of all images together, which is
	// what Decode allocates (4 bytes each): 16 Mi pixels, 64 MiB.
	DefaultMaxPixels = 1 << 24
	// DefaultMaxFileSize is the largest file Decode and Theme.Load read,
	// in bytes.
	DefaultMaxFileSize = 64 << 20
)

// Errors returned by Decode and Theme.
var (
	// ErrFormat reports a file that is not a well-formed XCursor file.
	ErrFormat = errors.New("xcursor: invalid file")
	// ErrTooLarge reports a file over one of the limits in Options.
	ErrTooLarge = errors.New("xcursor: file too large")
	// ErrNotFound reports a cursor that no theme on the path has.
	ErrNotFound = errors.New("xcursor: cursor not found")
)

// Options sets Decode's limits. A nil *Options or a zero field means the
// default; a negative field means no limit.
type Options struct {
	MaxSide     int // largest width or height in pixels (DefaultMaxSide)
	MaxImages   int // largest number of images (DefaultMaxImages)
	MaxPixels   int // largest total of pixels over all images (DefaultMaxPixels)
	MaxFileSize int // largest file in bytes (DefaultMaxFileSize)
}

func limit(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return int(^uint(0) >> 1)
	}
	return v
}

// Image is one cursor image: a still cursor at one size, or one frame of
// an animated cursor.
type Image struct {
	// Size is the nominal size the image was made for, in pixels. It
	// usually equals the width, but need not.
	Size int
	// Hotspot is the point of the image that is the pointer position, in
	// image pixels from the top-left corner. X is at most the width and
	// Y at most the height: a hotspot on the right or bottom edge, just
	// outside the pixels, is accepted as libXcursor accepts it.
	Hotspot image.Point
	// Delay is how long an animation frame stays up. Still cursors often
	// carry one too; it only matters when there are several frames.
	Delay time.Duration
	// RGBA holds the pixels, premultiplied by alpha as in the file, with
	// bounds starting at (0, 0).
	RGBA *image.RGBA
}

// File is a decoded XCursor file.
type File struct {
	// Images holds every image in the file's table-of-contents order.
	// Frames of an animation are in display order.
	Images []Image
}

// Sizes returns the distinct nominal sizes in the file, smallest first.
func (f *File) Sizes() []int {
	var s []int
	for _, im := range f.Images {
		if !slices.Contains(s, im.Size) {
			s = append(s, im.Size)
		}
	}
	slices.Sort(s)
	return s
}

// Best returns the images, in order, of the nominal size closest to size:
// one image for a still cursor, the frames for an animated one. Between
// equally close sizes it takes the one that comes first in the file, as
// libXcursor does. It returns nil for a file with no images. The slice shares f.Images'
// images; it is newly allocated.
func (f *File) Best(size int) []Image {
	best, found := 0, false
	for _, im := range f.Images {
		if !found || abs(im.Size-size) < abs(best-size) {
			best, found = im.Size, true
		}
	}
	var out []Image
	for _, im := range f.Images {
		if found && im.Size == best {
			out = append(out, im)
		}
	}
	return out
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// File layout (all little-endian 32-bit words): the header is "Xcur",
// header size, version and TOC length, then the TOC: (type, subtype,
// position) per chunk. Each chunk starts with header size, type, subtype
// and version; an image chunk goes on with width, height, xhot, yhot and
// delay (ms), then width*height ARGB pixels.
const (
	magic          = "Xcur"
	fileHeaderSize = 16
	tocEntrySize   = 12
	imageType      = 0xfffd0002
	imageHeader    = 36
)

var le = binary.LittleEndian

// Decode reads an XCursor file from r, reading at most opts.MaxFileSize
// bytes. Comment chunks and chunks of unknown type are skipped. It
// returns an error wrapping ErrFormat for a malformed file (bad magic,
// an offset or length outside the file, an empty image, a hotspot
// past its image (x over the width or y over the height; a hotspot on
// the right or bottom edge is accepted, as libXcursor accepts it), or a
// chunk header that does not match its TOC entry) and ErrTooLarge for one over a limit; a file with no images is
// not an error.
//
// Colour channels above their pixel's alpha, which premultiplied data
// cannot hold, are lowered to the alpha.
func Decode(r io.Reader, opts *Options) (*File, error) {
	var o Options
	if opts != nil {
		o = *opts
	}
	maxFile := limit(o.MaxFileSize, DefaultMaxFileSize)
	lr := io.Reader(r)
	if maxFile < int(^uint(0)>>1) {
		lr = io.LimitReader(r, int64(maxFile)+1)
	}
	data, err := io.ReadAll(lr)
	if err != nil {
		return nil, fmt.Errorf("xcursor: read: %w", err)
	}
	if len(data) > maxFile {
		return nil, fmt.Errorf("%w: over %d bytes", ErrTooLarge, maxFile)
	}
	return decode(data, &o)
}

func decode(data []byte, o *Options) (*File, error) {
	maxSide := limit(o.MaxSide, DefaultMaxSide)
	maxImages := limit(o.MaxImages, DefaultMaxImages)
	maxPixels := limit(o.MaxPixels, DefaultMaxPixels)

	if len(data) < fileHeaderSize || string(data[:4]) != magic {
		return nil, fmt.Errorf("%w: no XCursor header", ErrFormat)
	}
	hsize := le.Uint32(data[4:])
	ntoc := le.Uint32(data[12:])
	if hsize < fileHeaderSize || uint64(hsize) > uint64(len(data)) {
		return nil, fmt.Errorf("%w: header size %d", ErrFormat, hsize)
	}
	if uint64(hsize)+uint64(ntoc)*tocEntrySize > uint64(len(data)) {
		return nil, fmt.Errorf("%w: table of contents runs past the end", ErrFormat)
	}

	// Check every image entry and the limits before allocating anything,
	// so a hostile file costs no more than its own size to reject.
	type entry struct {
		size, pos uint32
		w, h      int
	}
	var entries []entry
	pixels := 0
	toc := data[hsize:]
	for i := uint32(0); i < ntoc; i++ {
		e := toc[i*tocEntrySize:]
		typ, sub, pos := le.Uint32(e), le.Uint32(e[4:]), le.Uint32(e[8:])
		if typ != imageType {
			continue // comments and unknown chunks
		}
		if len(entries) >= maxImages {
			return nil, fmt.Errorf("%w: more than %d images", ErrTooLarge, maxImages)
		}
		if uint64(pos)+imageHeader > uint64(len(data)) {
			return nil, fmt.Errorf("%w: image %d at offset %d is past the end", ErrFormat, len(entries), pos)
		}
		c := data[pos:]
		chsize, ctyp, csub := le.Uint32(c), le.Uint32(c[4:]), le.Uint32(c[8:])
		if chsize < imageHeader || ctyp != typ || csub != sub {
			return nil, fmt.Errorf("%w: image %d: chunk header does not match its entry", ErrFormat, len(entries))
		}
		w, h := le.Uint32(c[16:]), le.Uint32(c[20:])
		xhot, yhot := le.Uint32(c[24:]), le.Uint32(c[28:])
		if w == 0 || h == 0 {
			return nil, fmt.Errorf("%w: image %d is empty", ErrFormat, len(entries))
		}
		if uint64(w) > uint64(maxSide) || uint64(h) > uint64(maxSide) {
			return nil, fmt.Errorf("%w: image %d is %dx%d, over %d pixels a side", ErrTooLarge, len(entries), w, h, maxSide)
		}
		if xhot > w || yhot > h {
			return nil, fmt.Errorf("%w: image %d: hotspot (%d, %d) past %dx%d", ErrFormat, len(entries), xhot, yhot, w, h)
		}
		// w and h may each be up to 2^32-1 when MaxSide is negative, so
		// n*4 can wrap: compare n with the room left instead.
		n := uint64(w) * uint64(h)
		if n > (uint64(len(data))-uint64(pos)-imageHeader)/4 {
			return nil, fmt.Errorf("%w: image %d pixels run past the end", ErrFormat, len(entries))
		}
		if n > uint64(maxPixels-pixels) {
			return nil, fmt.Errorf("%w: more than %d pixels in all", ErrTooLarge, maxPixels)
		}
		pixels += int(n)
		entries = append(entries, entry{sub, pos, int(w), int(h)})
	}

	f := &File{Images: make([]Image, len(entries))}
	for i, en := range entries {
		c := data[en.pos:]
		img := image.NewRGBA(image.Rect(0, 0, en.w, en.h))
		src := c[imageHeader : imageHeader+en.w*en.h*4]
		dst := img.Pix
		for p := 0; p < len(src); p += 4 {
			// ARGB in a little-endian word: bytes B, G, R, A.
			b, g, r, a := src[p], src[p+1], src[p+2], src[p+3]
			dst[p], dst[p+1], dst[p+2], dst[p+3] = min(r, a), min(g, a), min(b, a), a
		}
		f.Images[i] = Image{
			Size:    int(en.size),
			Hotspot: image.Pt(int(le.Uint32(c[24:])), int(le.Uint32(c[28:]))),
			Delay:   time.Duration(le.Uint32(c[32:])) * time.Millisecond,
			RGBA:    img,
		}
	}
	return f, nil
}
