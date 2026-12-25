package chart

import (
	"math"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// Sparkline is a small line with no axes: the trend of one series, for
// table cells, status bars and tiles, with a dot on the newest point.
// Its natural size is 80 by 24 logical pixels. It is not focusable; to
// screen readers it is an image described by the series' name, its
// smallest and largest values shown, and its latest value.
//
// Use NewSparkline. Use it from the UI goroutine.
type Sparkline struct {
	widget.Base

	s      *Series
	cancel func() // the series watcher, while attached
	unhook func() // drops the unwatching at the window's close
	closed bool   // the window it is in has closed
	span   float64
	fixed  bool
	lo, hi float64
	area   bool
	color  gfx.Color

	dec  decimator
	path gfx.Path
	lab  labeler
}

// NewSparkline returns a sparkline of s, which may be nil.
func NewSparkline(s *Series) *Sparkline {
	l := &Sparkline{}
	l.SetSeries(s)
	return l
}

// SetSeries changes the series shown. Nil shows nothing.
func (l *Sparkline) SetSeries(s *Series) {
	l.unwatch()
	l.s = s
	if s != nil && l.Root() != nil && !l.closed {
		l.watch()
	}
	l.Invalidate()
}

// Series returns the series shown, or nil.
func (l *Sparkline) Series() *Series { return l.s }

// SetSpan shows only the newest x units of the series (seconds for
// times), as Axis.Span does. Zero, the default, shows all points.
func (l *Sparkline) SetSpan(x float64) { l.span = x; l.Invalidate() }

// SetRange fixes the y range to min to max. It is ignored while min >=
// max or either is not finite.
func (l *Sparkline) SetRange(min, max float64) {
	l.fixed, l.lo, l.hi = true, min, max
	l.Invalidate()
}

// SetAutoRange makes the y range that of the points shown, the
// default.
func (l *Sparkline) SetAutoRange() { l.fixed = false; l.Invalidate() }

// SetArea says whether to fill under the line with a fading colour.
func (l *Sparkline) SetArea(on bool) { l.area = on; l.Invalidate() }

// SetColor sets the line's colour. Zero, the default, means the
// theme's Accent.
func (l *Sparkline) SetColor(c gfx.Color) { l.color = c; l.Invalidate() }

// Attached starts watching the series (widget.Attacher).
func (l *Sparkline) Attached() {
	l.unhookClose()
	l.unwatch()
	l.closed = false
	if l.s != nil {
		l.watch()
	}
	// A closed window's widgets are not detached.
	l.unhook = l.Root().AfterClose(func() {
		l.closed = true
		l.unwatch()
	})
}

// Detached stops watching the series, so a series that outlives the
// sparkline does not keep it (widget.Detacher).
//
// Experimental: new in 0.3.
func (l *Sparkline) Detached() {
	l.unhookClose()
	l.unwatch()
}

func (l *Sparkline) unhookClose() {
	if l.unhook != nil {
		l.unhook()
		l.unhook = nil
	}
}

func (l *Sparkline) unwatch() {
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
}

func (l *Sparkline) watch() { l.cancel = l.s.watch(l.Invalidate) }

// Measure returns the natural size, 80 by 24, within c.
func (l *Sparkline) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: 80, H: 24})
}

// view returns the index range shown and the x and y ranges.
func (l *Sparkline) view() (i0, i1 int, x0, x1, y0, y1 float64, ok bool) {
	s := l.s
	if s == nil || s.Len() == 0 {
		return
	}
	x0, _ = s.At(0)
	x1, _ = s.At(s.Len() - 1)
	if l.span > 0 && finite(l.span) {
		x0 = x1 - l.span
	}
	i0, i1 = s.search(x0), s.Len()
	y0, y1, ok = s.yRange(i0, i1)
	if l.fixed && finite(l.lo) && finite(l.hi) && l.lo < l.hi {
		y0, y1, ok = l.lo, l.hi, true
	}
	if !ok {
		return
	}
	y0, y1 = spread(y0, y1)
	x0, x1 = spread(x0, x1)
	return
}

// spread widens a range lo to hi that has no width in halves (the
// scale divides by hi/2 - lo/2) around its centre: by 1, or by half the
// centre's size for large values, kept finite.
func spread(lo, hi float64) (float64, float64) {
	if hi/2-lo/2 > 0 {
		return lo, hi
	}
	c := lo/2 + hi/2
	d := max(1, math.Abs(c)/2)
	return max(c-d, -math.MaxFloat64), min(c+d, math.MaxFloat64)
}

// Paint draws the line, the area under it if set, and the dot.
func (l *Sparkline) Paint(p *widget.Painter) {
	i0, i1, x0, x1, y0, y1, ok := l.view()
	if !ok {
		return
	}
	th := p.Theme
	col := l.color
	if col == (gfx.Color{}) {
		col = th.Accent
	}
	sz := l.Size()
	const in = dotRadius / 2
	r := gfx.Rect{X: in, Y: in, W: max(1, sz.W-2*in), H: max(1, sz.H-2*in)}
	fx := func(x float64) float64 { return r.X + (x/2-x0/2)/(x1/2-x0/2)*r.W }
	fy := func(y float64) float64 { return r.Y + r.H - (y/2-y0/2)/(y1/2-y0/2)*r.H }
	runs := l.dec.runs(l.s, max(0, i0-1), i1, fx, fy, p.Scale)
	p.Save()
	p.Clip(l.Bounds())
	if l.area {
		base := min(max(fy(0), r.Y), r.Y+r.H)
		fill := gfx.LinearGradient{
			Start: gfx.Point{Y: r.Y}, End: gfx.Point{Y: r.Y + r.H},
			Stops: []gfx.Stop{{Offset: 0, Color: col.WithAlpha(90)}, {Offset: 1, Color: col.WithAlpha(12)}},
		}
		for _, run := range runs {
			if len(run) < 2 {
				continue
			}
			l.path.Reset()
			l.path.MoveTo(math.Max(run[0].X, r.X), base)
			for _, q := range run {
				l.path.LineTo(q.X, q.Y)
			}
			l.path.LineTo(run[len(run)-1].X, base).Close()
			p.Canvas.Fill(&l.path, fill)
		}
	}
	for _, run := range runs {
		p.Polyline(run, 1.5, col)
	}
	// The dot on the newest point with a finite y.
	for j := i1 - 1; j >= i0; j-- {
		if x, y := l.s.At(j); finite(y) {
			p.FillCircle(fx(x), fy(y), in, col)
			break
		}
	}
	p.Restore()
}

// Access describes the sparkline as an image (widget.Accessible):
// "CPU: 12 to 88, latest 45".
func (l *Sparkline) Access(ac *widget.AccessContext) {
	ac.Node.Role = a11y.RoleImage
	tag := "en-US"
	if r := l.Root(); r != nil {
		tag = r.Locale().String()
	}
	l.lab.setLocale(tag)
	if l.s == nil {
		return
	}
	i0, i1, _, _, _, _, _ := l.view()
	lo, hi, ok := l.s.yRange(i0, i1)
	if !ok {
		ac.Node.Description = l.s.Name() + ": no data"
		return
	}
	step := valueStep(lo, hi)
	v := func(y float64) string { return l.lab.value(nil, y, step, unitNone) }
	d := l.s.Name() + ": " + v(lo) + " to " + v(hi)
	for j := i1 - 1; j >= i0; j-- {
		if _, y := l.s.At(j); finite(y) {
			d += ", latest " + v(y)
			break
		}
	}
	ac.Node.Description = d
}
