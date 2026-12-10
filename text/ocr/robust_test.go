package ocr

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// standInModel is a well-formed model with all-zero weights (every
// class equally likely). It is not a trained model: it only lets the
// tests drive the whole Builtin pipeline.
func standInModel(chars string) []byte {
	classes := len([]rune(chars)) + 1
	b := []byte("ROCR")
	b = binary.LittleEndian.AppendUint32(b, 1)
	b = binary.LittleEndian.AppendUint32(b, uint32(classes))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(chars)))
	b = append(b, chars...)
	n := 16*9 + 16 + 32*16*9 + 32 + 64*32*9 + 64 + 128*1024 + 128 + classes*128 + classes
	return append(b, make([]byte, 4*n)...)
}

func standInEngine(t testing.TB, o Options) *Builtin {
	n, err := loadNet(standInModel("ab"))
	if err != nil {
		t.Fatal(err)
	}
	return newBuiltin(o, n)
}

// textImage draws dark blocks shaped like a line of letters on paper.
func textImage(r image.Rectangle) *image.Gray {
	g := image.NewGray(r)
	for i := range g.Pix {
		g.Pix[i] = 235
	}
	x0, y0 := r.Min.X+10, r.Min.Y+10
	for c := 0; c < 6; c++ {
		for y := 0; y < 20; y++ {
			for x := 0; x < 10; x++ {
				if x < 3 || y < 3 || y >= 17 {
					g.SetGray(x0+c*16+x, y0+y, color.Gray{20})
				}
			}
		}
	}
	return g
}

func TestRecognizeSubImage(t *testing.T) {
	e := standInEngine(t, Options{MinConfidence: 0.01})
	want, err := e.Recognize(context.Background(), textImage(image.Rect(0, 0, 130, 40)))
	if err != nil {
		t.Fatal(err)
	}
	if len(want) == 0 {
		t.Fatal("stand-in engine found no lines in the reference image")
	}
	// The same picture inside a larger image, read through a SubImage
	// with a non-zero origin and Stride > width.
	off := image.Pt(33, 21)
	parent := textImage(image.Rect(0, 0, 250, 120))
	for i := range parent.Pix {
		parent.Pix[i] = 235
	}
	ref := textImage(image.Rect(0, 0, 130, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 130; x++ {
			parent.SetGray(off.X+x, off.Y+y, ref.GrayAt(x, y))
		}
	}
	sub := parent.SubImage(image.Rectangle{Min: off, Max: off.Add(image.Pt(130, 40))}).(*image.Gray)
	got, err := e.Recognize(context.Background(), sub)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("%d lines through the SubImage, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Bounds != want[i].Bounds.Add(off) || got[i].Text() != want[i].Text() {
			t.Errorf("line %d: %v %q, want %v %q", i, got[i].Bounds, got[i].Text(), want[i].Bounds.Add(off), want[i].Text())
		}
	}
	// A non-Gray image reads the same as the Gray one.
	rgba := image.NewRGBA(sub.Bounds())
	for y := sub.Rect.Min.Y; y < sub.Rect.Max.Y; y++ {
		for x := sub.Rect.Min.X; x < sub.Rect.Max.X; x++ {
			rgba.Set(x, y, sub.At(x, y))
		}
	}
	got2, err := e.Recognize(context.Background(), rgba)
	if err != nil || !reflect.DeepEqual(got2, got) {
		t.Errorf("RGBA copy read differently: %v", err)
	}
}

type hugeImage struct{ r image.Rectangle }

func (m hugeImage) ColorModel() color.Model { return color.GrayModel }
func (m hugeImage) Bounds() image.Rectangle { return m.r }
func (m hugeImage) At(x, y int) color.Color { return color.Gray{255} }

func TestHugeBounds(t *testing.T) {
	n := 1 << (strconv.IntSize / 2) // n*n wraps int64 to 0 on 64-bit
	e := standInEngine(t, Options{})
	for _, r := range []image.Rectangle{
		image.Rect(0, 0, n, n),
		image.Rect(-n, -n, n, n),
		image.Rect(0, 0, 1, math.MaxInt),
		image.Rect(0, 0, math.MaxInt, 1),
	} {
		if _, err := checkImage(hugeImage{r}, DefaultMaxPixels); !errors.Is(err, ErrTooLarge) {
			t.Errorf("checkImage %v: err = %v, want ErrTooLarge", r, err)
		}
		if _, err := e.Recognize(context.Background(), hugeImage{r}); !errors.Is(err, ErrTooLarge) {
			t.Errorf("Recognize %v: err = %v, want ErrTooLarge", r, err)
		}
	}
	if _, err := checkImage(hugeImage{image.Rect(0, 0, 3, 3)}, 8); !errors.Is(err, ErrTooLarge) {
		t.Error("3x3 over a limit of 8 accepted")
	}
	if _, err := checkImage(hugeImage{image.Rect(0, 0, 2, 4)}, 8); err != nil {
		t.Errorf("2x4 at a limit of 8: %v", err)
	}
}

func TestRecognizeNilAndMalformed(t *testing.T) {
	e := standInEngine(t, Options{})
	if _, err := e.Recognize(context.Background(), nil); err == nil || !strings.HasPrefix(err.Error(), "ocr: ") {
		t.Errorf("nil image: %v, want an ocr: error", err)
	}
	g := &image.Gray{Rect: image.Rect(0, 0, 10, 10), Stride: 10, Pix: make([]uint8, 50)}
	if _, err := e.Recognize(context.Background(), g); err == nil {
		t.Error("short Pix accepted")
	}
}

func TestLoadNetHugeCharsetLength(t *testing.T) {
	// A charset length near 2³² must not wrap the bounds check (it did
	// on 32-bit systems).
	b := []byte("ROCR\x01\x00\x00\x00\x02\x00\x00\x00\xf8\xff\xff\xffab")
	if _, err := loadNet(b); !errors.Is(err, ErrModel) {
		t.Errorf("err = %v, want ErrModel", err)
	}
	if _, err := loadNet(standInModel("ab")); err != nil {
		t.Errorf("stand-in model: %v", err)
	}
}

func TestRecognizeTypedNil(t *testing.T) {
	e := standInEngine(t, Options{})
	for _, img := range []image.Image{(*image.Gray)(nil), (*image.RGBA)(nil)} {
		if _, err := checkImage(img, DefaultMaxPixels); !errors.Is(err, errNilImage) {
			t.Errorf("checkImage(%T(nil)) = %v, want the nil-image error", img, err)
		}
		if _, err := e.Recognize(context.Background(), img); !errors.Is(err, errNilImage) {
			t.Errorf("Recognize(%T(nil)) = %v, want the nil-image error", img, err)
		}
	}
}
