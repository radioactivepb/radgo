package pdf

import (
	"bytes"
	"image"
	"image/color"
	"io"
	"math"
	"strings"
	"testing"
)

type issue435Image struct {
	w, h  int
	model color.Model
}

func (m issue435Image) ColorModel() color.Model { return m.model }
func (m issue435Image) Bounds() image.Rectangle { return image.Rect(0, 0, m.w, m.h) }
func (issue435Image) At(x, y int) color.Color   { return color.NRGBA{} }

// Issue #435: Writer.Image sized its buffers with width*height*3 in int
// and no check. The product wraps for 2^31 samples or more on 32-bit
// platforms and for huge bounds everywhere, and make panicked where
// Image has an error to return.
func TestIssue435ImageTooLarge(t *testing.T) {
	sh := 31 // a variable, so that 1<<sh compiles on 32-bit platforms
	big := []image.Image{
		image.NewUniform(color.White),                     // 2e9 x 2e9
		issue435Image{1 << sh, 1 << sh, color.NRGBAModel}, // 3 * 2^62 wraps to a positive number on 64-bit
		issue435Image{math.MaxInt32, math.MaxInt32, color.NRGBAModel},
		issue435Image{1 << 20, 1 << 20, color.NRGBAModel}, // no overflow on 64-bit: over the sample limit
	}
	if math.MaxInt == math.MaxInt32 {
		big = []image.Image{
			image.NewUniform(color.White),
			issue435Image{27000, 27000, color.NRGBAModel}, // 3 * 27000^2 > 2^31
			issue435Image{37838, 37838, color.NRGBAModel}, // 3 * 37838^2 wraps to a small positive
			issue435Image{65536, 65536, color.NRGBAModel}, // width*height wraps to 0
		}
	}
	for _, img := range big {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%v: Writer.Image panicked: %v", img.Bounds(), r)
				}
			}()
			w := NewWriter(io.Discard, nil)
			m, err := w.Image(img)
			if err == nil || m != nil || !strings.Contains(err.Error(), "too large") {
				t.Errorf("%v: got %v, %v; want a too-large error", img.Bounds(), m, err)
			}
		}()
	}
}

func TestIssue435ImageSizeOK(t *testing.T) {
	for _, tc := range []struct {
		w, h, n int
		ok      bool
	}{
		{1, 1, 1, true},
		{4000, 3000, 3, true},
		{16384, 16384, 3, true}, // 805 million samples
		{maxImageSamples, 1, 1, true},
		{maxImageSamples, 1, 3, false},
		{maxImageSamples/3 + 1, 1, 3, false},
		{math.MaxInt, math.MaxInt, 3, false},
		{math.MaxInt, 2, 1, false},
	} {
		if got := imageSizeOK(tc.w, tc.h, tc.n); got != tc.ok {
			t.Errorf("imageSizeOK(%d, %d, %d) = %v", tc.w, tc.h, tc.n, got)
		}
	}
}

// An ordinary image is written as before.
func TestIssue435OrdinaryImageUnchanged(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, &WriterOptions{NoCompress: true})
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(i + 1)
	}
	m, err := w.Image(img)
	if err != nil || m == nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(buf.Bytes(), []byte{1, 2, 3, 5, 6, 7, 9, 10, 11}) {
		t.Error("the RGB samples are not in the output")
	}
}
