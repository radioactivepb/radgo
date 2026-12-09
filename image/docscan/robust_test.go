package docscan

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"strconv"
	"testing"
)

// embed copies g into a larger gray image at off and returns the
// parent and the SubImage that covers g exactly (Stride > width, and a
// non-zero Rect origin unless off is zero).
func embed(g *image.Gray, off image.Point) (*image.Gray, *image.Gray) {
	b := g.Bounds()
	parent := image.NewGray(image.Rect(0, 0, off.X+b.Dx()+37, off.Y+b.Dy()+23))
	for i := range parent.Pix {
		parent.Pix[i] = 7 // junk outside the SubImage
	}
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			parent.SetGray(off.X+x, off.Y+y, g.GrayAt(b.Min.X+x, b.Min.Y+y))
		}
	}
	sub := parent.SubImage(image.Rectangle{Min: off, Max: off.Add(b.Size())}).(*image.Gray)
	return parent, sub
}

func near(a, b Point) bool { return math.Abs(a.X-b.X) < 1e-6 && math.Abs(a.Y-b.Y) < 1e-6 }

func TestSubImage(t *testing.T) {
	want, err := Process(photo(), nil)
	if err != nil {
		t.Fatal(err)
	}
	wantQ, wantOK := FindPage(photo())
	if !wantOK {
		t.Fatal("FindPage found no page in the reference photo")
	}
	for _, off := range []image.Point{{0, 0}, {50, 40}} {
		_, sub := embed(photo(), off)
		if sub.Stride == sub.Rect.Dx() {
			t.Fatalf("test setup: SubImage stride %d equals width", sub.Stride)
		}
		d := Point{float64(off.X), float64(off.Y)}

		q, ok := FindPage(sub)
		if !ok {
			t.Fatalf("off %v: FindPage found no page", off)
		}
		for i := range q {
			if !near(q[i], Point{wantQ[i].X + d.X, wantQ[i].Y + d.Y}) {
				t.Errorf("off %v: FindPage corner %d = %v, want %v + offset", off, i, q[i], wantQ[i])
			}
		}

		res, err := Process(sub, nil)
		if err != nil {
			t.Fatalf("off %v: %v", off, err)
		}
		if !bytes.Equal(res.Ink.Pix, want.Ink.Pix) || res.Ink.Rect != want.Ink.Rect {
			t.Errorf("off %v: Ink differs from the same photo without a SubImage", off)
		}
		for i := range res.Corners {
			if !near(res.Corners[i], Point{want.Corners[i].X + d.X, want.Corners[i].Y + d.Y}) {
				t.Errorf("off %v: corner %d = %v, want %v + offset", off, i, res.Corners[i], want.Corners[i])
			}
		}
		// The homography lands in the SubImage's own coordinates.
		p := res.ToInput(Point{0, 0})
		wp := want.ToInput(Point{0, 0})
		if !near(p, Point{wp.X + d.X, wp.Y + d.Y}) {
			t.Errorf("off %v: ToInput(0,0) = %v, want %v + offset", off, p, wp)
		}

		// Given corners are read in the SubImage's coordinates too.
		c := res.Corners
		res2, err := Process(sub, &Options{Corners: &c, NoDeskew: true})
		if err != nil {
			t.Fatal(err)
		}
		ref, err := Process(photo(), &Options{Corners: &want.Corners, NoDeskew: true})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(res2.Ink.Pix, ref.Ink.Pix) {
			t.Errorf("off %v: Corners option not read in SubImage coordinates", off)
		}
	}
}

