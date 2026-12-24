package docscan

import (
	"errors"
	"image"
	"math"
)

// DefaultMaxPixels is the largest input image Process accepts by default:
// 2²⁷ pixels (a 134-megapixel photo).
const DefaultMaxPixels = 1 << 27

// noLimitPixels is the size limit for a negative MaxPixels. It keeps the
// largest working buffers (an int a pixel) countable by an int. Page
// detection labels regions with int32 ids, but only on a copy downscaled
// to at most 800 pixels, so that is not the constraint.
const noLimitPixels = min(math.MaxInt32, math.MaxInt/4)

// DefaultFocalLength35mm is the 35 mm-equivalent focal length, in
// millimetres, assumed when Options.FocalLength35mm is zero: a typical
// phone's main camera.
const DefaultFocalLength35mm = 26

// Errors returned by Process and ToGray.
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
	// MaxPixels limits the input size and the output size (Result.Gray
	// and Result.Ink never have more pixels than this; a larger sheet is
	// scaled down). Zero means DefaultMaxPixels. A negative value means
	// no limit (beyond 2^31-1 pixels; 2^29-1 on 32-bit platforms), and
	// the output then keeps the sheet's own size, for trusted input only:
	// peak memory is several times the input's pixel count, and Corners
	// far outside the image can then ask for an output of any size up to
	// that cap.
	MaxPixels int

	// Corners, when set, gives the sheet's corners in the input image
	// (top-left, top-right, bottom-right, bottom-left) instead of
	// detecting them. For a sheet that runs out of the photo, FindSheet
	// gives an outline of what is visible.
	Corners *[4]Point

	// NoPage skips page detection: the whole image is the sheet.
	NoPage bool

	// Aspect is the sheet's width divided by its height (for example
	// 17.0/11 for a landscape tabloid print). Zero or negative means
	// estimate it from the perspective.
	Aspect float64

	// FocalLength35mm is the camera's 35 mm-equivalent focal length in
	// millimetres, as in EXIF FocalLengthIn35mmFilm. Estimating the
	// aspect needs the focal length; it is solved from the perspective
	// when the sheet is turned about both axes, but a sheet tilted
	// about one axis only (the usual photo from the edge of a desk)
	// cannot fix it, and this value is used instead. It assumes the
	// photo is not cropped. Zero or negative means DefaultFocalLength35mm.
	FocalLength35mm float64

	// NoDeskew keeps any small rotation left after perspective removal.
	NoDeskew bool

	// MaxSkew is the largest rotation, in degrees, that deskewing
	// corrects. Zero or negative means 5; values above 45 are treated as
	// 45.
	MaxSkew float64

	// Threshold, when above zero, is one global threshold for the
	// whole flattened image, as a fraction of white (0 to 1): pixels
	// darker than Threshold*255 are ink. Zero (or below) means the
	// default local test described in the package documentation, which
	// compares each pixel with the darkest pixel near it.
	Threshold float64

	// Despeckle removes ink specks of at most this many pixels. Zero
	// or negative means 4; set NoDespeckle to keep every speck.
	Despeckle   int
	NoDespeckle bool

	// Unbend also straightens folds and curl in the paper, which removing
	// the perspective, one plane for the whole sheet, leaves in. The
	// paper's edges and the long lines near horizontal and vertical show
	// how it bends. It is corrected only where the edges themselves are
	// seen to be bent, against a darker desk, and the lines agree, so that
	// what is drawn curved on flat paper stays so; Result.Unbent and
	// Result.LooksBent tell what came of it. Where nothing is corrected,
	// the images are the same as without Unbend. With NoPage, or when no
	// page is found, there are no edges to go by and nothing is corrected.
	// FocalLength35mm, or its default, places the camera over the sheet.
	Unbend bool
}

