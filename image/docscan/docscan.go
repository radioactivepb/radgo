package docscan

import (
	"errors"
	"fmt"
	"image"
	"math"
)

// DefaultMaxPixels is the largest input image Process accepts by default:
// 2²⁷ pixels (a 134-megapixel photo).
const DefaultMaxPixels = 1 << 27

// Errors returned by Process.
var (
	// ErrTooLarge is returned for images over Options.MaxPixels.
	ErrTooLarge = errors.New("docscan: image too large")
	// ErrEmpty is returned for images with no pixels.
	ErrEmpty = errors.New("docscan: empty image")
)

// Point is a position in pixels.
type Point struct{ X, Y float64 }

// Options adjusts Process. The zero value (or nil) gives the defaults.
type Options struct {
	// MaxPixels limits the input size. Zero means DefaultMaxPixels.
	MaxPixels int

	// Corners, when set, gives the sheet's corners in the input image
	// (top-left, top-right, bottom-right, bottom-left) instead of
	// detecting them.
	Corners *[4]Point

	// NoPage skips page detection: the whole image is the sheet.
	NoPage bool

	// Aspect is the sheet's width divided by its height (for example
	// 17.0/11 for a landscape tabloid print). Zero means estimate it
	// from the perspective.
	Aspect float64

	// NoDeskew keeps any small rotation left after perspective removal.
	NoDeskew bool

	// MaxSkew is the largest rotation, in degrees, that deskewing
	// corrects. Zero means 5.
	MaxSkew float64

	// Threshold is the brightness, as a fraction of the paper's
	// (0 to 1), below which a pixel is surely ink. Zero means choose it
	// with Otsu's method, kept within 0.45 to 0.85.
	Threshold float64

	// Despeckle removes ink specks of at most this many pixels. Zero
	// means 4; set NoDespeckle to keep every speck.
	Despeckle   int
	NoDespeckle bool
}

// Result is the cleaned-up document.
type Result struct {
	// Gray is the rectified, deskewed and flattened image: paper is
	// near 255.
	Gray *image.Gray
	// Ink is the thresholded image: 0 is ink, 255 is paper.
	Ink *image.Gray

	// PageFound reports whether a sheet edge was detected (or Corners
	// were given); when false the whole image was used.
	PageFound bool
	// Corners are the sheet's corners in the input image, clockwise from
	// top-left.
	Corners [4]Point
	// Aspect is the width-to-height ratio used for the output.
	Aspect float64
	// MeasuredAspect is the ratio estimated from the photo, before
	// Options.Aspect replaced it; zero if it could not be estimated.
	MeasuredAspect float64
	// Skew is the rotation removed by deskewing: the angle of the
	// drawing's horizontal lines before it, in radians, in image
	// coordinates (y down, so positive is clockwise on screen).
	Skew float64
	// Homography maps an output pixel (x, y, 1) to input pixel
	// coordinates (row-major 3x3, divide by the third component).
	Homography [9]float64
	// StrokeWidth is the typical width of ink lines, in output pixels.
	StrokeWidth float64
}

// ToInput maps an output position to the input image.
func (r *Result) ToInput(p Point) Point { return applyH(r.Homography, p) }

// Process cleans up a photo or scan of a document. It returns
// ErrTooLarge or ErrEmpty for unusable images.
func Process(img image.Image, opt *Options) (*Result, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	if o.MaxPixels <= 0 {
		o.MaxPixels = DefaultMaxPixels
	}
	if o.MaxSkew <= 0 {
		o.MaxSkew = 5
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, ErrEmpty
	}
	if int64(b.Dx())*int64(b.Dy()) > int64(o.MaxPixels) {
		return nil, fmt.Errorf("%w: %dx%d", ErrTooLarge, b.Dx(), b.Dy())
	}
	src := ToGray(img)
	w, h := src.Rect.Dx(), src.Rect.Dy()

	res := &Result{}
	var quad [4]Point
	switch {
	case o.Corners != nil:
		quad, res.PageFound = *o.Corners, true
	case !o.NoPage:
		quad, res.PageFound = FindPage(src)
	}
	if !res.PageFound {
		quad = [4]Point{{0, 0}, {float64(w), 0}, {float64(w), float64(h)}, {0, float64(h)}}
	}
	res.Corners = quad

	// Output size: keep about the source's pixel density.
	top, bottom := dist(quad[0], quad[1]), dist(quad[3], quad[2])
	left, right := dist(quad[0], quad[3]), dist(quad[1], quad[2])
	aspect := (top + bottom) / (left + right)
	if res.PageFound {
		if a := estimateAspect(quad, float64(w), float64(h)); a > 0 {
			res.MeasuredAspect = a
			aspect = a
		}
	} else {
		res.MeasuredAspect = aspect
	}
	if o.Aspect > 0 {
		aspect = o.Aspect
	}
	res.Aspect = aspect
	area := math.Max(top, bottom) * math.Max(left, right)
	outH := math.Sqrt(area / aspect)
	outW := outH * aspect
	ow, oh := max(1, int(math.Round(outW))), max(1, int(math.Round(outH)))

	H := homographyRectToQuad(float64(ow), float64(oh), quad)

	// Measure skew on a small warp, then warp once at full size with the
	// rotation folded in.
	if !o.NoDeskew {
		scale := math.Min(1, 1600/math.Max(float64(ow), float64(oh)))
		sw, sh := max(1, int(float64(ow)*scale)), max(1, int(float64(oh)*scale))
		Hs := mulH(H, scaleH(1/scale))
		small := warp(src, sw, sh, Hs)
		ink := binarize(flatten(small), o.Threshold, nil)
		res.Skew = measureSkew(ink, o.MaxSkew*math.Pi/180)
		if res.Skew != 0 {
			// Rotate about the centre of the output.
			cx, cy := float64(ow)/2, float64(oh)/2
			c, s := math.Cos(res.Skew), math.Sin(res.Skew)
			R := [9]float64{c, -s, cx - c*cx + s*cy, s, c, cy - s*cx - c*cy, 0, 0, 1}
			H = mulH(H, R)
		}
	}
	res.Homography = H
	g := warp(src, ow, oh, H)
	res.Gray = flatten(g)
	res.Ink = binarize(res.Gray, o.Threshold, &res.StrokeWidth)
	if !o.NoDespeckle {
		n := o.Despeckle
		if n <= 0 {
			n = 4
		}
		despeckle(res.Ink, n)
	}
	return res, nil
}

func dist(a, b Point) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }
