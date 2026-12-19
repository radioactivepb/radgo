package ico

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"slices"

	"git.radon.win/radon/radlib-go/v2/image/bmp"
)

func init() {
	image.RegisterFormat("ico", "\x00\x00\x01\x00", Decode, DecodeConfig)
	image.RegisterFormat("ico", "\x00\x00\x02\x00", Decode, DecodeConfig)
}

const (
	dirHeaderLen = 6
	dirEntryLen  = 16
)

var pngSig = []byte("\x89PNG\r\n\x1a\n")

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

func (d *Decoder) maxEntries() int {
	switch {
	case d == nil || d.MaxEntries == 0:
		return DefaultMaxEntries
	case d.MaxEntries < 0:
		return math.MaxInt
	}
	return d.MaxEntries
}

func formatErr(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrFormat}, a...)...)
}

// Parse reads the directory. Entries whose data lies past the end of data
// are kept (a file still arriving, or a truncated one); DecodeEntry
// reports them. Errors: ErrFormat (wrapping io.ErrUnexpectedEOF when data
// ends inside the directory) and ErrTooLarge for more than MaxEntries
// entries.
func (d *Decoder) Parse(data []byte) (*Info, error) {
	if len(data) < dirHeaderLen {
		return nil, fmt.Errorf("%w: %w", ErrFormat, io.ErrUnexpectedEOF)
	}
	kind := Kind(binary.LittleEndian.Uint16(data[2:]))
	if kind != KindIcon && kind != KindCursor {
		return nil, formatErr("type %d", kind)
	}
	n := int(binary.LittleEndian.Uint16(data[4:]))
	if n == 0 {
		return nil, formatErr("no entries")
	}
	if n > d.maxEntries() {
		return nil, fmt.Errorf("%w: %d entries, limit %d", ErrTooLarge, n, d.maxEntries())
	}
	dirEnd := int64(dirHeaderLen + dirEntryLen*n)
	if int64(len(data)) < dirEnd {
		return nil, fmt.Errorf("%w: %w", ErrFormat, io.ErrUnexpectedEOF)
	}
	info := &Info{Kind: kind, Entries: make([]Entry, n)}
	for i := range n {
		b := data[dirHeaderLen+dirEntryLen*i:]
		e := Entry{
			Width:  int(b[0]),
			Height: int(b[1]),
			Colors: int(b[2]),
			Size:   int64(binary.LittleEndian.Uint32(b[8:])),
			Offset: int64(binary.LittleEndian.Uint32(b[12:])),
		}
		if e.Width == 0 {
			e.Width = 256
		}
		if e.Height == 0 {
			e.Height = 256
		}
		f1, f2 := int(binary.LittleEndian.Uint16(b[4:])), int(binary.LittleEndian.Uint16(b[6:]))
		if kind == KindCursor {
			e.HotSpot = image.Pt(f1, f2)
		} else {
			e.BitCount = f2
			if e.BitCount == 0 && e.Colors > 0 {
				for c := e.Colors - 1; c > 0; c >>= 1 {
					e.BitCount++
				}
			}
		}
		if e.Offset < dirEnd {
			return nil, formatErr("entry %d data at %d, inside the directory", i, e.Offset)
		}
		head := data[min(e.Offset, int64(len(data))):]
		head = head[:min(len(head), 8, int(min(e.Size, 8)))]
		switch {
		case len(head) == 8 && bytes.Equal(head, pngSig):
			e.Encoding = EncodingPNG
		case len(head) == 8 || (len(head) >= 4 && !bytes.HasPrefix(pngSig, head[:4])):
			e.Encoding = EncodingBMP
		}
		info.Entries[i] = e
	}
	return info, nil
}

// DecodeEntry decodes entry i of the file in data. A BMP entry is decoded
// as bmp.DIBIcon; a PNG entry with image/png and converted to NRGBA. The
// decoded size must equal the directory size, except that a stored 0
// (read as 256) accepts the entry's own size, as Firefox does. Errors:
// ErrRange, ErrFormat, ErrTooLarge, the image/bmp errors, and
// io.ErrUnexpectedEOF when the entry's data is not all present.
func (d *Decoder) DecodeEntry(data []byte, i int) (*image.NRGBA, error) {
	info, err := d.Parse(data)
	if err != nil {
		return nil, err
	}
	if i < 0 || i >= len(info.Entries) {
		return nil, ErrRange
	}
	e := info.Entries[i]
	if e.Offset+e.Size > int64(len(data)) {
		return nil, io.ErrUnexpectedEOF
	}
	return d.decodeEntry(e, data[e.Offset:e.Offset+e.Size])
}

