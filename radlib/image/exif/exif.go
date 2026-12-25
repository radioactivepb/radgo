// Package exif reads EXIF metadata (the TIFF structure inside a JPEG APP1
// segment, a PNG eXIf chunk or a WebP EXIF chunk) and applies the
// Orientation tag to an image, as browsers do for image-orientation:
// from-image.
//
// # Quick start
//
//	d, err := exif.Parse(info.EXIF) // from jpegmeta.Parse
//	if err != nil {
//		return err
//	}
//	img = exif.Orient(img, d.Orientation())
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package exif

import (
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"math"
)

// ErrFormat reports data that is not a TIFF structure.
var ErrFormat = errors.New("exif: invalid data")

// Well-known tags.
const (
	TagOrientation      = 0x0112
	TagMake             = 0x010F
	TagModel            = 0x0110
	TagDateTime         = 0x0132
	TagExifIFD          = 0x8769
	TagGPSIFD           = 0x8825
	TagDateTimeOriginal = 0x9003
	TagPixelXDimension  = 0xA002
	TagPixelYDimension  = 0xA003
)

// IFD names the directory a tag came from.
type IFD uint8

// The directories of an Exif block: IFD0 (the main image), IFD1 (the
// thumbnail), and the Exif, GPS and interoperability sub-IFDs.
const (
	IFD0 IFD = iota
	IFD1     // thumbnail
	ExifIFD
	GPSIFD
	InteropIFD
)

// Tag is one directory entry. Values are decoded from the TIFF types:
// integers (BYTE, SHORT, LONG and their signed forms) into Ints,
// RATIONAL and SRATIONAL into Rats as numerator/denominator pairs,
// ASCII into Str (without the terminating NUL), and the rest (UNDEFINED,
// FLOAT, DOUBLE) kept in Raw. BYTE values are in both Ints and Raw.
//
// Raw is not a copy: it aliases the slice given to Parse, so it keeps
// that buffer alive and changes if the caller changes the buffer. Copy it
// to keep it independently. Ints, Rats and Str are owned by the Tag.
type Tag struct {
	IFD   IFD
	ID    uint16
	Type  uint16
	Count uint32
	Ints  []int64
	Rats  [][2]int64
	Str   string
	Raw   []byte
}

// Float returns the value as a float64: the first rational or integer.
func (t *Tag) Float() (float64, bool) {
	if len(t.Rats) > 0 && t.Rats[0][1] != 0 {
		return float64(t.Rats[0][0]) / float64(t.Rats[0][1]), true
	}
	if len(t.Ints) > 0 {
		return float64(t.Ints[0]), true
	}
	return math.NaN(), false
}

// Data is parsed EXIF metadata.
type Data struct {
	Tags []Tag
}

// Find returns the first tag with the given ID in the given IFD.
func (d *Data) Find(ifd IFD, id uint16) *Tag {
	for i := range d.Tags {
		if d.Tags[i].IFD == ifd && d.Tags[i].ID == id {
			return &d.Tags[i]
		}
	}
	return nil
}

// Orientation returns the IFD0 Orientation (1-8), or 1 when it is absent
// or invalid.
func (d *Data) Orientation() int {
	if t := d.Find(IFD0, TagOrientation); t != nil && len(t.Ints) > 0 && t.Ints[0] >= 1 && t.Ints[0] <= 8 {
		return int(t.Ints[0])
	}
	return 1
}

// limits against hostile input
const (
	maxTags    = 4096
	maxValue   = 1 << 20 // bytes of one tag value in the file
	maxTotal   = 1 << 26 // bytes of all tag values together, as held in memory (BYTE values cost 8 each)
	maxEntries = 1 << 16 // directory entries looked at, valid or not
)

var typeSize = [...]int{0, 1, 1, 2, 4, 8, 1, 1, 2, 4, 8, 4, 8}

// heldSize is the memory a decoded value takes per byte of file data:
// integers and rationals are held as int64.
var heldSize = [...]uint64{0, 8, 1, 4, 2, 2, 8, 1, 4, 2, 2, 1, 1}

// Parse reads a TIFF structure. A leading "Exif\0\0" (as in JPEG APP1) is
// skipped.
func Parse(b []byte) (*Data, error) {
	if len(b) >= 6 && string(b[:6]) == "Exif\x00\x00" {
		b = b[6:]
	}
	if len(b) < 8 {
		return nil, ErrFormat
	}
	var bo binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return nil, ErrFormat
	}
	if bo.Uint16(b[2:]) != 42 {
		return nil, ErrFormat
	}
	p := &parser{b: b, bo: bo, seen: map[uint32]bool{}}
	d := &Data{}
	next := bo.Uint32(b[4:])
	p.ifd(d, next, IFD0, true)
	if len(d.Tags) == 0 && p.err != nil {
		return nil, p.err
	}
	return d, nil
}

type parser struct {
	b       []byte
	bo      binary.ByteOrder
	seen    map[uint32]bool
	err     error
	total   uint64 // bytes held by decoded values so far
	entries int    // directory entries looked at so far
}

