package chart

import (
	"math"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// BarSeries is one series of a BarChart: a value per category.
type BarSeries struct {
	// Name is shown in the legend and tooltips.
	Name string
	// Color is the bars' colour. Zero means the palette colour of the
	// series' position (the ninth and later: the theme's TextMuted).
	Color gfx.Color
	// Values has one value per category, in category order. A NaN or
	// infinite value, or a missing one (Values shorter than the
	// categories), means no bar.
	Values []float64
}

// BarChart draws bars for categories: one bar per series in each
// category, side by side, or stacked into one bar (positive values up
// from zero, negative ones down). Bars are vertical, or horizontal with
// SetHorizontal. The value axis always includes 0. Its natural size is
// 400 by 240 logical pixels.
//
// Category labels that do not fit are thinned (every second one, every
// third, ...) and cut with an ellipsis. Hovering a bar shows a tooltip
// with its category, series and value. The chart is focusable: Left
// and Right (Up and Down for horizontal bars) step through the bars,
// Home and End go to the first and last, Escape clears; each step
// shows the tooltip and is spoken. The context menu has "Copy data"
// (CopyText). To screen readers the chart is an image whose name is
// Base.Label and whose description is SetDescription's text or a
// generated summary.
//
// Use NewBarChart. Use it from the UI goroutine.
type BarChart struct {
	widget.Base
	// OnHover, if set, is called with the series and category of the
	// bar hovered or stepped to, and with -1, -1 when hovering ends.
	OnHover func(series, category int)

	cats       []string
	series     []BarSeries
	stacked    bool
	horizontal bool
	valueAxis  Axis
	legend     Legend
	palette    *Palette
	desc       string

	fr    frame
	tip   tipContent
	tipAt gfx.Point // where the tooltip was opened
	sp    speaker
	rects [][]gfx.Rect // [series][category], from the last layout
	hs    int          // hovered series, -1 for none
	hc    int          // hovered category
	kb    bool         // the keyboard moved the hover
}

// NewBarChart returns a chart of categories and series, copied.
func NewBarChart(categories []string, series ...BarSeries) *BarChart {
	b := &BarChart{hs: -1, hc: -1}
	b.SetFocusable(true)
	b.SetData(categories, series...)
	b.ContextMenu = func() []*widget.MenuItem {
		return []*widget.MenuItem{{Label: "Copy data", Action: func() {
			if r := b.Root(); r != nil {
				r.SetClipboard(b.CopyText())
			}
		}}}
	}
	return b
}

// SetData replaces the categories and series with copies.
func (b *BarChart) SetData(categories []string, series ...BarSeries) {
	b.cats = append([]string(nil), categories...)
	b.series = make([]BarSeries, len(series))
	for i, s := range series {
		s.Values = append([]float64(nil), s.Values...)
		b.series[i] = s
	}
	b.rects = nil // laid out again before the next hit test
	b.clearHover()
	b.Invalidate()
}

// SetValue changes the value of one bar, for live updates. It panics
// if series or category is out of range.
func (b *BarChart) SetValue(series, category int, v float64) {
	if series < 0 || series >= len(b.series) || category < 0 || category >= len(b.cats) {
		panic("chart: BarChart.SetValue index out of range")
	}
	s := &b.series[series]
	for len(s.Values) <= category {
		s.Values = append(s.Values, math.NaN())
	}
	s.Values[category] = v
	b.Invalidate()
	if series == b.hs && category == b.hc && tipShown(b) {
		// The tooltip is up on this bar: it shows the new value.
		if math.IsNaN(b.value(series, category)) {
			b.clearHover()
			return
		}
		b.tip.set(b.tipRows(series, category))
		showTip(b, &b.tip, b.tipAt, !b.kb)
	}
}

// tipRows is what the tooltip of bar (s, c) says.
func (b *BarChart) tipRows(s, c int) []tipRow {
	th := b.Theme()
	pal := paletteFor(b.palette, th)
	return []tipRow{{text: b.cats[c]}, {color: b.color(s, pal, th.TextMuted), swatch: true, text: b.barText(s, c)}}
}

// Value returns the value of one bar: NaN when it has none. It panics
// if series or category is out of range.
func (b *BarChart) Value(series, category int) float64 {
	if series < 0 || series >= len(b.series) || category < 0 || category >= len(b.cats) {
		panic("chart: BarChart.Value index out of range")
	}
	return b.value(series, category)
}

func (b *BarChart) value(s, c int) float64 {
	if v := b.series[s].Values; c < len(v) && finite(v[c]) {
		return v[c]
	}
	return math.NaN()
}

// SetStacked says whether to stack each category's bars into one.
func (b *BarChart) SetStacked(on bool) { b.stacked = on; b.rects = nil; b.clearHover(); b.Invalidate() }

// SetHorizontal says whether bars run sideways, with the categories
// down the side.
func (b *BarChart) SetHorizontal(on bool) {
	b.horizontal = on
	b.rects = nil
	b.clearHover()
	b.Invalidate()
}

// SetValueAxis sets the value axis. a is copied; its Time field is
// ignored, and its range always includes 0.
func (b *BarChart) SetValueAxis(a Axis) {
	b.valueAxis = a.copied()
	b.valueAxis.Time = false
	b.Invalidate()
}

// ValueAxis returns the value axis.
func (b *BarChart) ValueAxis() Axis { return b.valueAxis.copied() }

// SetLegend says where the legend goes. The default is LegendAuto. A chart
// too short for both the legend and its plot drops the legend (see Legend).
func (b *BarChart) SetLegend(l Legend) { b.legend = l; b.Invalidate() }

// SetPalette sets the colours of series without a colour of their own.
// Nil, the default, means LightPalette or DarkPalette by the theme's
// scheme. p is copied.
func (b *BarChart) SetPalette(p *Palette) {
	if p != nil {
		cp := *p
		p = &cp
	}
	b.palette = p
	b.Invalidate()
}

// SetDescription sets what screen readers read as the chart's
// description. Empty, the default, means a generated summary in
// English (see Summary).
func (b *BarChart) SetDescription(text string) { b.desc = text; b.Invalidate() }

// Measure returns the natural size, 400 by 240, within c.
func (b *BarChart) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: 400, H: 240})
}