// decodeEntry decodes one entry's bytes.
func (d *Decoder) decodeEntry(e Entry, b []byte) (*image.NRGBA, error) {
	var img *image.NRGBA
	if bytes.HasPrefix(b, pngSig) {
		cfg, err := png.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("%w: PNG entry: %w", ErrFormat, err)
		}
		if int64(cfg.Width)*int64(cfg.Height) > d.maxPixels() {
			return nil, fmt.Errorf("%w: %dx%d entry, limit %d pixels", ErrTooLarge, cfg.Width, cfg.Height, d.maxPixels())
		}
		if err := sizeOK(e, cfg.Width, cfg.Height); err != nil {
			return nil, err
		}
		m, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("%w: PNG entry: %w", ErrFormat, err)
		}
		img = toNRGBA(m)
	} else {
		// A DIB whose header disagrees with the directory is refused
		// before its pixels are allocated: limit it to the directory's
		// size (256 means "256 or more"), and on ErrTooLarge compare the
		// sizes from the Info bmp returns.
		lim := d.maxPixels()
		if e.Width < 256 && e.Height < 256 {
			lim = min(lim, int64(e.Width)*int64(e.Height))
		}
		bd := bmp.Decoder{MaxPixels: int(max(lim, 1))}
		m, info, err := bd.DecodeDIB(b, bmp.DIBIcon)
		if err != nil {
			if errors.Is(err, bmp.ErrTooLarge) && info != nil {
				if err := sizeOK(e, info.Width, info.Height); err != nil {
					return nil, err
				}
			}
			return nil, err
		}
		if err := sizeOK(e, info.Width, info.Height); err != nil {
			return nil, err
		}
		img = m
	}
	return img, nil
}

func sizeOK(e Entry, w, h int) error {
	if (w == e.Width || e.Width == 256) && (h == e.Height || e.Height == 256) {
		return nil
	}
	return formatErr("entry is %dx%d, directory says %dx%d", w, h, e.Width, e.Height)
}

// toNRGBA converts m to NRGBA at the origin; 16-bit samples are rounded
// to 8 bits.
func toNRGBA(m image.Image) *image.NRGBA {
	if n, ok := m.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) {
		return n
	}
	b := m.Bounds()
	n := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	switch m.(type) {
	case *image.NRGBA64, *image.RGBA64, *image.Gray16:
		// draw truncates 16-bit samples; round instead, as Chromium does.
		for y := 0; y < b.Dy(); y++ {
			for x := 0; x < b.Dx(); x++ {
				c := color.NRGBA64Model.Convert(m.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA64)
				r8 := func(v uint16) uint8 { return uint8((uint32(v)*255 + 32767) / 65535) }
				n.SetNRGBA(x, y, color.NRGBA{r8(c.R), r8(c.G), r8(c.B), r8(c.A)})
			}
		}
	default:
		draw.Draw(n, n.Rect, m, b.Min, draw.Src)
	}
	return n
}

// order returns entry indexes in Largest order: area, then BitCount, both
// descending, then directory order.
func order(entries []Entry) []int {
	idx := make([]int, len(entries))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(a, b int) int {
		ea, eb := entries[a], entries[b]
		if d := eb.Width*eb.Height - ea.Width*ea.Height; d != 0 {
			return d
		}
		return eb.BitCount - ea.BitCount
	})
	return idx
}

