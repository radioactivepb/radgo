package render

import (
	"context"
	"errors"
	"fmt"
	"math"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

var (
	// ErrOption is returned, wrapped with what is wrong, for an option that
	// can't be used, such as a sheet that the drawing doesn't have.
	ErrOption = errors.New("render: invalid option")
	// ErrTooLarge is returned, wrapped, by [Image] for a picture of more
	// than Options.MaxPixels pixels, or of more than 1<<24 on a side, and
	// then without a picture. [Draw], [Image] and [WriteSVG] also return it
	// for a drawing that takes too much work, along with what they drew.
	ErrTooLarge = errors.New("render: picture too large")
)

const (
	// DefaultMaxPixels is what Options.MaxPixels is when it is zero. A
	// picture takes 4 bytes a pixel, and about as much again while it is
	// drawn: about 512 MB for this many.
	DefaultMaxPixels = 1 << 26
	// DefaultDPI is what Options.DPI is when it is zero.
	DefaultDPI = 96
)

const (
	defaultSide = 1024          // the longer side of a picture of the model with no size
	mmPerInch   = 25.4          //
	maxCanvas   = 1 << 24       // the longest side of a View
	maxDashes   = 1 << 22       // in one drawing; dashed lines are solid after that
	styleCost   = 1 << 11       // what a text style counts against maxLetters, for its font has to be found
	rareCost    = 1 << 6        // what a letter counts where the drawing has more than the caches hold
	guard       = 1 << 14       // how far past the view coordinates may go, in device pixels
	far         = float64(1e60) // larger coordinates are taken for damage
)

// baseWork is how much work one drawing may take to paint, beside 16 for
// each pixel of the picture and what entityWork gives: a few seconds. See
// pen.work for what counts. A variable for the tests.
var baseWork int64 = 1 << 27

// What a curve of an arc counts as work, and measuring a curve for its dashes,
// as each takes the time of so many pixels of a line.
const (
	arcWork    = 4
	lengthWork = 12
)

// entityWork is the work that the entities may take for being there, as a
// program that has them in memory can expect time for each: 64 for one and 16
// more for each of its points.
func entityWork(es []drawing.Entity) float64 {
	n := 0
	for _, e := range es {
		switch e := e.(type) {
		case *drawing.Polyline:
			if e != nil {
				n += len(e.Vertices)
			}
		case *drawing.Spline:
			if e != nil {
				n += len(e.ControlPoints)
			}
		case *drawing.Hatch:
			if e != nil {
				for _, l := range e.Loops {
					n += len(l)
				}
			}
		}
	}
	return 64*float64(len(es)) + 16*float64(n)
}

// Options say what is drawn and how. Nil and the zero Options draw the whole
// model in its own colours on white, fitted to the canvas, with lineweights
// for 96 dots per inch. Lengths are in canvas units: the coordinates of the
// canvas under the transform it has when it is given to [Draw], so pixels
// for a plain [gfx.Surface] and for [Image].
type Options struct {
	// Sheet chooses what is drawn: 0 is the model, and n is the page
	// d.Layouts[n-1] with the window of the model it shows.
	Sheet int

	// Width and Height are the size of the picture. When one is zero it
	// follows from the other and the shape of what is drawn. When both are,
	// Draw takes the canvas's Size, and the other functions a size from
	// Scale if that is set, else the size of the paper at DPI for a sheet
	// and 1024 for the longer side of the model.
	Width, Height float64
	// Scale is canvas units per drawing unit. Zero fits what is drawn to
	// the picture.
	Scale float64
	// Margin is the blank border that fitting leaves on each side. Zero
	// means about a fiftieth of the shorter side around the model and
	// nothing around a sheet; a negative one is ErrOption.
	Margin float64
	// NoMargin leaves no border at all. Margin is then not used.
	NoMargin bool
	// MaxPixels is the size of the largest picture that [Image] makes.
	// Zero means DefaultMaxPixels, and a negative value no limit but
	// 1<<24 for each side. Lower it where Width and Height don't both come
	// from the program, as the drawing then says how large the picture is.
	MaxPixels int
	// View, when its Scale is not zero, is the part of the drawing to show,
	// instead of what Width, Height, Scale and Margin say. Get one from
	// [Fit], and move it with its methods.
	View View

	// Background is the colour of the paper; the zero Color means white.
	// Colour index 7 is drawn white on a dark background and black on a
	// light one.
	Background gfx.Color
	// Transparent leaves the background unpainted. Background still says
	// what index 7 has to stand out from.
	Transparent bool
	// Mono draws everything in the colour of index 7, as a black and white
	// plot does.
	Mono bool

	// DPI is how many canvas units an inch has, for lineweights in the
	// model, and for the size of a sheet that has none. Zero means
	// DefaultDPI. Lineweights on a sheet follow the scale of its paper.
	DPI float64
	// Hairlines draws every line MinWidth wide, whatever its lineweight.
	// Polylines with a width keep it.
	Hairlines bool
	// MinWidth is the width of the thinnest line. Zero means one pixel of
	// the canvas, and one unit in an SVG.
	MinWidth float64
	// LinetypeScale scales the dashes of all linetypes. Zero means 1. The
	// drawing model doesn't hold a file's own scale (LTSCALE).
	LinetypeScale float64

	// Plot leaves out the layers that are not plotted (Layer.NoPlot, and
	// Defpoints).
	Plot bool
	// Show, if not nil, alone decides which layers are drawn, with Off,
	// Frozen and Plot left to it. It is called for each layer that is
	// used, once or twice, in no particular order; a layer that the drawing's table
	// doesn't have comes with its Name only.
	Show func(drawing.Layer) bool

	// Fonts are the fonts for text. Nil means [SystemFonts].
	Fonts *Fonts
}

// View is the part of a drawing that a picture shows: Scale canvas units to
// one drawing unit, with the drawing's point Center in the middle of
// Width by Height canvas units. The drawing's y axis points up and the
// canvas's down. On a sheet the points are those of the model in its window.
// The zero View is none. The methods are pure and don't check for overflow.
type View struct {
	Width, Height float64
	Scale         float64
	Center        drawing.Point
}

// ToCanvas returns where p is on the canvas.
func (v View) ToCanvas(p drawing.Point) gfx.Point {
	return gfx.Point{X: (p.X-v.Center.X)*v.Scale + v.Width/2, Y: v.Height/2 - (p.Y-v.Center.Y)*v.Scale}
}

// ToDrawing returns the point of the drawing at p, for a click for example.
// Scale must not be zero.
func (v View) ToDrawing(p gfx.Point) drawing.Point {
	return drawing.Point{X: v.Center.X + (p.X-v.Width/2)/v.Scale, Y: v.Center.Y - (p.Y-v.Height/2)/v.Scale}
}

// Zoom returns v enlarged by factor, with the point of the drawing that is at
// p on the canvas kept there. The factor must be positive.
func (v View) Zoom(p gfx.Point, factor float64) View {
	at := v.ToDrawing(p)
	v.Center = at.Add(v.Center.Sub(at).Scale(1 / factor))
	v.Scale *= factor
	return v
}

// Pan returns v with the drawing moved by (dx, dy) canvas units.
func (v View) Pan(dx, dy float64) View {
	v.Center.X -= dx / v.Scale
	v.Center.Y += dy / v.Scale
	return v
}

func (v View) check() error {
	if !(v.Width > 0 && v.Width <= maxCanvas && v.Height > 0 && v.Height <= maxCanvas) {
		return fmt.Errorf("%w: a picture of %v by %v", ErrOption, v.Width, v.Height)
	}
	if !(v.Scale > 0) || bad(v.Scale) || bad(v.Center.X, v.Center.Y) {
		return fmt.Errorf("%w: a scale of %v around %v", ErrOption, v.Scale, v.Center)
	}
	return nil
}

// bad reports whether a number is NaN, infinite or absurdly large.
func bad(vs ...float64) bool {
	for _, v := range vs {
		if !(math.Abs(v) <= far) {
			return true
		}
	}
	return false
}

// options returns a copy of opt with the defaults filled in, except for the
// size and the view.
func options(d *drawing.Drawing, opt *Options) (Options, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	for _, f := range []struct {
		name string
		v    *float64
		zero float64
	}{
		{"Width", &o.Width, 0}, {"Height", &o.Height, 0}, {"Scale", &o.Scale, 0},
		{"DPI", &o.DPI, DefaultDPI}, {"MinWidth", &o.MinWidth, 0}, {"LinetypeScale", &o.LinetypeScale, 1},
	} {
		if bad(*f.v) || *f.v < 0 {
			return o, fmt.Errorf("%w: %s %v", ErrOption, f.name, *f.v)
		}
		if *f.v == 0 {
			*f.v = f.zero
		}
	}
	if bad(o.Margin) || o.Margin < 0 {
		return o, fmt.Errorf("%w: Margin %v", ErrOption, o.Margin)
	}
	if o.Background == (gfx.Color{}) {
		o.Background = gfx.RGB(255, 255, 255)
	}
	if o.Sheet < 0 || o.Sheet > len(d.Layouts) {
		return o, fmt.Errorf("%w: sheet %d of %d", ErrOption, o.Sheet, len(d.Layouts))
	}
	if o.Fonts == nil {
		o.Fonts = SystemFonts()
	}
	return o, nil
}

// rect is a rectangle in drawing or canvas units.
type rect struct{ min, max drawing.Point }

// none is the rectangle that holds nothing.
var none = rect{drawing.Point{X: math.Inf(1), Y: math.Inf(1)}, drawing.Point{X: math.Inf(-1), Y: math.Inf(-1)}}

func (r rect) empty() bool { return !(r.min.X <= r.max.X && r.min.Y <= r.max.Y) }

func (r *rect) add(p drawing.Point) {
	r.min.X, r.min.Y = min(r.min.X, p.X), min(r.min.Y, p.Y)
	r.max.X, r.max.Y = max(r.max.X, p.X), max(r.max.Y, p.Y)
}

func (r rect) meets(s rect) bool {
	return r.min.X <= s.max.X && s.min.X <= r.max.X && r.min.Y <= s.max.Y && s.min.Y <= r.max.Y
}

func (r rect) within(s rect) bool {
	return r.min.X >= s.min.X && r.max.X <= s.max.X && r.min.Y >= s.min.Y && r.max.Y <= s.max.Y
}

func (r rect) grow(d float64) rect {
	return rect{drawing.Point{X: r.min.X - d, Y: r.min.Y - d}, drawing.Point{X: r.max.X + d, Y: r.max.Y + d}}
}

func (r rect) size() (w, h float64) { return r.max.X - r.min.X, r.max.Y - r.min.Y }

// page is a sheet as the part of the model on its paper.
type page struct {
	window rect
	mm     float64 // the millimetres of paper that one unit of the model takes
}

// mmPerUnit returns the millimetres in a drawing unit.
func mmPerUnit(u drawing.Units) float64 {
	switch u {
	case drawing.Inches:
		return mmPerInch
	case drawing.Points:
		return mmPerInch / 72
	}
	return 1
}

// sheet returns the page of layout i. The window of the model fits the paper
// as large as it can, in the middle, as the files of cad/dxf and cad/dwg
// have it.
func sheet(d *drawing.Drawing, i int) (page, error) {
	l := d.Layouts[i]
	w, h := math.Abs(l.Max.X-l.Min.X), math.Abs(l.Max.Y-l.Min.Y)
	if bad(l.Width, l.Height, l.Min.X, l.Min.Y, l.Max.X, l.Max.Y) || !(l.Width > 0 && l.Height > 0 && w > 0 && h > 0) {
		return page{}, fmt.Errorf("%w: sheet %d has no usable paper or window size", ErrOption, i+1)
	}
	units := max(w/l.Width, h/l.Height) // of the model to one of the paper
	c := l.Min.Lerp(l.Max, 0.5)
	half := drawing.Point{X: l.Width * units / 2, Y: l.Height * units / 2}
	p := page{rect{c.Sub(half), c.Add(half)}, mmPerUnit(d.Units) / units}
	if bad(half.X, half.Y, p.mm) || !(half.X > 0 && half.Y > 0 && p.mm > 0) {
		return page{}, fmt.Errorf("%w: sheet %d has no usable paper or window size", ErrOption, i+1)
	}
	return p, nil
}

// fit works out the view for what is in r. pg is nil for the model.
func fit(o *Options, r rect, pg *page) (View, error) {
	if o.View.Scale != 0 {
		return o.View, o.View.check()
	}
	v := View{Width: o.Width, Height: o.Height, Scale: o.Scale}
	if r.empty() {
		r = rect{}
	}
	v.Center = r.min.Lerp(r.max, 0.5)
	w, h := r.size()
	// A drawing that is a point or a straight line has no shape of its own.
	if max(w, h) < 1e-40 {
		w, h = 1, 1
	}
	w, h = max(w, h*1e-6), max(h, w*1e-6)

	// The border as a length of the drawing, for the sides together: the
	// default one is a fiftieth of the shorter side with its border.
	pad, border := 0.0, 0.0
	switch {
	case o.NoMargin:
	case o.Margin > 0:
		border = 2 * o.Margin
	case pg == nil:
		pad = min(w, h) / 24
	}
	// inside returns the scale for a drawing of this length on a side.
	inside := func(side, long float64) float64 {
		return (side - min(border, 0.98*side)) / (long + pad)
	}
	s := o.Scale
	switch {
	case v.Width > 0 && v.Height > 0:
		if s == 0 {
			s = min(inside(v.Width, w), inside(v.Height, h))
		}
	case v.Width > 0:
		s = inside(v.Width, w)
		v.Height = min((h+pad)*s+border, 16*v.Width)
		s = min(s, inside(v.Height, h))
	case v.Height > 0:
		s = inside(v.Height, h)
		v.Width = min((w+pad)*s+border, 16*v.Height)
		s = min(s, inside(v.Width, w))
	default:
		if s == 0 && pg != nil {
			s = pg.mm * o.DPI / mmPerInch
		}
		if s == 0 {
			s = inside(defaultSide, max(w, h))
		}
		v.Width, v.Height = (w+pad)*s+border, (h+pad)*s+border
	}
	if v.Scale == 0 {
		v.Scale = s
	}
	// A picture has at least a pixel each way.
	v.Width, v.Height = max(v.Width, 1), max(v.Height, 1)
	return v, v.check()
}

// Bounds returns the corners of what is drawn of d with these options, in
// drawing units: all that is on visible layers, with text as large as it is
// drawn and polylines with their width but not their lineweight, or for a sheet the part of the model
// on its paper. min and max are both zero for a drawing with nothing to
// see. d.Min and d.Max are not looked at, as files often have them wrong.
//
// It goes through the whole drawing, so keep the result, or that of [Fit],
// when you draw more than once. The error is one of ctx or wraps
// [ErrOption].
func Bounds(ctx context.Context, d *drawing.Drawing, opt *Options) (min, max drawing.Point, err error) {
	o, err := options(d, opt)
	if err != nil {
		return min, max, err
	}
	r, _, err := extent(ctx, d, &o)
	if err != nil || r.empty() {
		return min, max, err
	}
	return r.min, r.max, nil
}

// extent returns the bounds of the sheet or the model.
func extent(ctx context.Context, d *drawing.Drawing, o *Options) (rect, *page, error) {
	if o.Sheet > 0 {
		pg, err := sheet(d, o.Sheet-1)
		return pg.window, &pg, err
	}
	r := none
	p := newPlotter(ctx, d, o)
	p.measure = &r
	p.scale, p.up, p.dev = 1, 1, 1
	err := p.all()
	return r, nil, err
}

// Fit returns the view that [Image] and [WriteSVG] take for these options,
// for a program that shows a drawing and lets its user move around in it:
// put the View into Options.View, changed by [View.Pan] and [View.Zoom].
// [Draw] takes the same, except that it has the size of its canvas where
// opt gives none. The errors are those of [Bounds].
func Fit(ctx context.Context, d *drawing.Drawing, opt *Options) (View, error) {
	o, err := options(d, opt)
	if err != nil {
		return View{}, err
	}
	v, _, err := plan(ctx, d, &o)
	return v, err
}

// plan returns the view and the page to draw.
func plan(ctx context.Context, d *drawing.Drawing, o *Options) (View, *page, error) {
	if o.View.Scale != 0 && o.Sheet == 0 {
		return o.View, nil, o.View.check() // no need to measure
	}
	r, pg, err := extent(ctx, d, o)
	if err != nil {
		return View{}, nil, err
	}
	v, err := fit(o, r, pg)
	return v, pg, err
}

// Draw draws d on c, in the rectangle from (0, 0) to (Width, Height) in the
// coordinates c has now, and leaves c's state as it was. Nothing outside the
// rectangle is painted, unless c is turned and its ClipRect takes the box
// around it, as that of a [gfx.Surface] does. With no size in opt it takes c's Size, which is
// right for a canvas whose transform is the identity: give Width and Height
// for any other.
//
// It paints with c's Fill, Stroke, FillRect and ClipRect, all in plain
// colours, so every [gfx.Canvas] will do. d is only read.
//
// Values that can't be drawn, such as NaN, are left out without an error, as
// are entities that are nil or of a type that cad/drawing doesn't have. The
// error is one of ctx, when it ended while drawing, which leaves the picture
// half done, or wraps [ErrOption] or [ErrTooLarge]. ErrTooLarge says that a
// limit cut something off: the drawing takes too much work to paint and is
// drawn only in part, or some of its long texts are grey bars. Either takes a
// drawing far beyond what CAD programs make; see the package's section on
// untrusted drawings.
func Draw(ctx context.Context, c gfx.Canvas, d *drawing.Drawing, opt *Options) error {
	o, err := options(d, opt)
	if err != nil {
		return err
	}
	if o.Width == 0 && o.Height == 0 {
		w, h := c.Size()
		if w <= 0 || h <= 0 {
			return nil
		}
		o.Width, o.Height = float64(w), float64(h)
	}
	v, pg, err := plan(ctx, d, &o)
	if err != nil {
		return err
	}
	m := c.Transform()
	dev := math.Sqrt(math.Abs(m.Det()))
	if !(dev > 0) || bad(dev) {
		return nil // nothing can be seen
	}
	return draw(ctx, c, d, &o, v, pg, dev)
}

// Image draws d into a new surface, which is an image.Image: image/png's
// Encode writes it. The size is rounded up to whole pixels. The errors are
// those of [Draw], and one that wraps [ErrTooLarge] for a picture of more
// than MaxPixels. Where [Draw] would give ErrTooLarge for the drawing, Image
// returns the picture, as far as it goes, along with the error.
func Image(ctx context.Context, d *drawing.Drawing, opt *Options) (*gfx.Surface, error) {
	o, err := options(d, opt)
	if err != nil {
		return nil, err
	}
	v, pg, err := plan(ctx, d, &o)
	if v.Width > maxCanvas || v.Height > maxCanvas {
		return nil, fmt.Errorf("%w: %v by %v pixels", ErrTooLarge, v.Width, v.Height)
	}
	if err != nil {
		return nil, err
	}
	// A size worked out from a scale can be a whole number but for rounding.
	w, h := math.Ceil(v.Width-1e-6), math.Ceil(v.Height-1e-6)
	limit := float64(o.MaxPixels)
	switch most := float64(math.MaxInt / 8); { // what a surface can have
	case limit == 0:
		limit = DefaultMaxPixels
	case limit < 0 || limit > most:
		limit = most
	}
	if w*h > limit {
		return nil, fmt.Errorf("%w: %v by %v pixels", ErrTooLarge, w, h)
	}
	s := gfx.NewSurface(int(max(w, 1)), int(max(h, 1)))
	if !o.Transparent {
		s.Clear(o.Background)
		o.Transparent = true // not to paint it again
	}
	err = draw(ctx, s, d, &o, v, pg, 1)
	if err != nil && !errors.Is(err, ErrTooLarge) {
		return nil, err
	}
	return s, err // with ErrTooLarge, the picture as far as it goes
}

// target is the part of gfx.Canvas that drawing needs.
type target interface {
	Save()
	Restore()
	ClipRect(gfx.Rect)
	FillRect(gfx.Rect, gfx.Paint)
	Fill(*gfx.Path, gfx.Paint)
	Stroke(*gfx.Path, gfx.StrokeStyle, gfx.Paint)
}

// draw draws the view v on c. dev is how many pixels, or steps too small to
// see, there are to a canvas unit.
func draw(ctx context.Context, c target, d *drawing.Drawing, o *Options, v View, pg *page, dev float64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.Save()
	defer c.Restore()
	all := gfx.Rect{W: v.Width, H: v.Height}
	c.ClipRect(all)
	if !o.Transparent {
		c.FillRect(all, o.Background)
	}
	p := newPlotter(ctx, d, o)
	p.scale, p.center = v.Scale, v.Center
	p.origin = drawing.Point{X: v.Width / 2, Y: v.Height / 2}
	p.view = rect{max: drawing.Point{X: v.Width, Y: v.Height}}
	p.dev, p.up = dev, -1
	p.minWidth = o.MinWidth
	if p.minWidth == 0 {
		p.minWidth = 1 / dev
		if _, ok := c.(*svgWriter); ok {
			p.minWidth = 1
		}
	}
	p.mm = o.DPI / mmPerInch
	if pg != nil {
		p.mm = v.Scale / pg.mm
		a, b := p.at(pg.window.min), p.at(pg.window.max)
		r := rect{drawing.Point{X: max(a.X, 0), Y: max(b.Y, 0)}, drawing.Point{X: min(b.X, v.Width), Y: min(a.Y, v.Height)}}
		if r.empty() {
			return nil // the paper is out of the view
		}
		if r != p.view {
			w, h := r.size()
			c.ClipRect(gfx.Rect{X: r.min.X, Y: r.min.Y, W: w, H: h})
		}
		p.view = r
	}
	p.pen.c = c
	p.pen.view = p.view
	if _, svg := c.(*svgWriter); svg { // not painted here, but written out
		p.pen.each = 8
	} else {
		p.pen.each, p.pen.dev = 1, dev
	}
	px := v.Width * v.Height
	if p.pen.dev > 0 {
		px *= dev * dev
	}
	work := float64(baseWork) + 16*px + entityWork(d.Entities)
	p.maxWork = int64(min(work, 1<<62))
	return p.all()
}