func TestToGraySubImage(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 5, 4))
	for i := range src.Pix {
		src.Pix[i] = uint8(i)
	}
	for _, r := range []image.Rectangle{image.Rect(0, 0, 3, 2), image.Rect(1, 1, 4, 4), image.Rect(0, 1, 5, 3)} {
		sub := src.SubImage(r).(*image.Gray)
		g, err := ToGray(sub)
		if err != nil {
			t.Fatal(err)
		}
		if g.Rect != image.Rect(0, 0, r.Dx(), r.Dy()) || g.Stride != r.Dx() || len(g.Pix) != r.Dx()*r.Dy() {
			t.Fatalf("%v: got Rect %v Stride %d len %d", r, g.Rect, g.Stride, len(g.Pix))
		}
		for y := 0; y < r.Dy(); y++ {
			for x := 0; x < r.Dx(); x++ {
				if g.GrayAt(x, y) != sub.GrayAt(r.Min.X+x, r.Min.Y+y) {
					t.Errorf("%v: pixel (%d,%d) wrong", r, x, y)
				}
			}
		}
	}
}

// hugeImage claims giant bounds without holding any pixels.
type hugeImage struct{ r image.Rectangle }

func (m hugeImage) ColorModel() color.Model { return color.GrayModel }
func (m hugeImage) Bounds() image.Rectangle { return m.r }
func (m hugeImage) At(x, y int) color.Color { return color.Gray{255} }

// hugeRects are bounds whose pixel count wraps int64 when the sides are
// multiplied (on 64-bit systems), or that have one side over the limit.
func hugeRects() []image.Rectangle {
	n := 1 << (strconv.IntSize / 2) // 2³² on 64-bit: n*n wraps to 0
	return []image.Rectangle{
		image.Rect(0, 0, n, n),
		image.Rect(-n, -n, n, n),
		image.Rect(0, 0, 1, math.MaxInt),
		image.Rect(0, 0, math.MaxInt, 1),
		image.Rect(0, 0, 1<<14, 1<<14),
	}
}

func TestHugeBounds(t *testing.T) {
	for _, r := range hugeRects() {
		if _, err := Process(hugeImage{r}, nil); !errors.Is(err, ErrTooLarge) {
			t.Errorf("Process %v: err = %v, want ErrTooLarge", r, err)
		}
		if _, ok := FindPage(&image.Gray{Rect: r}); ok {
			t.Errorf("FindPage %v: found a page in an image with no pixels", r)
		}
	}
	if !tooLarge(image.Rect(0, 0, 3, 3), 8) || tooLarge(image.Rect(0, 0, 2, 4), 8) || tooLarge(image.Rect(0, 0, 8, 1), 8) {
		t.Error("tooLarge wrong at the limit")
	}
}

func TestMalformedGray(t *testing.T) {
	g := &image.Gray{Rect: image.Rect(0, 0, 10, 10), Stride: 10, Pix: make([]uint8, 50)}
	if _, err := Process(g, nil); err == nil {
		t.Error("Process accepted a Gray with too few pixels")
	}
	if _, ok := FindPage(g); ok {
		t.Error("FindPage accepted a Gray with too few pixels")
	}
}

func TestNilImage(t *testing.T) {
	_, err := Process(nil, nil)
	if err == nil || err.Error()[:9] != "docscan: " {
		t.Errorf("Process(nil) = %v, want a docscan: error", err)
	}
	if _, ok := FindPage(nil); ok {
		t.Error("FindPage(nil) found a page")
	}
}

func TestOutputCapped(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 100, 100))
	for i := range img.Pix {
		img.Pix[i] = 230
	}
	const limit = 1 << 14
	cases := []struct {
		name string
		opt  Options
	}{
		{"huge corners", Options{Corners: &[4]Point{{0, 0}, {1e6, 0}, {1e6, 1e6}, {0, 1e6}}}},
		{"wide aspect", Options{NoPage: true, Aspect: 1e6}},
		{"tall aspect", Options{NoPage: true, Aspect: 1e-6}},
		{"input at limit", Options{NoPage: true}},
	}
	for _, c := range cases {
		c.opt.MaxPixels = limit
		res, err := Process(img, &c.opt)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for _, g := range []*image.Gray{res.Gray, res.Ink} {
			w, h := g.Rect.Dx(), g.Rect.Dy()
			if w < 1 || h < 1 || w*h > limit {
				t.Errorf("%s: output %dx%d, want 1..%d pixels", c.name, w, h, limit)
			}
		}
	}
	if _, err := Process(img, &Options{Corners: &[4]Point{{math.NaN(), 0}, {1, 0}, {1, 1}, {0, 1}}}); err == nil {
		t.Error("NaN corner accepted")
	}
	if _, err := Process(img, &Options{Corners: &[4]Point{{5, 5}, {5, 5}, {5, 5}, {5, 5}}}); err == nil {
		t.Error("degenerate corners accepted")
	}
}

