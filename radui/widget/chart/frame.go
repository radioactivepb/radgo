package chart

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/fonthook"
)

// Legend says where a chart's legend goes. A bar or line chart too short
// to keep its plot 40 pixels high with the legend, as when many entries
// wrap into rows in a narrow chart, leaves the legend out, also with
// LegendTop and LegendBottom.
type Legend uint8

// Legend values.
const (
	LegendAuto   Legend = iota // above the plot when there are 2 or more series, else none
	LegendNone                 // no legend
	LegendTop                  // above the plot
	LegendBottom               // below the plot
)

// Spacing of the frame, in logical pixels.
const (
	framePad    = 4  // around everything
	labelGap    = 6  // between tick labels and the plot
	labelSpaceX = 80 // aim: one x label per this much width
	labelSpaceY = 40 // aim: one y label per this much height
	legendSw    = 10 // legend swatch size
	legendGap   = 12 // between legend entries
	minPlotH    = 40 // a legend that leaves the plot less is dropped
	maxLayouts  = 512
)

// axisSpec is what the frame needs to know about one axis.
type axisSpec struct {
	axis   *Axis
	lo, hi float64  // data range; ignored for categories
	round  bool     // widen the range to whole steps
	cats   []string // a category axis when non-nil
}

// legendItem is one entry of the legend.
type legendItem struct {
	name  string
	color gfx.Color
}

// placedText is a laid-out label at its place.
type placedText struct {
	l    *text.Layout
	x, y float64
}

// axisLayout is one placed axis.
type axisLayout struct {
	spec   axisSpec
	t      ticks
	lo, hi float64      // range shown
	labels []placedText // tick or category labels that fit
	title  *placedText
	pos    []float64 // pixel position of each tick, for the grid
}

// frame lays out and paints what LineChart and BarChart share: the
// plot rectangle, the bottom and side axes with ticks, labels and
// titles, grid lines, and the legend. It keeps label layouts between
// paints.
type frame struct {
	lab     labeler
	hooked  bool // release is known to the widget (hook)
	layouts map[string]*text.Layout
	face    *text.Face

	size     widget.Size
	plot     gfx.Rect
	bottom   axisLayout
	side     axisLayout // drawn left, or right in a right-to-left layout
	legend   []placedText
	swatches []gfx.Rect
	swColors []gfx.Color
	rtl      bool
}

// hook has the frame's widget drop the frame's text when its theme
// changes and when it leaves its tree.
func (f *frame) hook(w widget.Widget) {
	if !f.hooked {
		f.hooked = true
		fonthook.OnRelease(w, f.release)
	}
}

// release drops all that holds a font. The next layout places it again;
// the plot and the ticks, which events read, stay.
func (f *frame) release() {
	f.layouts, f.face = nil, nil
	f.legend = nil
	f.side.labels, f.side.title = nil, nil
	f.bottom.labels, f.bottom.title = nil, nil
}

// layout lays text s out in the small type, from the cache.
func (f *frame) layout(s string) *text.Layout {
	if l, ok := f.layouts[s]; ok {
		return l
	}
	if len(f.layouts) >= maxLayouts {
		f.layouts = nil
	}
	if f.layouts == nil {
		f.layouts = map[string]*text.Layout{}
	}
	l := f.face.Layout(s, text.Options{})
	f.layouts[s] = l
	return l
}

// layoutMax lays s out cut to width w with an ellipsis.
func (f *frame) layoutMax(s string, w float64) *text.Layout {
	l := f.layout(s)
	if l.Width <= w {
		return l
	}
	return f.face.Layout(s, text.Options{MaxWidth: max(1, w), Truncate: true})
}

// prepare readies the frame for a widget: its theme's font and its
// Root's locale. Layouts are dropped when either changes.
func (f *frame) prepare(w widget.Widget) {
	f.hook(w)
	b := w.WidgetBase()
	face := b.Theme().Font(widget.TypeSmall)
	if face != f.face {
		f.face, f.layouts = face, nil
	}
	f.prepareLocale(w)
}