func (b *BarChart) color(i int, pal *Palette, muted gfx.Color) gfx.Color {
	if c := b.series[i].Color; c != (gfx.Color{}) {
		return c
	}
	if i < len(pal) {
		return pal[i]
	}
	return muted
}

// valueRange returns the range of the values drawn, with 0 in it.
func (b *BarChart) valueRange() (lo, hi float64) {
	for c := range b.cats {
		pos, neg := 0.0, 0.0
		for s := range b.series {
			v := b.value(s, c)
			if math.IsNaN(v) {
				continue
			}
			if b.stacked {
				if v > 0 {
					pos += v
				} else {
					neg += v
				}
			} else {
				lo, hi = min(lo, v), max(hi, v)
			}
		}
		lo, hi = min(lo, neg), max(hi, pos)
	}
	if lo == hi {
		hi = 1
	}
	return lo, hi
}

// layout places the frame and every bar.
func (b *BarChart) layout() {
	b.fr.prepare(b)
	th := b.Theme()
	pal := paletteFor(b.palette, th)
	items := make([]legendItem, 0, len(b.series))
	for i, s := range b.series {
		items = append(items, legendItem{s.Name, b.color(i, pal, th.TextMuted)})
	}
	lo, hi := b.valueRange()
	va := b.valueAxis
	if flo, fhi, ok := va.fixedRange(); ok { // the range always includes 0
		va.Min, va.Max = min(flo, 0), max(fhi, 0)
	}
	values := axisSpec{axis: &va, lo: lo, hi: hi, round: true}
	cats := axisSpec{cats: b.cats}
	if b.cats == nil {
		cats.cats = []string{}
	}
	if b.horizontal {
		b.fr.place(b.Size(), values, cats, items, b.legend)
	} else {
		b.fr.place(b.Size(), cats, values, items, b.legend)
	}
	b.placeBars()
}

