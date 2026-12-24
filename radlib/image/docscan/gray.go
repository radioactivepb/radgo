package docscan

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"reflect"
	"runtime"
	"sync"
)

var errNilImage = errors.New("docscan: nil image")

// checkImage validates img as Process and ToGray need it: not nil (nor
// a nil pointer in the interface), not empty (ErrEmpty), at most limit
// pixels (ErrTooLarge, each side checked before multiplying), and a
// *image.Gray must hold every pixel its Rect and Stride promise. It
// returns img's bounds.
func checkImage(img image.Image, limit int) (image.Rectangle, error) {
	if img == nil {
		return image.Rectangle{}, errNilImage
	}
	if v := reflect.ValueOf(img); v.Kind() == reflect.Pointer && v.IsNil() {
		return image.Rectangle{}, errNilImage
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return b, ErrEmpty
	}
	if tooLarge(b, limit) {
		return b, fmt.Errorf("%w: %dx%d", ErrTooLarge, b.Dx(), b.Dy())
	}
	switch m := img.(type) {
	case *image.Gray:
		if !grayValid(m) {
			return b, errors.New("docscan: malformed *image.Gray (Pix shorter than Rect and Stride need)")
		}
	case *image.YCbCr:
		if !planeValid(len(m.Y), m.YStride, b.Dx(), b.Dy()) {
			return b, errors.New("docscan: malformed *image.YCbCr (Y shorter than Rect and YStride need)")
		}
	}
	return b, nil
}

// ToGray converts any image to 8-bit luma with origin (0, 0) and
// Stride equal to its width. A *image.Gray that already has that layout
// is returned as is (sharing its pixels); any other *image.Gray,
// including a SubImage, is copied row by row. A JPEG's *image.YCbCr
// gives its Y plane directly.
//
// Like Process, it returns an error for a nil image (or nil pointer)
// and a malformed *image.Gray, ErrEmpty for an image with no pixels,
// and ErrTooLarge for one over DefaultMaxPixels.
func ToGray(img image.Image) (*image.Gray, error) {
	if _, err := checkImage(img, DefaultMaxPixels); err != nil {
		return nil, err
	}
	return toGray(img), nil
}

// toGray is ToGray for an image checkImage accepted.
func toGray(img image.Image) *image.Gray {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return image.NewGray(image.Rectangle{})
	}
	switch m := img.(type) {
	case *image.Gray:
		if b.Min == (image.Point{}) && m.Stride == w && len(m.Pix) >= w*h {
			if len(m.Pix) == w*h {
				return m
			}
			// A SubImage keeps the parent's pixels past its end.
			return &image.Gray{Pix: m.Pix[: w*h : w*h], Stride: w, Rect: m.Rect}
		}
		g := image.NewGray(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			o := m.PixOffset(b.Min.X, b.Min.Y+y)
			copy(g.Pix[y*w:(y+1)*w], m.Pix[o:o+w])
		}
		return g
	case *image.YCbCr:
		g := image.NewGray(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			o := m.YOffset(b.Min.X, b.Min.Y+y)
			copy(g.Pix[y*w:(y+1)*w], m.Y[o:o+w])
		}
		return g
	}
	g := image.NewGray(image.Rect(0, 0, w, h))
	parallelRows(h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			for x := 0; x < w; x++ {
				r, gg, bb, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				// composite on white
				r += 0xffff - a
				gg += 0xffff - a
				bb += 0xffff - a
				l := (19595*r + 38470*gg + 7471*bb + 1<<15) >> 24
				g.Pix[y*w+x] = uint8(l)
			}
		}
	})
	return g
}

var _ color.Color = color.Gray{}

// grayValid reports whether g's Pix holds every pixel of g.Rect, so
// indexing it cannot go out of range.
func grayValid(g *image.Gray) bool {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	if w <= 0 || h <= 0 {
		return true
	}
	return planeValid(len(g.Pix), g.Stride, w, h)
}

// planeValid reports whether a plane of n bytes with the given stride
// holds w x h pixels: (h-1)*stride + w <= n, without overflow.
func planeValid(n, stride, w, h int) bool {
	if w <= 0 || h <= 0 {
		return true
	}
	return stride >= w && n >= w && h-1 <= (n-w)/stride
}

// tooLarge reports whether b has more than limit pixels, checking
// each side before multiplying so huge bounds cannot wrap around.
// limit must be positive; empty rectangles are never too large.
func tooLarge(b image.Rectangle, limit int) bool {
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return false
	}
	return w > limit || h > limit || h > limit/w
}

// parallelRows splits [0, n) into bands and runs f on each concurrently.
func parallelRows(n int, f func(y0, y1 int)) {
	k := runtime.GOMAXPROCS(0)
	if k > 16 {
		k = 16
	}
	if n < 64 || k == 1 {
		f(0, n)
		return
	}
	var wg sync.WaitGroup
	step := (n + k - 1) / k
	for y := 0; y < n; y += step {
		y1 := min(n, y+step)
		wg.Add(1)
		go func(a, b int) { defer wg.Done(); f(a, b) }(y, y1)
	}
	wg.Wait()
}

// downscale shrinks g by an integer factor with box averaging.
func downscale(g *image.Gray, f int) *image.Gray {
	if f <= 1 {
		return g
	}
	w, h := g.Rect.Dx(), g.Rect.Dy()
	nw, nh := max(1, w/f), max(1, h/f)
	out := image.NewGray(image.Rect(0, 0, nw, nh))
	parallelRows(nh, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			for x := 0; x < nw; x++ {
				sum, n := 0, 0
				for yy := y * f; yy < min(h, (y+1)*f); yy++ {
					row := g.Pix[yy*g.Stride:]
					for xx := x * f; xx < min(w, (x+1)*f); xx++ {
						sum += int(row[xx])
						n++
					}
				}
				out.Pix[y*nw+x] = uint8(sum / n)
			}
		}
	})
	return out
}