// TestThresholdAsDocumented checks the ink test the docs describe: the
// default compares each pixel with the darkest pixel near it, so a faint
// line (40 levels below paper) is ink; Threshold sets one global cut.
func TestThresholdAsDocumented(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 200, 200))
	for i := range img.Pix {
		img.Pix[i] = 230
	}
	for y := 98; y < 102; y++ {
		for x := 20; x < 180; x++ {
			img.SetGray(x, y, color.Gray{190})
		}
	}
	inkAt := func(res *Result) bool { return res.Ink.GrayAt(100, 100).Y == 0 }
	paperAt := func(res *Result) bool { return res.Ink.GrayAt(100, 20).Y == 255 }

	res, err := Process(img, &Options{NoPage: true, NoDeskew: true})
	if err != nil {
		t.Fatal(err)
	}
	if !inkAt(res) || !paperAt(res) {
		t.Error("default: faint line not separated from paper")
	}
	// 190/230*255 = 211 after flattening: below 0.9*255, above 0.5*255.
	res, _ = Process(img, &Options{NoPage: true, NoDeskew: true, Threshold: 0.5})
	if inkAt(res) {
		t.Error("Threshold 0.5: faint line counted as ink")
	}
	res, _ = Process(img, &Options{NoPage: true, NoDeskew: true, Threshold: 0.9})
	if !inkAt(res) || !paperAt(res) {
		t.Error("Threshold 0.9: faint line not ink")
	}
}

func TestTypedNilImage(t *testing.T) {
	for _, img := range []image.Image{(*image.Gray)(nil), (*image.RGBA)(nil), (*image.YCbCr)(nil)} {
		if _, err := Process(img, nil); !errors.Is(err, errNilImage) {
			t.Errorf("Process(%T(nil)) = %v, want the nil-image error", img, err)
		}
		if g, err := ToGray(img); g != nil || !errors.Is(err, errNilImage) {
			t.Errorf("ToGray(%T(nil)) = %v, %v, want the nil-image error", img, g, err)
		}
	}
}

func TestToGrayChecks(t *testing.T) {
	if _, err := ToGray(nil); !errors.Is(err, errNilImage) {
		t.Errorf("ToGray(nil) = %v", err)
	}
	if _, err := ToGray(image.NewGray(image.Rect(0, 0, 0, 5))); !errors.Is(err, ErrEmpty) {
		t.Errorf("ToGray(empty) = %v, want ErrEmpty", err)
	}
	for _, r := range hugeRects() {
		if _, err := ToGray(hugeImage{r}); !errors.Is(err, ErrTooLarge) {
			t.Errorf("ToGray %v: err = %v, want ErrTooLarge", r, err)
		}
	}
	short := &image.Gray{Rect: image.Rect(0, 0, 10, 10), Stride: 10, Pix: make([]uint8, 50)}
	ycc := image.NewYCbCr(image.Rect(0, 0, 10, 10), image.YCbCrSubsampleRatio420)
	ycc.Y = ycc.Y[:50]
	for _, m := range []image.Image{short, ycc} {
		if _, err := ToGray(m); err == nil || err.Error()[:9] != "docscan: " {
			t.Errorf("ToGray(malformed %T) = %v, want a docscan: error", m, err)
		}
		if _, err := Process(m, nil); err == nil || err.Error()[:9] != "docscan: " {
			t.Errorf("Process(malformed %T) = %v, want a docscan: error", m, err)
		}
	}
}