func (p *parser) ifd(d *Data, off uint32, which IFD, followNext bool) {
	for off != 0 {
		if p.seen[off] || uint64(off)+2 > uint64(len(p.b)) {
			if !p.seen[off] {
				p.err = ErrFormat
			}
			return
		}
		p.seen[off] = true
		n := int(p.bo.Uint16(p.b[off:]))
		base := int(off) + 2
		if base+12*n+4 > len(p.b) {
			p.err = ErrFormat
			n = (len(p.b) - base) / 12
		}
		for i := 0; i < n; i++ {
			if len(d.Tags) >= maxTags || p.entries >= maxEntries {
				return
			}
			p.entries++
			e := p.b[base+12*i:]
			t := Tag{IFD: which, ID: p.bo.Uint16(e), Type: p.bo.Uint16(e[2:]), Count: p.bo.Uint32(e[4:])}
			if int(t.Type) >= len(typeSize) || t.Type == 0 {
				continue
			}
			size := uint64(typeSize[t.Type]) * uint64(t.Count)
			held := size * heldSize[t.Type]
			if size > maxValue || p.total+held > maxTotal {
				continue
			}
			p.total += held
			var v []byte
			if size <= 4 {
				v = e[8 : 8+size]
			} else {
				vo := uint64(p.bo.Uint32(e[8:]))
				if vo+size > uint64(len(p.b)) {
					continue
				}
				v = p.b[vo : vo+size]
			}
			p.decode(&t, v)
			d.Tags = append(d.Tags, t)
			switch {
			case t.ID == TagExifIFD && which == IFD0 && len(t.Ints) > 0:
				p.ifd(d, uint32(t.Ints[0]), ExifIFD, false)
			case t.ID == TagGPSIFD && which == IFD0 && len(t.Ints) > 0:
				p.ifd(d, uint32(t.Ints[0]), GPSIFD, false)
			case t.ID == 0xA005 && which == ExifIFD && len(t.Ints) > 0:
				p.ifd(d, uint32(t.Ints[0]), InteropIFD, false)
			}
		}
		if !followNext || which != IFD0 {
			return
		}
		if base+12*n+4 > len(p.b) {
			return
		}
		off = p.bo.Uint32(p.b[base+12*n:])
		which = IFD1
	}
}

func (p *parser) decode(t *Tag, v []byte) {
	bo := p.bo
	n := int(t.Count)
	switch t.Type {
	case 1, 7: // BYTE, UNDEFINED
		if t.Type == 1 {
			t.Ints = make([]int64, 0, len(v))
			for _, c := range v {
				t.Ints = append(t.Ints, int64(c))
			}
		}
		t.Raw = v
	case 6: // SBYTE
		t.Ints = make([]int64, 0, len(v))
		for _, c := range v {
			t.Ints = append(t.Ints, int64(int8(c)))
		}
	case 2: // ASCII
		s := v
		for i, c := range s {
			if c == 0 {
				s = s[:i]
				break
			}
		}
		t.Str = string(s)
	case 3, 8:
		t.Ints = make([]int64, 0, n)
		for i := 0; i < n; i++ {
			x := bo.Uint16(v[2*i:])
			if t.Type == 3 {
				t.Ints = append(t.Ints, int64(x))
			} else {
				t.Ints = append(t.Ints, int64(int16(x)))
			}
		}
	case 4, 9:
		t.Ints = make([]int64, 0, n)
		for i := 0; i < n; i++ {
			x := bo.Uint32(v[4*i:])
			if t.Type == 4 {
				t.Ints = append(t.Ints, int64(x))
			} else {
				t.Ints = append(t.Ints, int64(int32(x)))
			}
		}
	case 5, 10:
		t.Rats = make([][2]int64, 0, n)
		for i := 0; i < n; i++ {
			a, b := bo.Uint32(v[8*i:]), bo.Uint32(v[8*i+4:])
			if t.Type == 5 {
				t.Rats = append(t.Rats, [2]int64{int64(a), int64(b)})
			} else {
				t.Rats = append(t.Rats, [2]int64{int64(int32(a)), int64(int32(b))})
			}
		}
	default:
		t.Raw = v
	}
}

// Orient returns img transformed for an EXIF orientation (1-8), so that it
// displays upright. Orientation 1, or an invalid value, returns img. A
// turned *image.Gray or *image.Gray16 keeps its type. The type of the
// result is not promised beyond that: later versions may keep more types.
func Orient(img image.Image, o int) image.Image {
	if o <= 1 || o > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.Rect(0, 0, w, h)
	if o >= 5 {
		out = image.Rect(0, 0, h, w)
	}
	// Each case fills dst, of out's size, from src's pixels of n bytes.
	var src, dst []byte
	var srcStride, dstStride, n int
	var res image.Image
	switch img := img.(type) {
	case *image.Gray:
		g := image.NewGray(out)
		if w > 0 && h > 0 {
			src = img.Pix[img.PixOffset(b.Min.X, b.Min.Y):]
		}
		srcStride, dst, dstStride, n, res = img.Stride, g.Pix, g.Stride, 1, g
	case *image.Gray16:
		g := image.NewGray16(out)
		if w > 0 && h > 0 {
			src = img.Pix[img.PixOffset(b.Min.X, b.Min.Y):]
		}
		srcStride, dst, dstStride, n, res = img.Stride, g.Pix, g.Stride, 2, g
	default:
		c := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(c, c.Rect, img, b.Min, draw.Src)
		d := image.NewNRGBA(out)
		src, srcStride, dst, dstStride, n, res = c.Pix, c.Stride, d.Pix, d.Stride, 4, d
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch o {
			case 2: // mirror horizontal
				dx, dy = w-1-x, y
			case 3: // rotate 180
				dx, dy = w-1-x, h-1-y
			case 4: // mirror vertical
				dx, dy = x, h-1-y
			case 5: // transpose
				dx, dy = y, x
			case 6: // rotate 90 clockwise
				dx, dy = h-1-y, x
			case 7: // transverse
				dx, dy = h-1-y, w-1-x
			case 8: // rotate 90 counter-clockwise
				dx, dy = y, w-1-x
			}
			si, di := y*srcStride+x*n, dy*dstStride+dx*n
			copy(dst[di:di+n], src[si:si+n])
		}
	}
	return res
}
