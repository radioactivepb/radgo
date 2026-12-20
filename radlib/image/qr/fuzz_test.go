package qr

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func FuzzEncode(f *testing.F) {
	f.Add([]byte("HELLO 123 hello"), uint8(1), uint8(0))
	f.Add([]byte("0123456789"), uint8(3), uint8(5))
	f.Fuzz(func(t *testing.T, data []byte, level, mask uint8) {
		e := Encoder{Level: Level(level % 4), Mask: int(mask % 9), ECI: mask&16 != 0}
		c, err := e.Encode(data)
		if err != nil {
			if err == ErrTooLong {
				return
			}
			t.Fatal(err)
		}
		r, err := DecodeGrid(c.Size, c.Black)
		if err != nil {
			t.Fatalf("decoding own symbol: %v", err)
		}
		if !bytes.Equal(r.Bytes, data) && len(data) > 0 {
			t.Fatalf("got %q want %q", r.Bytes, data)
		}
	})
}

func FuzzDecodeGrid(f *testing.F) {
	c, _ := Encode("fuzz", M)
	var b []byte
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if c.Black(x, y) {
				b = append(b, 1)
			} else {
				b = append(b, 0)
			}
		}
	}
	f.Add(b)
	f.Fuzz(func(t *testing.T, b []byte) {
		size := 21
		for (size+4)*(size+4) <= len(b) && size < 177 {
			size += 4
		}
		DecodeGrid(size, func(x, y int) bool {
			i := y*size + x
			return i < len(b) && b[i]&1 != 0
		})
	})
}

func FuzzDecode(f *testing.F) {
	c, _ := Encode("image fuzz", L)
	var buf bytes.Buffer
	png.Encode(&buf, c.Image(2))
	f.Add(buf.Bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil || img.Bounds().Dx()*img.Bounds().Dy() > 1<<20 {
			return
		}
		Decode(img)
		Decode(img.(interface {
			SubImage(image.Rectangle) image.Image
		}).SubImage(image.Rect(3, 3, 40, 40)))
	})
}
