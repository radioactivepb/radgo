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
		o.Unbend = true
		unbent, err := Process(img, o)
		if err != nil {
			t.Fatalf("with Unbend: %v", err)
		}
		checkUnbent(t, res, unbent, fuzzMaxPixels)
	})
}

// checkUnbent checks what Process gives without and with Unbend.
func checkUnbent(t *testing.T, without, with *Result, maxPixels int) {
	for _, g := range []*image.Gray{without.Gray, without.Ink, with.Gray, with.Ink} {
		w, h := g.Rect.Dx(), g.Rect.Dy()
		if w < 1 || h < 1 || w*h > maxPixels || len(g.Pix) != w*h || g.Rect != without.Gray.Rect {
			t.Fatalf("output %v with %d pixels", g.Rect, len(g.Pix))
		}
	}
	if without.Unbent || without.LooksBent || with.Unbent && with.LooksBent {
		t.Fatalf("Unbent %v, LooksBent %v; without Unbend %v, %v", with.Unbent, with.LooksBent, without.Unbent, without.LooksBent)
	}
	if !with.Unbent {
		if !sameImages(without, with) {
			t.Fatal("not straightened, but other images")
		}
		return
	}
	for i := range with.bend.x {
		if !finite(with.bend.x[i]) || !finite(with.bend.y[i]) {
			t.Fatalf("moved by %v, %v", with.bend.x[i], with.bend.y[i])
		}
	}
}

// FuzzUnbend straightens a small sheet of level and upright lines whose
// corners, bends and spots come from data.
func FuzzUnbend(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 0, 40, 0})
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 0, 60, 1, 30, 30, 200, 90, 90, 0})
	f.Add([]byte{5, 250, 3, 0, 0, 7, 255, 1, 200, 0, 1, 2, 3})
	f.Add([]byte{128, 128, 127, 127, 128, 127, 0, 0, 90, 2})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 10 {
			return
		}
		const w, h = 360, 280
		g := image.NewGray(image.Rect(0, 0, w, h))
		high := float64(int8(data[8])) / 16 // pixels that the bend moves the long sides
		for y := range h {
			for x := range w {
				u, v := float64(x-30)/300, float64(y-30)/220
				bow := high * 4 * u * (1 - u)
				if data[9]&1 != 0 {
					bow = high * (1 - math.Abs(2*u-1))
				}
				k := 1 + bow/110 // the camera is over the middle
				u, v = 0.5+(u-0.5)/k, 0.5+(v-0.5)/k
				level := uint8(60)
				if u >= 0 && u < 1 && v >= 0 && v < 1 {
					level = 230
					if data[9]&2 == 0 && (math.Mod(v*220, 40) < 2 || math.Mod(u*300, 50) < 2) {
						level = 20
					}
				}
				g.Pix[y*w+x] = level
			}
		}
		for s := data[10:]; len(s) >= 3; s = s[3:] { // spots
			for y := int(s[1]); y < min(h, int(s[1])+5); y++ {
				for x := int(s[0]); x < min(w, int(s[0])+5); x++ {
					g.Pix[y*w+x] = s[2]
				}
			}
		}
		q := [4]Point{{30, 30}, {330, 30}, {330, 250}, {30, 250}}
		for i := range q {
			q[i].X += float64(int8(data[2*i]))
			q[i].Y += float64(int8(data[2*i+1]))
		}
		o := &Options{Corners: &q, MaxPixels: w * h, NoDeskew: data[9]&4 != 0}
		without, err := Process(g, o)
		if err != nil {
			return
		}
		o.Unbend = true
		with, err := Process(g, o)
		if err != nil {
			t.Fatalf("with Unbend: %v", err)
		}
		checkUnbent(t, without, with, o.MaxPixels)
		if with.Unbent && data[9]&2 != 0 && len(data) < 13 {
			t.Fatal("straightened an empty sheet")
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
		b, bright := FindBrightPage(img)
		if bright && !ok {
			t.Fatalf("FindBrightPage %v, FindPage none", b)
		}
		for _, p := range append(q[:], b[:]...) {
			if !finite(p.X) || !finite(p.Y) {
				t.Fatalf("NaN corner %v", q)
			}
		}
	})
}
