package bmp

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"io"
)

// Encode writes m as a BMP file. An image whose pixels are all opaque is
// written as 24-bit BI_RGB with a BITMAPINFOHEADER, which every reader
// takes. Otherwise it is written as 32-bit BI_BITFIELDS with a
// BITMAPV5HEADER whose alpha mask is 0xff000000 and whose colour space is
// sRGB: the form Windows, browsers and this package read alpha from.
// Rows are written bottom-up, colours unpremultiplied.
//
// Readers that follow browser rules (this package included) show an
// image whose alpha is zero everywhere as opaque, so a wholly transparent
// image does not round-trip.
//
// Width and height must each be at most MaxDimension, else the error
// wraps ErrTooLarge. Encode buffers its output; it reads m once.
func Encode(w io.Writer, m image.Image) error {
	return encode(w, m, true)
}

// EncodeDIB writes m as a headerless DIB, the form the Windows clipboard
// holds: CF_DIB (BITMAPINFOHEADER, 24-bit) when m is opaque, CF_DIBV5
// (BITMAPV5HEADER, 32-bit with alpha) otherwise. The pixels are laid out
// as Encode lays them out; only the 14-byte file header is left out.
// DecodeDIB with DIBClipboard reads it back.
func EncodeDIB(w io.Writer, m image.Image) error {
	return encode(w, m, false)
}

func encode(w io.Writer, m image.Image, file bool) error {
	b := m.Bounds()
	wd, ht := b.Dx(), b.Dy()
	if wd <= 0 || ht <= 0 {
		return fmt.Errorf("bmp: cannot encode an empty %dx%d image", wd, ht)
	}
	if wd > MaxDimension || ht > MaxDimension {
		return fmt.Errorf("%w: %dx%d, over %d in a direction", ErrTooLarge, wd, ht, MaxDimension)
	}
	alpha := !opaque(m)
	bpp, hs := 24, 40
	if alpha {
		bpp, hs = 32, 124
	}
	stride := (wd*bpp + 31) / 32 * 4
	size := int64(stride) * int64(ht)
	off := int64(hs)
	if file {
		off += fileHeaderLen
	}
	if off+size > 1<<32-1 {
		return fmt.Errorf("%w: %d bytes of pixel data", ErrTooLarge, size)
	}

	bw := bufio.NewWriterSize(w, max(4096, stride))
	var hdr [fileHeaderLen + 124]byte
	p := hdr[:0]
	if file {
		p = append(p, 'B', 'M')
		p = binary.LittleEndian.AppendUint32(p, uint32(off+size))
		p = binary.LittleEndian.AppendUint32(p, 0)
		p = binary.LittleEndian.AppendUint32(p, uint32(off))
	}
	p = binary.LittleEndian.AppendUint32(p, uint32(hs))
	p = binary.LittleEndian.AppendUint32(p, uint32(wd))
	p = binary.LittleEndian.AppendUint32(p, uint32(ht)) // bottom-up
	p = binary.LittleEndian.AppendUint16(p, 1)
	p = binary.LittleEndian.AppendUint16(p, uint16(bpp))
	if alpha {
		p = binary.LittleEndian.AppendUint32(p, 3) // BI_BITFIELDS
	} else {
		p = binary.LittleEndian.AppendUint32(p, 0) // BI_RGB
	}
	p = binary.LittleEndian.AppendUint32(p, uint32(size))
	p = binary.LittleEndian.AppendUint32(p, 2835) // 72 dpi
	p = binary.LittleEndian.AppendUint32(p, 2835)
	p = binary.LittleEndian.AppendUint32(p, 0)
	p = binary.LittleEndian.AppendUint32(p, 0)
	if alpha {
		for _, v := range []uint32{0x00ff0000, 0x0000ff00, 0x000000ff, 0xff000000, csSRGB} {
			p = binary.LittleEndian.AppendUint32(p, v)
		}
		p = append(p, make([]byte, 36+12)...)      // endpoints, gamma
		p = binary.LittleEndian.AppendUint32(p, 4) // LCS_GM_IMAGES
		p = append(p, make([]byte, 12)...)         // profile data, size, reserved
	}
	if _, err := bw.Write(p); err != nil {
		return err
	}

	row := make([]byte, stride)
	src, _ := m.(*image.NRGBA)
	for y := b.Max.Y - 1; y >= b.Min.Y; y-- {
		for x := 0; x < wd; x++ {
			var c color.NRGBA
			if src != nil {
				i := src.PixOffset(b.Min.X+x, y)
				c = color.NRGBA{src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3]}
			} else {
				c = color.NRGBAModel.Convert(m.At(b.Min.X+x, y)).(color.NRGBA)
			}
			if alpha {
				row[4*x], row[4*x+1], row[4*x+2], row[4*x+3] = c.B, c.G, c.R, c.A
			} else {
				row[3*x], row[3*x+1], row[3*x+2] = c.B, c.G, c.R
			}
		}
		if _, err := bw.Write(row); err != nil {
			return err
		}
	}
	return bw.Flush()
}

// opaque reports whether every pixel of m has full alpha.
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