// prepareLocale sets the labeler to w's Root's locale (en-US without a
// Root), dropping layouts when it changes.
func (f *frame) prepareLocale(w widget.Widget) {
	b := w.WidgetBase()
	tag := "en-US"
	if r := b.Root(); r != nil {
		tag = r.Locale().String()
	}
	if tag != f.lab.tag {
		f.layouts = nil
	}
	f.lab.setLocale(tag)
	f.rtl = b.Direction() == widget.DirRTL
}

// lineHeight is the height of one line of label text.
func (f *frame) lineHeight() float64 { return f.layout("0").Height }

// place lays out a chart of size sz: legend, axes and plot.
func (f *frame) place(sz widget.Size, bottom, side axisSpec, items []legendItem, pos Legend) {
	f.size = sz
	lh := f.lineHeight()
	top, bot := float64(framePad), sz.H-framePad
	left, right := float64(framePad), sz.W-framePad

	// The legend.
	f.legend, f.swatches, f.swColors = f.legend[:0], f.swatches[:0], f.swColors[:0]
	if pos == LegendAuto {
		pos = LegendNone
		if len(items) >= 2 {
			pos = LegendTop
		}
	}
	if pos == LegendTop || pos == LegendBottom {
		h := f.placeLegend(items, left, right, lh)
		// The height the plot would have under the legend: many
		// entries in a narrow chart must not squeeze it away.
		room := bot - top - h - framePad - lh/2
		if a := side.axis; a != nil && a.Title != "" && !a.Hidden {
			room -= lh + labelGap/2
		}
		if a := bottom.axis; a != nil && a.Title != "" && !a.Hidden {
			room -= lh + labelGap/2
		}
		if a := bottom.axis; a == nil || !a.Hidden {
			room -= lh + labelGap
		}
		if room < minPlotH {
			f.legend, f.swatches, f.swColors = f.legend[:0], f.swatches[:0], f.swColors[:0]
		} else if pos == LegendTop {
			f.shiftLegend(top)
			top += h + framePad
		} else {
			f.shiftLegend(bot - h)
			bot -= h + framePad
		}
	}
	// The side axis title goes above the plot, on the axis's side.
	f.side, f.bottom = axisLayout{spec: side}, axisLayout{spec: bottom}
	if a := side.axis; a != nil && a.Title != "" && !a.Hidden {
		l := f.layoutMax(a.Title, right-left)
		x := left
		if f.rtl {
			x = right - l.Width
		}
		f.side.title = &placedText{l, x, top}
		top += l.Height + labelGap/2
	}
	if a := bottom.axis; a != nil && a.Title != "" && !a.Hidden {
		l := f.layoutMax(a.Title, right-left)
		f.bottom.title = &placedText{l, 0, bot - l.Height} // x set below
		bot -= l.Height + labelGap/2
	}
	if a := bottom.axis; a == nil || !a.Hidden {
		bot -= lh + labelGap
	}
	// Half a label above the top tick and below the bottom one.
	top += lh / 2
	plotH := max(1, bot-top)

	// Side axis: ticks for the plot's height, then the labels' width.
	sideW := 0.0
	f.side.place(f, plotH, labelSpaceY, true)
	if a := side.axis; a == nil || !a.Hidden {
		maxW := (right - left) / 3
		for i := range f.side.labels {
			l := f.side.labels[i].l
			if l.Width > maxW {
				// Too narrow to read anything of a label: the
				// plot takes the room of all of them.
				if maxW < 1.5*lh {
					f.side.labels = f.side.labels[:0]
					sideW = 0
					break
				}
				f.side.labels[i].l = f.face.Layout(l.Text, text.Options{MaxWidth: maxW, Truncate: true})
			}
			sideW = max(sideW, f.side.labels[i].l.Width)
		}
		if len(f.side.labels) > 0 {
			sideW += labelGap
		}
	}
	if f.rtl {
		right -= sideW
	} else {
		left += sideW
	}
	// Room for half of the last bottom label past the plot's ends.
	if bottom.cats == nil && (bottom.axis == nil || !bottom.axis.Hidden) {
		right -= lh
		if f.rtl {
			left += lh
		}
	}
	f.plot = gfx.Rect{X: left, Y: top, W: max(1, right-left), H: plotH}
	f.bottom.place(f, f.plot.W, labelSpaceX, false)
	f.finish()
}