// Largest returns the index of the entry an image element shows: the
// largest area, then the highest BitCount, then the first in directory
// order. It returns -1 for no entries.
func Largest(entries []Entry) int {
	if len(entries) == 0 {
		return -1
	}
	return order(entries)[0]
}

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
func Select(entries []Entry, px int) (index int, score float64) {
	if len(entries) == 0 {
		return -1, 0
	}
	if px <= 0 {
		return Largest(entries), 1
	}
	best, bestScore := -1, -1.0
	p := float64(px)
	for _, i := range order(entries) {
		e := entries[i]
		avg := float64(e.Width+e.Height) / 2
		var s float64
		switch {
		case e.Width == px && e.Height == px:
			s = 1
		case e.Width >= 8*px || e.Height >= 8*px:
			s = min(1, p/avg) * 0.01
		case e.Width >= px && e.Height >= px:
			s = p/avg*0.01 + 0.15
		default:
			s = min(1, avg/p)*0.01 + 0.1
		}
		if s > bestScore {
			best, bestScore = i, s
		}
	}
	return best, bestScore
}

// maxEntryOffset bounds how far into a stream Decode looks for the entry
// it decodes; an entry that starts later is refused with ErrTooLarge.
const maxEntryOffset = 64 << 20

// Decode reads an ICO or CUR file from r and returns its Largest entry.
// It reads the directory, then only up to the end of that entry. It is
// registered with image.Decode as "ico", for both ICO and CUR files.
func Decode(r io.Reader) (image.Image, error) {
	m, _, err := DecodeMax(r, 0)
	if err != nil {
		return nil, err
	}
	return m, nil
}

// readDir reads the directory from r.
func (d *Decoder) readDir(r io.Reader) ([]byte, *Info, error) {
	buf := make([]byte, dirHeaderLen)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, nil, readErr(err)
	}
	n := int(binary.LittleEndian.Uint16(buf[4:]))
	if n > d.maxEntries() {
		return nil, nil, fmt.Errorf("%w: %d entries, limit %d", ErrTooLarge, n, d.maxEntries())
	}
	more := make([]byte, dirEntryLen*n)
	if _, err := io.ReadFull(r, more); err != nil {
		return nil, nil, readErr(err)
	}
	buf = append(buf, more...)
	info, err := d.Parse(buf)
	return buf, info, err
}

// readErr is the error for a directory that could not be read: ErrFormat
// wrapping io.ErrUnexpectedEOF when r ended, else the reader's own error.
func readErr(err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return fmt.Errorf("%w: %w", ErrFormat, io.ErrUnexpectedEOF)
	}
	return err
}

// DecodeConfig returns the Largest entry's directory size and
// color.NRGBAModel, reading only the directory.
func DecodeConfig(r io.Reader) (image.Config, error) {
	var d Decoder
	_, info, err := d.readDir(r)
	if err != nil {
		return image.Config{}, err
	}
	e := info.Entries[Largest(info.Entries)]
	return image.Config{ColorModel: color.NRGBAModel, Width: e.Width, Height: e.Height}, nil
}

// DecodeMax is Decode with a limit of maxPixels in place of
// DefaultMaxPixels, and with the Info. maxPixels of zero means
// DefaultMaxPixels, and a negative value no limit, as for
// [Decoder].MaxPixels. An entry larger than 4*maxPixels + 1 MiB bytes, or
// starting more than 64 MiB into the stream, is refused with ErrTooLarge
// before it is read. A stream that ends early is io.ErrUnexpectedEOF;
// other read errors are returned as the reader gave them.
func DecodeMax(r io.Reader, maxPixels int) (image.Image, *Info, error) {
	d := Decoder{MaxPixels: maxPixels}
	buf, info, err := d.readDir(r)
	if err != nil {
		return nil, info, err
	}
	e := info.Entries[Largest(info.Entries)]
	// maxPixels is at most math.MaxInt/4, so this cannot wrap.
	px := d.maxPixels()
	if e.Size > 4*px+min(1<<20, math.MaxInt64-4*px) || e.Offset > maxEntryOffset {
		return nil, info, fmt.Errorf("%w: entry of %d bytes at %d", ErrTooLarge, e.Size, e.Offset)
	}
	if _, err := io.CopyN(io.Discard, r, e.Offset-int64(len(buf))); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, info, err
	}
	b, err := io.ReadAll(io.LimitReader(r, e.Size))
	if err != nil {
		return nil, info, err
	}
	if int64(len(b)) < e.Size {
		return nil, info, io.ErrUnexpectedEOF
	}
	m, err := d.decodeEntry(e, b)
	if err != nil {
		return nil, info, err
	}
	return m, info, nil
}