// Result is the cleaned-up document.
type Result struct {
	// Gray is the rectified, deskewed and flattened image: paper is
	// near 255.
	Gray *image.Gray
	// Ink is the thresholded image: 0 is ink, 255 is paper.
	Ink *image.Gray

	// PageFound reports whether a sheet edge was detected (or Corners
	// were given); when false the whole image was used. Sheets are found
	// as by FindPage: one that runs out of the photo may give false, see
	// FindSheet.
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
	// coordinates (row-major 3x3, divide by the third component). It
	// takes the sheet as one plane: where Unbent is set only ToInput
	// gives the true place.
	Homography [9]float64
	// StrokeWidth is the typical width of ink lines, in output pixels.
	// It is measured along rows and columns, so lines running at 45
	// degrees read about √2 times their perpendicular width.
	StrokeWidth float64

	// Unbent reports that Options.Unbend found the paper folded or curled
	// and straightened it: Gray, Ink and StrokeWidth are of the
	// straightened sheet. Long lines drawn slightly curved (by about a
	// millimetre on an 11x17 inch sheet) can have become straight too.
	Unbent bool
	// LooksBent reports that with Options.Unbend the paper looked folded or
	// curled, but could not be straightened for certain, so it was left as
	// it is. Unbent and LooksBent are never both set.
	LooksBent bool

	bend *bend // nil for none
}

// ToInput maps an output position to the input image. Where Unbent is set
// that takes in the straightening, which Homography does not. A Result that
// Process did not make has none, and ToInput then goes by Homography alone.
// Safe for concurrent use as long as nothing writes to r.
func (r *Result) ToInput(p Point) Point {
	if r.bend != nil {
		dx, dy := r.bend.shift(p)
		p = Point{p.X + dx, p.Y + dy}
	}
	return applyH(r.Homography, p)
}

// Process cleans up a photo or scan of a document. It returns
// ErrTooLarge or ErrEmpty for unusable images and an error for a nil
// image (including a nil pointer such as (*image.Gray)(nil)) or a
// malformed *image.Gray. Positions in Options.Corners and Result are in img's own
// coordinates (relative to the parent image for a SubImage).
func Process(img image.Image, opt *Options) (*Result, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	switch {
	case o.MaxPixels == 0:
		o.MaxPixels = DefaultMaxPixels
	case o.MaxPixels < 0:
		o.MaxPixels = noLimitPixels
	}
	if !(o.MaxSkew > 0) {
		o.MaxSkew = 5
	}
	o.MaxSkew = math.Min(o.MaxSkew, 45)
	b, err := checkImage(img, o.MaxPixels)
	if err != nil {
		return nil, err
	}
	src := toGray(img)
	w, h := src.Rect.Dx(), src.Rect.Dy()
	// Work in src coordinates (origin at the image's Bounds().Min) and
	// translate back at the end.
	org := Point{float64(b.Min.X), float64(b.Min.Y)}

	res := &Result{}
	var quad [4]Point
	switch {
	case o.Corners != nil:
		quad, res.PageFound = *o.Corners, true
		for i := range quad {
			if !finite(quad[i].X) || !finite(quad[i].Y) {
				return nil, errors.New("docscan: Corners must be finite")
			}
			quad[i] = Point{quad[i].X - org.X, quad[i].Y - org.Y}
		}
	case !o.NoPage:
		var s Sheet
		var whole, ok bool
		if s, whole, ok = findSheet(src); ok && whole {
			quad, res.PageFound = s.Corners, true
		}
	}
	if !res.PageFound {
		quad = [4]Point{{0, 0}, {float64(w), 0}, {float64(w), float64(h)}, {0, float64(h)}}
	}
	for i := range quad {
		res.Corners[i] = Point{quad[i].X + org.X, quad[i].Y + org.Y}
	}

	// Output size: keep about the source's pixel density.
	top, bottom := dist(quad[0], quad[1]), dist(quad[3], quad[2])
	left, right := dist(quad[0], quad[3]), dist(quad[1], quad[2])
	aspect := (top + bottom) / (left + right)
	f35 := o.FocalLength35mm
	if !(f35 > 0) || !finite(f35) {
		f35 = DefaultFocalLength35mm
	}
	focal := focalPixels(f35, float64(w), float64(h))
	if res.PageFound {
		if a := estimateAspect(quad, float64(w), float64(h), focal); a > 0 {
			res.MeasuredAspect = a
			aspect = a
		}
	} else {
		res.MeasuredAspect = aspect
	}
	if o.Aspect > 0 && finite(o.Aspect) {
		aspect = o.Aspect
	}
	if !(aspect > 0) || !finite(aspect) {
		return nil, errors.New("docscan: degenerate page corners")
	}
	res.Aspect = aspect
	area := math.Max(top, bottom) * math.Max(left, right)
	ow, oh := outputSize(area, aspect, o.MaxPixels)

	H := homographyRectToQuad(float64(ow), float64(oh), quad)

	var plane Result // the sheet before deskewing, where its sides are level
	var bent *bend
	if o.Unbend && res.PageFound {
		plane.clean(warp(src, ow, oh, H), &o)
		bent, res.LooksBent = unbend(src, quad, H, plane.Gray, plane.Ink, plane.StrokeWidth, focal)
		if bent != nil {
			res.Unbent, res.LooksBent = true, false
		}
		if bent != nil || !o.NoDeskew {
			plane.Gray, plane.Ink = nil, nil // not held while others are made
		}
	}

	// Measure skew on a small warp, then warp once at full size with the
	// rotation folded in.
	if !o.NoDeskew {
		scale := math.Min(1, 1600/math.Max(float64(ow), float64(oh)))
		sw, sh := max(1, int(float64(ow)*scale)), max(1, int(float64(oh)*scale))
		Hs := mulH(H, scaleH(1/scale))
		var small *image.Gray
		if bent != nil {
			small = bent.scaled(scale).warp(src, sw, sh, Hs)
		} else {
			small = warp(src, sw, sh, Hs)
		}
		ink := binarize(flatten(small), o.Threshold)
		res.Skew = measureSkew(ink, o.MaxSkew*math.Pi/180)
		if res.Skew != 0 {
			// Rotate about the centre of the output.
			cx, cy := float64(ow)/2, float64(oh)/2
			c, s := math.Cos(res.Skew), math.Sin(res.Skew)
			R := [9]float64{c, -s, cx - c*cx + s*cy, s, c, cy - s*cx - c*cy, 0, 0, 1}
			H = mulH(H, R)
			if bent != nil {
				bent = bent.turned(R)
			}
		}
	}
	// Output pixel -> src pixel -> input pixel.
	res.Homography = mulH([9]float64{1, 0, org.X, 0, 1, org.Y, 0, 0, 1}, H)
	switch {
	case bent != nil:
		res.bend = bent
		res.clean(bent.warp(src, ow, oh, H), &o)
	case plane.Gray != nil: // not turned
		res.Gray, res.Ink, res.StrokeWidth = plane.Gray, plane.Ink, plane.StrokeWidth
	default:
		res.clean(warp(src, ow, oh, H), &o)
	}
	return res, nil
}