// placeLegend lays the legend entries out in rows from y 0 and returns
// the height taken.
func (f *frame) placeLegend(items []legendItem, left, right, lh float64) float64 {
	x, y := left, 0.0
	for _, it := range items {
		l := f.layoutMax(it.name, max(20, right-left-legendSw-4))
		w := legendSw + 4 + l.Width
		if x > left && x+w > right {
			x, y = left, y+lh+2
		}
		sx, tx := x, x+legendSw+4
		if f.rtl {
			sx, tx = right-(x-left)-legendSw, right-(x-left)-legendSw-4-l.Width
		}
		f.swatches = append(f.swatches, gfx.Rect{X: sx, Y: y + (lh-legendSw)/2, W: legendSw, H: legendSw})
		f.swColors = append(f.swColors, it.color)
		f.legend = append(f.legend, placedText{l, tx, y})
		x += w + legendGap
	}
	if len(items) == 0 {
		return 0
	}
	return y + lh
}

func (f *frame) shiftLegend(dy float64) {
	for i := range f.legend {
		f.legend[i].y += dy
		f.swatches[i].Y += dy
	}
}

// place computes the axis's ticks and labels for a plot length of
// length pixels, one label per space pixels. vertical is the side
// axis, whose values grow upwards.
func (al *axisLayout) place(f *frame, length, space float64, vertical bool) {
	s := al.spec
	if s.cats != nil {
		al.placeCats(f, length, vertical)
		return
	}
	a := s.axis
	if a == nil {
		a = &Axis{}
		al.spec.axis = a
	}
	n := int(length/space) + 1
	lo, hi, round := s.lo, s.hi, s.round
	if flo, fhi, ok := a.fixedRange(); ok {
		lo, hi, round = flo, fhi, false
	}
	if a.Time {
		al.t = timeTicks(lo, hi, n, round, a.location())
	} else {
		al.t = numTicks(lo, hi, n, round)
	}
	al.lo, al.hi = al.t.lo, al.t.hi
	al.pos = al.pos[:0]
	for _, v := range al.t.vals {
		al.pos = append(al.pos, al.frac(v)*length)
	}
	al.labels = al.labels[:0]
	if a.Hidden {
		return
	}
	for _, v := range al.t.vals {
		al.labels = append(al.labels, placedText{l: f.layout(f.lab.label(a, &al.t, v))})
	}
}

// frac is where v falls on the axis: 0 at lo, 1 at hi.
func (al *axisLayout) frac(v float64) float64 {
	d := al.hi/2 - al.lo/2
	if !(d > 0) {
		return 0.5
	}
	return (v/2 - al.lo/2) / d
}

// placeCats places category labels: every k-th one, k as small as
// keeps them apart, each cut to its share of the length.
func (al *axisLayout) placeCats(f *frame, length float64, vertical bool) {
	n := len(al.spec.cats)
	al.lo, al.hi = 0, float64(n)
	al.labels, al.pos = al.labels[:0], al.pos[:0]
	if n == 0 || al.spec.axis != nil && al.spec.axis.Hidden {
		return
	}
	band := length / float64(n)
	need := f.lineHeight() + 2
	if !vertical {
		widest := 0.0
		for _, c := range al.spec.cats {
			widest = max(widest, f.layout(c).Width)
		}
		need = min(widest, 120) + labelGap
	}
	k := max(1, int(math.Ceil(need/max(band, 1e-9))))
	for i := 0; i < n; i += k {
		room := band*float64(k) - labelGap
		var l *text.Layout
		if vertical {
			l = f.layoutMax(al.spec.cats[i], 1e9) // cut to the side width later
		} else {
			l = f.layoutMax(al.spec.cats[i], max(8, room))
		}
		al.labels = append(al.labels, placedText{l: l})
		al.pos = append(al.pos, (float64(i)+0.5)*band)
	}
}

