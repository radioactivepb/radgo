package docscan

import (
	"encoding/binary"
	"image"
	"math"
	"testing"
)

const fuzzMaxPixels = 1 << 14

// fuzzImage builds a small gray image from data, as a SubImage with a
// non-zero origin and Stride > width when the flags ask for it.
func fuzzImage(data []byte) (*image.Gray, []byte) {
	if len(data) < 3 {
		return nil, nil
	}
	w, h, flags := 1+int(data[0])%96, 1+int(data[1])%96, data[2]
	data = data[3:]
	parent := image.NewGray(image.Rect(0, 0, w+int(flags&7), h+int(flags>>3&7)))
	for i := range parent.Pix {
		if len(data) > 0 {
			parent.Pix[i] = data[i%len(data)]
		}
	}
	r := image.Rect(int(flags&7), int(flags>>3&7), int(flags&7)+w, int(flags>>3&7)+h)
	return parent.SubImage(r).(*image.Gray), data
}

func FuzzProcess(f *testing.F) {
	f.Add([]byte{64, 64, 0, 230, 230, 20, 230})
	f.Add([]byte{95, 80, 0x2d, 60, 60, 230, 230, 230, 20, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	f.Add([]byte{1, 1, 0xc0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		img, rest := fuzzImage(data)
		if img == nil {
			return
		}
		o := &Options{MaxPixels: fuzzMaxPixels, NoPage: data[2]&0x40 != 0, NoDeskew: data[2]&0x80 != 0}
		f64 := func() float64 {
			if len(rest) < 8 {
				return 0
			}
			v := math.Float64frombits(binary.LittleEndian.Uint64(rest))
			rest = rest[8:]
			return v
		}
		o.Threshold, o.Aspect, o.MaxSkew = f64(), f64(), f64()
		if len(rest) >= 64 {
			var c [4]Point
			for i := range c {
				c[i] = Point{f64(), f64()}
			}
			o.Corners = &c
		}
		res, err := Process(img, o)
		if err != nil {
			return
		}
		for _, g := range []*image.Gray{res.Gray, res.Ink} {
			w, h := g.Rect.Dx(), g.Rect.Dy()
			if w < 1 || h < 1 || w*h > fuzzMaxPixels || len(g.Pix) != w*h {
				t.Fatalf("output %v with %d pixels", g.Rect, len(g.Pix))
			}
		}
	})
}

func FuzzFindPage(f *testing.F) {
	f.Add([]byte{64, 64, 0, 60, 230, 230, 230})
	f.Add([]byte{95, 95, 0x3f, 230, 60})
	f.Fuzz(func(t *testing.T, data []byte) {
		img, _ := fuzzImage(data)
		if img == nil {
			return
		}
		q, ok := FindPage(img)
		s, sheet := FindSheet(img)
		if ok && (!sheet || s.Corners != q) || sheet && !ok && s.Cut == [4]bool{} {
			t.Fatalf("FindPage %v %v, FindSheet %v %v", q, ok, s, sheet)
		}
		if !ok {
			q = s.Corners
		}
		for _, p := range q {
			if !finite(p.X) || !finite(p.Y) {
				t.Fatalf("NaN corner %v", q)
			}
		}
	})
}