// placeBars computes the rectangle of every bar.
func (b *BarChart) placeBars() {
	f := &b.fr
	n, ns := len(b.cats), len(b.series)
	b.rects = b.rects[:0]
	for range ns {
		b.rects = append(b.rects, make([]gfx.Rect, n))
	}
	if n == 0 || ns == 0 {
		return
	}
	length := f.plot.W
	if b.horizontal {
		length = f.plot.H
	}
	band := length / float64(n)
	group := band * 0.8
	slots := ns
	if b.stacked {
		slots = 1
	}
	bw := group / float64(slots)
	gap := 0.0
	if bw > 6 && slots > 1 {
		gap = 2
	}
	// pos maps a value to a position along the value axis.
	pos := func(v float64) float64 {
		if b.horizontal {
			return f.xAt(v)
		}
		return f.yAt(v)
	}
	zero := pos(0)
	for c := range n {
		start := float64(c)*band + (band-group)/2
		up, down := 0.0, 0.0
		for s := range ns {
			v := b.value(s, c)
			if math.IsNaN(v) {
				continue
			}
			from, to := 0.0, v
			slot := s
			if b.stacked {
				slot = 0
				if v >= 0 {
					from, to = up, up+v
					up += v
				} else {
					from, to = down, down+v
					down += v
				}
			}
			a, z := pos(from), pos(to)
			if from == 0 {
				a = zero
			}
			lo, hi := min(a, z), max(a, z)
			across := start + float64(slot)*bw + gap/2
			if b.horizontal {
				b.rects[s][c] = gfx.Rect{X: lo, Y: f.plot.Y + across, W: hi - lo, H: bw - gap}
			} else {
				b.rects[s][c] = gfx.Rect{X: f.plot.X + across, Y: lo, W: bw - gap, H: hi - lo}
			}
		}
	}
}

// Paint draws the grid, the bars and the axes.
func (b *BarChart) Paint(p *widget.Painter) {
	b.layout()
	th := p.Theme
	pal := paletteFor(b.palette, th)
	f := &b.fr
	f.paintBack(p)
	p.Save()
	p.Clip(f.plot)
	for s := range b.series {
		col := b.color(s, pal, th.TextMuted)
		for c, r := range b.rects[s] {
			if r.W <= 0 && r.H <= 0 || math.IsNaN(b.value(s, c)) {
				continue
			}
			p.FillRound(r, min(2, r.W/2, r.H/2), col)
			if s == b.hs && c == b.hc {
				p.FillRound(r, min(2, r.W/2, r.H/2), th.Hover)
				p.StrokeRound(r, min(2, r.W/2, r.H/2), 1.5, th.Text)
			}
		}
	}
	p.Restore()
	// The zero line over the bars, inside the plot.
	const slack = 0.5 // rounding of a zero at the plot's edge
	if b.horizontal {
		if x0 := f.xAt(0); x0 >= f.plot.X-slack && x0 <= f.plot.X+f.plot.W+slack {
			x, w := hairline(min(max(x0, f.plot.X), f.plot.X+f.plot.W), p.Scale)
			p.Line(x, f.plot.Y, x, f.plot.Y+f.plot.H, w, th.BorderStrong)
		}
	} else if y0 := f.yAt(0); y0 >= f.plot.Y-slack && y0 <= f.plot.Y+f.plot.H+slack {
		y, w := hairline(min(max(y0, f.plot.Y), f.plot.Y+f.plot.H), p.Scale)
		p.Line(f.plot.X, y, f.plot.X+f.plot.W, y, w, th.BorderStrong)
	}
	f.paintFront(p)
	if b.Focused() {
		fw := th.FocusWidth
		p.FocusRing(b.Bounds().Inset(fw), 4)
	}
}

// Event handles hovering, the arrow keys, and losing the pointer or
// the focus.
func (b *BarChart) Event(e widget.Event) bool {
	switch e := e.(type) {
	case *widget.PointerEvent:
		switch e.Kind {
		case widget.PointerMove:
			s, c := b.barAt(e.Pos)
			if s < 0 {
				b.clearHover()
			} else {
				b.hoverBar(s, c, false, e.Pos)
			}
			return true
		case widget.PointerLeave:
			if r := b.Root(); r != nil {
				r.Post(func() {
					if !b.kb {
						b.clearHover()
					}
				})
			}
		}
	case *widget.KeyEvent:
		if e.Pressed {
			return b.key(e.Key, e.Mods)
		}
	case *widget.FocusEvent:
		if !e.Focused && b.kb {
			b.clearHover()
		}
		b.Invalidate()
	}
	return false
}

// ready lays the chart out if the data changed since the last paint,
// so hit tests and keys see bars that match the data. It reports false
// when the chart cannot be laid out (no Root yet).
func (b *BarChart) ready() bool {
	if b.rects == nil {
		if b.Root() == nil || b.Theme() == nil {
			return false
		}
		b.layout()
	}
	return len(b.rects) == len(b.series)
}

// barAt returns the bar under pos, or -1, -1. Only the plot counts:
// bars are clipped to it.
func (b *BarChart) barAt(pos gfx.Point) (int, int) {
	if !b.ready() {
		return -1, -1
	}
	pr := b.fr.plot // after ready, which may move it
	if pos.X < pr.X-1 || pos.X > pr.X+pr.W+1 || pos.Y < pr.Y-1 || pos.Y > pr.Y+pr.H+1 {
		return -1, -1
	}
	for s := len(b.rects) - 1; s >= 0; s-- {
		for c, r := range b.rects[s] {
			if math.IsNaN(b.value(s, c)) {
				continue
			}
			// Thin bars are hard to hit: count a pixel either side.
			if pos.X >= r.X-1 && pos.X <= r.X+r.W+1 && pos.Y >= r.Y-1 && pos.Y <= r.Y+r.H+1 {
				return s, c
			}
		}
	}
	return -1, -1
}

// hoverBar shows the tooltip of bar (s, c) and tells OnHover; a
// keyboard step is also spoken. A pointer move within the bar already
// hovered does nothing while the tooltip is up.
func (b *BarChart) hoverBar(s, c int, keyboard bool, at gfx.Point) {
	if s == b.hs && c == b.hc && !b.kb && !keyboard && tipShown(b) {
		return
	}
	b.hs, b.hc, b.kb = s, c, keyboard
	b.Invalidate()
	rows := b.tipRows(s, c)
	wr := b.WindowRect()
	r := b.rects[s][c]
	pt := gfx.Point{X: wr.X + at.X, Y: wr.Y + at.Y}
	if keyboard {
		// The bar's end, kept on the plot: a bar past a Fixed range
		// runs off it.
		pl := b.fr.plot
		pt = gfx.Point{X: wr.X + min(max(r.X+r.W/2, pl.X), pl.X+pl.W), Y: wr.Y + min(max(r.Y, pl.Y), pl.Y+pl.H)}
	}
	b.tip.set(rows)
	b.tipAt = pt
	showTip(b, &b.tip, pt, !keyboard)
	if keyboard {
		b.sp.announce(b, joinRows(rows))
	}
	if b.OnHover != nil {
		b.OnHover(s, c)
	}
}

// barText is "name: value" for one bar.
func (b *BarChart) barText(s, c int) string {
	t := b.fr.side.t
	if b.horizontal {
		t = b.fr.bottom.t
	}
	return b.series[s].Name + ": " + b.fr.lab.value(&b.valueAxis, b.value(s, c), t.step, unitNone)
}

func (b *BarChart) clearHover() {
	if b.hs < 0 {
		return
	}
	b.hs, b.hc, b.kb = -1, -1, false
	hideTip(b)
	b.Invalidate()
	if b.OnHover != nil {
		b.OnHover(-1, -1)
	}
}

// bars returns the bars that have values, category by category.
func (b *BarChart) bars() [][2]int {
	var out [][2]int
	for c := range b.cats {
		for s := range b.series {
			if !math.IsNaN(b.value(s, c)) {
				out = append(out, [2]int{s, c})
			}
		}
	}
	return out
}

// key steps the keyboard cursor through the bars.
func (b *BarChart) key(k window.Key, mods window.Mods) bool {
	if mods&(window.ModCtrl|window.ModAlt|window.ModSuper) != 0 || !b.ready() {
		return false
	}
	next, prev := window.KeyRight, window.KeyLeft
	if b.horizontal {
		next, prev = window.KeyDown, window.KeyUp
	}
	all := b.bars()
	cur := -1
	for i, bc := range all {
		if bc[0] == b.hs && bc[1] == b.hc {
			cur = i
		}
	}
	to := -1
	switch k {
	case next:
		to = cur + 1
		if cur < 0 {
			to = 0
		}
	case prev:
		to = cur - 1
		if cur < 0 {
			to = len(all) - 1
		}
	case window.KeyHome:
		to = 0
	case window.KeyEnd:
		to = len(all) - 1
	case window.KeyEscape:
		if b.hs < 0 {
			return false
		}
		b.clearHover()
		return true
	default:
		return false
	}
	if to >= 0 && to < len(all) && to != cur {
		b.hoverBar(all[to][0], all[to][1], true, gfx.Point{})
	}
	return true
}

// Access describes the chart as an image (widget.Accessible).
func (b *BarChart) Access(ac *widget.AccessContext) {
	ac.Node.Role = a11y.RoleImage
	if b.desc != "" {
		ac.Node.Description = b.desc
		return
	}
	ac.Node.Description = b.Summary()
}

// Summary returns the generated description: "Bar chart, 12
// categories, 2 series. Sales: highest Mar, 88; lowest Jan, 12. ...",
// with the value axis's number format. It is English; SetDescription
// replaces it.
func (b *BarChart) Summary() string {
	b.fr.prepareLocale(b)
	nc, ns := len(b.cats), len(b.series)
	if nc == 0 || ns == 0 {
		return "Bar chart, no data."
	}
	plural := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return strconv.Itoa(n) + " " + many
	}
	parts := []string{"Bar chart, " + plural(nc, "category", "categories") + ", " + plural(ns, "series", "series")}
	lo, hi := b.valueRange()
	step := valueStep(lo, hi)
	for s := range b.series {
		hiC, loC := -1, -1
		for c := range b.cats {
			v := b.value(s, c)
			if math.IsNaN(v) {
				continue
			}
			if hiC < 0 || v > b.value(s, hiC) {
				hiC = c
			}
			if loC < 0 || v < b.value(s, loC) {
				loC = c
			}
		}
		name := b.series[s].Name
		if hiC < 0 {
			parts = append(parts, name+": no data")
			continue
		}
		v := func(c int) string { return b.fr.lab.value(&b.valueAxis, b.value(s, c), step, unitNone) }
		parts = append(parts, name+": highest "+b.cats[hiC]+", "+v(hiC)+"; lowest "+b.cats[loC]+", "+v(loC))
	}
	return sentence(parts...)
}

// CopyText returns the data as tab-separated text, as "Copy data" puts
// it on the clipboard: a header row with "category" and the series
// names, then a row per category, with an empty field for a bar with no
// value. Numbers are in Go's shortest form ('g'), not the locale's.
func (b *BarChart) CopyText() string {
	var sb strings.Builder
	sb.WriteString("category")
	for _, s := range b.series {
		sb.WriteByte('\t')
		sb.WriteString(tsvField(s.Name))
	}
	sb.WriteByte('\n')
	for c, name := range b.cats {
		sb.WriteString(tsvField(name))
		for s := range b.series {
			sb.WriteByte('\t')
			if v := b.value(s, c); !math.IsNaN(v) {
				sb.WriteString(strconv.FormatFloat(v, 'g', -1, 64))
			}
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}