// finish puts labels and titles at their places, dropping bottom
// labels that would overlap.
func (f *frame) finish() {
	p := f.plot
	// Side labels, centred on their ticks (category labels on their
	// bands), right-aligned to the plot (left-aligned in RTL).
	isCats := f.side.spec.cats != nil
	kept := f.side.labels[:0]
	lastY := math.Inf(1)
	for i, pl := range f.side.labels {
		var y float64
		if isCats {
			y = p.Y + f.side.pos[i] - pl.l.Height/2
		} else {
			y = p.Y + p.H - f.side.pos[i] - pl.l.Height/2
		}
		if !isCats && y+pl.l.Height > lastY { // would overlap the one below
			continue
		}
		x := p.X - labelGap - pl.l.Width
		if f.rtl {
			x = p.X + p.W + labelGap
		}
		pl.x, pl.y = x, y
		kept = append(kept, pl)
		lastY = y
	}
	f.side.labels = kept
	// Bottom labels, centred under their ticks, kept inside the
	// widget, and dropped where they would meet the one before.
	isCats = f.bottom.spec.cats != nil
	kept = f.bottom.labels[:0]
	lastR := math.Inf(-1)
	for i, pl := range f.bottom.labels {
		cx := p.X + f.bottom.pos[i]
		x := max(0, min(cx-pl.l.Width/2, f.size.W-pl.l.Width))
		if x < lastR+labelGap || pl.l.Width > f.size.W {
			continue
		}
		pl.x, pl.y = x, p.Y+p.H+labelGap
		kept = append(kept, pl)
		lastR = x + pl.l.Width
	}
	f.bottom.labels = kept
	if t := f.bottom.title; t != nil {
		t.x = p.X + (p.W-t.l.Width)/2
	}
}

// hairline returns v moved to the middle of a device pixel, and the
// width of one device pixel in logical pixels (at least 1/scale).
func hairline(v, scale float64) (float64, float64) {
	if scale <= 0 {
		scale = 1
	}
	w := math.Max(1, math.Round(scale)) / scale
	return (math.Floor(v*scale) + 0.5) / scale, w
}

// paintBack paints the grid lines under the data.
func (f *frame) paintBack(p *widget.Painter) {
	th := p.Theme
	grid := th.Border
	pr := f.plot
	if a := f.side.spec.axis; f.side.spec.cats == nil && (a == nil || !a.NoGrid) {
		for _, y := range f.side.pos {
			yy, w := hairline(pr.Y+pr.H-y, p.Scale)
			p.Line(pr.X, yy, pr.X+pr.W, yy, w, grid)
		}
	}
	if a := f.bottom.spec.axis; f.bottom.spec.cats == nil && (a == nil || !a.NoGrid) {
		for _, x := range f.bottom.pos {
			xx, w := hairline(pr.X+x, p.Scale)
			p.Line(xx, pr.Y, xx, pr.Y+pr.H, w, grid)
		}
	}
}

// paintFront paints the axis lines, labels, titles and legend over
// the data.
func (f *frame) paintFront(p *widget.Painter) {
	th := p.Theme
	pr := f.plot
	if a := f.bottom.spec.axis; a == nil || !a.Hidden {
		y, w := hairline(pr.Y+pr.H, p.Scale)
		p.Line(pr.X, y, pr.X+pr.W, y, w, th.BorderStrong)
	}
	for _, l := range f.side.labels {
		p.DrawLayout(l.l, l.x, l.y, th.TextMuted)
	}
	for _, l := range f.bottom.labels {
		p.DrawLayout(l.l, l.x, l.y, th.TextMuted)
	}
	for _, t := range []*placedText{f.side.title, f.bottom.title} {
		if t != nil {
			p.DrawLayout(t.l, t.x, t.y, th.Text)
		}
	}
	for i, l := range f.legend {
		p.FillRound(f.swatches[i], 2, f.swColors[i])
		p.DrawLayout(l.l, l.x, l.y, th.Text)
	}
}

// xAt maps bottom-axis value v to a widget x.
func (f *frame) xAt(v float64) float64 { return f.plot.X + f.bottom.frac(v)*f.plot.W }

// yAt maps side-axis value v to a widget y.
func (f *frame) yAt(v float64) float64 { return f.plot.Y + f.plot.H - f.side.frac(v)*f.plot.H }

// xValue maps widget x to a bottom-axis value.
func (f *frame) xValue(x float64) float64 {
	t := (x - f.plot.X) / max(f.plot.W, 1e-9)
	return f.bottom.lo + t*2*(f.bottom.hi/2-f.bottom.lo/2)
}
