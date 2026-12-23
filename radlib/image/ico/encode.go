package ico

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
)

// MaxEncodeSize is the largest width or height Encode writes: the
// directory stores 1 to 255, and 0 for 256.
const MaxEncodeSize = 256

// Encode writes images as an ICO file, one entry each, in the order
// given. An entry 256 pixels wide or high is stored as PNG (as Windows
// Vista and later write them); smaller ones as 32-bit BMP with alpha and
// an AND mask that is set where alpha is zero, which every reader takes.
// Each image must be 1 to MaxEncodeSize pixels in each direction, else
// the error wraps ErrTooLarge. Encode buffers each entry in memory.
func Encode(w io.Writer, images []image.Image) error {
	return encode(w, KindIcon, images, nil)
}

// EncodeCursor writes images as a CUR file, with hotSpots[i] the hot
// spot of images[i] in its pixels (top-left origin). It is Encode
// otherwise; len(hotSpots) must equal len(images).
func EncodeCursor(w io.Writer, images []image.Image, hotSpots []image.Point) error {
	if len(hotSpots) != len(images) {
		return fmt.Errorf("ico: %d hot spots for %d images", len(hotSpots), len(images))
	}
	return encode(w, KindCursor, images, hotSpots)
}

func encode(w io.Writer, kind Kind, images []image.Image, hot []image.Point) error {
	if len(images) == 0 {
		return errors.New("ico: no images to encode")
	}
	if len(images) > 0xffff {
		return fmt.Errorf("%w: %d images", ErrTooLarge, len(images))
	}
	entries := make([][]byte, len(images))
	for i, m := range images {
		b := m.Bounds()
		if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > MaxEncodeSize || b.Dy() > MaxEncodeSize {
			return fmt.Errorf("%w: image %d is %dx%d, sides must be 1 to %d", ErrTooLarge, i, b.Dx(), b.Dy(), MaxEncodeSize)
		}
		var buf bytes.Buffer
		if b.Dx() == 256 || b.Dy() == 256 {
			if err := png.Encode(&buf, m); err != nil {
				return err
			}
		} else {
			dibEntry(&buf, m)
		}
		entries[i] = buf.Bytes()
	}
	n := len(images)
	dir := make([]byte, 0, dirHeaderLen+dirEntryLen*n)
	dir = binary.LittleEndian.AppendUint16(dir, 0)
	dir = binary.LittleEndian.AppendUint16(dir, uint16(kind))
	dir = binary.LittleEndian.AppendUint16(dir, uint16(n))
	off := int64(dirHeaderLen + dirEntryLen*n)
	for i, m := range images {
		b := m.Bounds()
		dir = append(dir, uint8(b.Dx()), uint8(b.Dy()), 0, 0) // 256 wraps to 0
		if kind == KindCursor {
			dir = binary.LittleEndian.AppendUint16(dir, uint16(hot[i].X))
			dir = binary.LittleEndian.AppendUint16(dir, uint16(hot[i].Y))
		} else {
			dir = binary.LittleEndian.AppendUint16(dir, 1)  // planes
			dir = binary.LittleEndian.AppendUint16(dir, 32) // bit count
		}
		dir = binary.LittleEndian.AppendUint32(dir, uint32(len(entries[i])))
		dir = binary.LittleEndian.AppendUint32(dir, uint32(off))
		off += int64(len(entries[i]))
		if off > 1<<32-1 {
			return fmt.Errorf("%w: file over 4 GiB", ErrTooLarge)
		}
	}
	if _, err := w.Write(dir); err != nil {
		return err
	}
	for _, e := range entries {
		if _, err := w.Write(e); err != nil {
			return err
		}
	}
	return nil
}

// dibEntry writes m as an icon DIB: a BITMAPINFOHEADER with twice the
// height, 32-bit BGRA rows bottom-up, then the 1 bpp AND mask.
func dibEntry(buf *bytes.Buffer, m image.Image) {
	b := m.Bounds()
	wd, ht := b.Dx(), b.Dy()
	andStride := (wd + 31) / 32 * 4
	size := 4*wd*ht + andStride*ht
	h := make([]byte, 0, 40)
	h = binary.LittleEndian.AppendUint32(h, 40)
	h = binary.LittleEndian.AppendUint32(h, uint32(wd))
	h = binary.LittleEndian.AppendUint32(h, uint32(2*ht))
	h = binary.LittleEndian.AppendUint16(h, 1)
	h = binary.LittleEndian.AppendUint16(h, 32)
	h = binary.LittleEndian.AppendUint32(h, 0) // BI_RGB
	h = binary.LittleEndian.AppendUint32(h, uint32(size))
	h = append(h, make([]byte, 16)...)
	buf.Write(h)
	and := make([]byte, andStride*ht)
	row := make([]byte, 4*wd)
	for y := ht - 1; y >= 0; y-- {
		ay := ht - 1 - y
		for x := 0; x < wd; x++ {
			c := color.NRGBAModel.Convert(m.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			row[4*x], row[4*x+1], row[4*x+2], row[4*x+3] = c.B, c.G, c.R, c.A
			if c.A == 0 {
				and[ay*andStride+x/8] |= 0x80 >> (x % 8)
			}
		}
		buf.Write(row)
	}
	buf.Write(and)
}