// clean sets Gray, Ink and StrokeWidth from g, the sheet cut out of the
// photo and laid flat.
func (r *Result) clean(g *image.Gray, o *Options) {
	r.Gray = flatten(g)
	r.Ink = binarize(r.Gray, o.Threshold)
	if !o.NoDespeckle {
		n := o.Despeckle
		if n <= 0 {
			n = 4
		}
		despeckle(r.Ink, n)
	}
	r.StrokeWidth = strokeWidth(r.Ink)
}

// outputSize returns the output width and height for a sheet of the
// given area (in source pixels) and aspect ratio, keeping about the
// source's pixel density but never more than maxPixels pixels in all.
func outputSize(area, aspect float64, maxPixels int) (int, int) {
	if !(area > 0) || !finite(area) {
		area = 1
	}
	area = math.Min(area, float64(maxPixels))
	aspect = math.Min(math.Max(aspect, 1/float64(maxPixels)), float64(maxPixels))
	outH := math.Sqrt(area / aspect)
	outW := outH * aspect
	// A very wide or tall aspect can make one side round below 1; keep
	// each side within [1, maxPixels] and the product within maxPixels.
	outW = math.Min(math.Max(outW, 1), float64(maxPixels))
	outH = math.Min(math.Max(outH, 1), float64(maxPixels)/outW)
	ow, oh := max(1, int(outW)), max(1, int(outH))
	if int64(ow)*int64(oh) > int64(maxPixels) {
		oh = max(1, maxPixels/ow)
	}
	return ow, oh
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func dist(a, b Point) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }
