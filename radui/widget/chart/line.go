package chart

import (
	"math"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// HoverPoint is one series' point under the pointer or the keyboard
// cursor.
type HoverPoint struct {
	Series *Series
	Index  int // into the series, counting from 0 at the oldest; it moves as old points go
	X, Y   float64
}

// Hover is what a LineChart shows at one x: the nearest point of each
// series.
type Hover struct {
	// X is the x value the crosshair is on: that of the point nearest
	// the pointer.
	X float64
	// Points has the point of each series at X, in series order. A
	// series with no point within a few pixels of X is left out.
	Points []HoverPoint
	// Keyboard says the arrow keys moved the cursor, not the pointer.
	Keyboard bool
}

// Line drawing, in logical pixels.
const (
	lineWidth  = 2
	dotRadius  = 4
	snapPixels = 12 // how far from the crosshair a series' point may be
)

// LineChart draws series as lines, or as areas filled down to zero (or
// to the edge of the range when 0 is outside it), over a numeric or
// time x axis and one y axis, with grid lines, a legend and a crosshair
// tooltip. Its natural size is 400 by 240 logical pixels.
//
// Lines are drawn from at most four points per device pixel column
// (the first, lowest, highest and last), so a paint costs about the
// same for a thousand points as for a million, and the peaks are where
// they are. A NaN or infinite y is a gap.
//
// The chart is focusable: Left and Right step through the x values of
// the points shown, Home and End go to the first and last, and Escape
// clears. Each step shows the tooltip and is spoken by screen readers
// (widget.Root.Announce). The context menu has "Copy data", which puts
// CopyText on the clipboard. To screen readers the chart is an image
// whose name is Base.Label and whose description is SetDescription's
// text or a generated summary of each series.
//
// Use NewLineChart. Use it from the UI goroutine.
type LineChart struct {
	widget.Base
	// OnHover, if set, is called when the hovered x changes, and with
	// nil when hovering ends. Each call has a Hover of its own: keep it if
	// you like, but do not change it.
	OnHover func(h *Hover)
	// PointLabel, if set, gives the tooltip line and spoken text for one
	// point. Nil means "name: value" with the y axis's number format.
	PointLabel func(p HoverPoint) string

	series  []*Series
	cancels []func() // series watchers, while attached
	unhook  func()   // drops the unwatching at the window's close
	xAxis   Axis
	yAxis   Axis
	area    bool
	legend  Legend
	palette *Palette
	noTip   bool
	desc    string

	fr    frame
	dec   decimator
	path  gfx.Path
	tip   tipContent
	sp    speaker
	vis   [][2]int // visible index range of each series, from the last ranges call
	xs    [2]float64
	ys    [2]float64
	hover *Hover
	ptrY  float64   // window y of the pointer while hovering
	ptr   gfx.Point // the pointer in widget coordinates while hovering
	// refresh is set while a hover update after a series change is
	// posted; inRehover while one runs, and dirty when a series changed
	// meanwhile (from OnHover).
	refresh, inRehover, dirty bool
}

// NewLineChart returns a chart of series. More can be added with Add.
func NewLineChart(series ...*Series) *LineChart {
	c := &LineChart{}
	c.SetFocusable(true)
	for _, s := range series {
		c.Add(s)
	}
	c.ContextMenu = func() []*widget.MenuItem {
		return []*widget.MenuItem{{Label: "Copy data", Action: func() {
			if r := c.Root(); r != nil {
				r.SetClipboard(c.CopyText())
			}
		}}}
	}
	return c
}

// Add adds s to the chart, after the others, unless it is there. A
// series without a colour takes the first palette slot that no other
// series of the chart holds, if it has none yet.
func (c *LineChart) Add(s *Series) {
	if s == nil || c.index(s) >= 0 {
		return
	}
	s.takeSlot(c.series)
	c.series = append(c.series, s)
	if c.cancels != nil {
		c.cancels = append(c.cancels, c.watch(s))
	}
	c.changed()
}

// Remove removes s from the chart. The series keeps its colour.
func (c *LineChart) Remove(s *Series) {
	i := c.index(s)
	if i < 0 {
		return
	}
	if c.cancels != nil {
		c.cancels[i]()
		c.cancels = append(c.cancels[:i], c.cancels[i+1:]...)
	}
	c.series = append(c.series[:i], c.series[i+1:]...)
	c.clearHover()
	c.changed()
}

// Series returns the chart's series, in drawing order. The slice is a
// copy.
func (c *LineChart) Series() []*Series { return append([]*Series(nil), c.series...) }

func (c *LineChart) index(s *Series) int {
	for i, x := range c.series {
		if x == s {
			return i
		}
	}
	return -1
}

// SetXAxis sets the x axis. a is copied.
func (c *LineChart) SetXAxis(a Axis) { c.xAxis = a.copied(); c.changed() }

// XAxis returns the x axis.
func (c *LineChart) XAxis() Axis { return c.xAxis.copied() }

// SetYAxis sets the y axis. a is copied.
func (c *LineChart) SetYAxis(a Axis) { c.yAxis = a.copied(); c.changed() }

// YAxis returns the y axis.
func (c *LineChart) YAxis() Axis { return c.yAxis.copied() }

// SetArea says whether to fill under each line with a fading colour.
func (c *LineChart) SetArea(on bool) { c.area = on; c.changed() }

// SetLegend says where the legend goes. The default is LegendAuto. A chart
// too short for both the legend and its plot drops the legend (see Legend).
func (c *LineChart) SetLegend(l Legend) { c.legend = l; c.changed() }

// SetPalette sets the colours of series without a colour of their own.
// Nil, the default, means LightPalette or DarkPalette by the theme's
// scheme. p is copied.
func (c *LineChart) SetPalette(p *Palette) {
	if p != nil {
		cp := *p
		p = &cp
	}
	c.palette = p
	c.changed()
}

// SetTooltip says whether hovering shows a tooltip. It is on by
// default. The crosshair, OnHover and keyboard stepping work either
// way; a step with the tooltip off is still spoken.
func (c *LineChart) SetTooltip(on bool) {
	c.noTip = !on
	if !on {
		hideTip(c)
	}
}

// SetDescription sets what screen readers read as the chart's
// description. Empty, the default, means a generated summary in
// English: the kind of chart and, for each series, its name, smallest
// and largest values shown and its latest value.
func (c *LineChart) SetDescription(text string) { c.desc = text; c.Invalidate() }

func (c *LineChart) changed() {
	c.Invalidate()
}

// Attached starts watching the series, so the chart repaints when they
// change (widget.Attacher).
func (c *LineChart) Attached() {
	c.dropHover() // from before the chart left its last tree
	// An update posted to an old Root may never run.
	c.refresh, c.inRehover, c.dirty = false, false, false
	c.unwatch()
	c.cancels = make([]func(), 0, len(c.series))
	for _, s := range c.series {
		c.cancels = append(c.cancels, c.watch(s))
	}
	c.unhookClose()
	// A closed window's widgets are not detached.
	c.unhook = c.Root().AfterClose(c.unwatch)
}

func (c *LineChart) unhookClose() {
	if c.unhook != nil {
		c.unhook()
		c.unhook = nil
	}
}

// Detached stops watching the series, so a series that outlives the
// chart does not keep it, and ends the hover (widget.Detacher).
//
// Experimental: new in 0.3.
func (c *LineChart) Detached() {
	c.unhookClose()
	c.unwatch()
	c.dropHover()
}

// watch watches s for the chart, until Detached.
func (c *LineChart) watch(s *Series) func() {
	return s.watch(func() {
		c.Invalidate()
		switch {
		case c.hover == nil:
		case c.inRehover:
			c.dirty = true // OnHover changed a series
		case !c.refresh:
			c.refresh = true
			c.Root().Post(func() { c.rehover(true) })
		}
	})
}

// rehover updates the hover after the series changed: the point under
// the pointer, or the same x for a keyboard step while each of its
// points is still shown. A step whose points scrolled out of view or
// went (the oldest of a full series) ends. The tooltip is updated only
// while it is up. OnHover is called only when notify is set and the
// hover changed; series changes OnHover makes get one more update,
// without OnHover, so an OnHover that appends does not loop.
func (c *LineChart) rehover(notify bool) {
	c.refresh = false
	h := c.hover
	if h == nil {
		return
	}
	if c.Root() == nil {
		c.dropHover()
		return
	}
	c.layout()
	x := h.X
	if !h.Keyboard {
		var ok bool
		if x, ok = c.nearestX(c.ptr); !ok {
			c.clearHover()
			return
		}
	} else if x < c.xs[0] || x > c.xs[1] || !c.stillShown(h) {
		c.clearHover()
		return
	}
	c.inRehover, c.dirty = true, false
	c.update(x, h.Keyboard, false, true, notify)
	c.inRehover = false
	if c.dirty && c.hover != nil && !c.refresh {
		c.refresh = true
		if r := c.Root(); r != nil {
			r.Post(func() { c.rehover(false) })
		}
	}
	c.dirty = false
}

// stillShown reports whether every point of h is still shown: its
// series is on the chart and has a point at the same x in view.
func (c *LineChart) stillShown(h *Hover) bool {
	if len(h.Points) == 0 {
		return false
	}
	for _, hp := range h.Points {
		if c.index(hp.Series) < 0 {
			return false
		}
		i0, i1 := c.shown(hp.Series)
		j := hp.Series.nearestIn(hp.X, i0, i1)
		if j < 0 {
			return false
		}
		if px, _ := hp.Series.At(j); px != hp.X {
			return false
		}
	}
	return true
}

// dropHover forgets the hover of a chart that has no Root (it left its
// tree without a PointerLeave or a focus change), and tells OnHover.
func (c *LineChart) dropHover() {
	if c.hover == nil {
		return
	}
	c.hover = nil
	c.Invalidate()
	if c.OnHover != nil {
		c.OnHover(nil)
	}
}

func (c *LineChart) unwatch() {
	for _, f := range c.cancels {
		f()
	}
	c.cancels = nil
}

// Measure returns the natural size, 400 by 240, within c.
func (c *LineChart) Measure(cs widget.Constraints) widget.Size {
	return cs.Clamp(widget.Size{W: 400, H: 240})
}

// ranges computes the x and y ranges shown and the visible index range
// of each series.
func (c *LineChart) ranges() {
	xlo, xhi := math.Inf(1), math.Inf(-1)
	for _, s := range c.series {
		if s.Len() == 0 {
			continue
		}
		x0, _ := s.At(0)
		x1, _ := s.At(s.Len() - 1)
		xlo, xhi = min(xlo, x0), max(xhi, x1)
	}
	if xlo > xhi {
		xlo, xhi = 0, 1
		if c.xAxis.Time {
			xlo, xhi = 0, 60
		}
	}
	if lo, hi, ok := c.xAxis.fixedRange(); ok {
		xlo, xhi = lo, hi
	} else if sp := c.xAxis.Span; sp > 0 && finite(sp) {
		xlo = xhi - sp
	}
	c.xs = [2]float64{xlo, xhi}
	c.vis = c.vis[:0]
	ylo, yhi := math.Inf(1), math.Inf(-1)
	for _, s := range c.series {
		i0 := s.search(xlo)
		i1 := s.searchAfter(xhi)
		if lo, hi, ok := s.yRange(i0, i1); ok {
			ylo, yhi = min(ylo, lo), max(yhi, hi)
		}
		// One point either side, so lines run to the plot's edges.
		c.vis = append(c.vis, [2]int{max(0, i0-1), min(s.Len(), i1+1)})
	}
	if ylo > yhi {
		ylo, yhi = 0, 1
	}
	if c.yAxis.IncludeZero {
		ylo, yhi = min(ylo, 0), max(yhi, 0)
	}
	c.ys = [2]float64{ylo, yhi}
}

// layout prepares the frame for the current size and data.
func (c *LineChart) layout() {
	c.fr.prepare(c)
	c.ranges()
	th := c.Theme()
	pal := paletteFor(c.palette, th)
	items := make([]legendItem, 0, len(c.series))
	for _, s := range c.series {
		items = append(items, legendItem{s.Name(), s.colorIn(pal, th.TextMuted)})
	}
	c.fr.place(c.Size(),
		axisSpec{axis: &c.xAxis, lo: c.xs[0], hi: c.xs[1]},
		axisSpec{axis: &c.yAxis, lo: c.ys[0], hi: c.ys[1], round: true},
		items, c.legend)
}

// Paint draws the grid, the lines or areas, the crosshair and the
// axes.
func (c *LineChart) Paint(p *widget.Painter) {
	c.layout()
	th := p.Theme
	pal := paletteFor(c.palette, th)
	f := &c.fr
	f.paintBack(p)
	p.Save()
	p.Clip(f.plot)
	base := min(max(f.yAt(0), f.plot.Y), f.plot.Y+f.plot.H)
	for i, s := range c.series {
		col := s.colorIn(pal, th.TextMuted)
		runs := c.dec.runs(s, c.vis[i][0], c.vis[i][1], f.xAt, f.yAt, p.Scale)
		if c.area {
			fill := gfx.LinearGradient{
				Start: gfx.Point{X: 0, Y: f.plot.Y}, End: gfx.Point{X: 0, Y: f.plot.Y + f.plot.H},
				Stops: []gfx.Stop{{Offset: 0, Color: col.WithAlpha(110)}, {Offset: 1, Color: col.WithAlpha(16)}},
			}
			for _, r := range runs {
				if len(r) < 2 {
					continue
				}
				c.path.Reset()
				c.path.MoveTo(r[0].X, base)
				for _, q := range r {
					c.path.LineTo(q.X, q.Y)
				}
				c.path.LineTo(r[len(r)-1].X, base).Close()
				p.Canvas.Fill(&c.path, fill)
			}
		}
		for _, r := range runs {
			if len(r) == 1 {
				p.FillCircle(r[0].X, r[0].Y, lineWidth, col) // a lone point
				continue
			}
			c.stroke(p, r, lineWidth, col)
		}
	}
	if h := c.hover; h != nil && h.X >= f.bottom.lo && h.X <= f.bottom.hi {
		x, w := hairline(f.xAt(h.X), p.Scale)
		p.Line(x, f.plot.Y, x, f.plot.Y+f.plot.H, w, th.TextMuted)
		for _, hp := range h.Points {
			if !finite(hp.Y) {
				continue
			}
			px, py := f.xAt(hp.X), f.yAt(hp.Y)
			p.FillCircle(px, py, dotRadius+1.5, th.Field)
			p.FillCircle(px, py, dotRadius, hp.Series.colorIn(pal, th.TextMuted))
		}
	}
	p.Restore()
	f.paintFront(p)
	if c.Focused() {
		fw := th.FocusWidth
		p.FocusRing(c.Bounds().Inset(fw), 4)
	}
}

// stroke draws a polyline (see strokeRun).
func (c *LineChart) stroke(p *widget.Painter, pts []gfx.Point, w float64, col gfx.Color) {
	strokeRun(p, &c.path, pts, w, col)
}

// strokeRun strokes a polyline with bevel joins and round caps. Dense
// data has thousands of joins, and round ones cost several times more
// to fill for no visible difference at a width of a few pixels.
func strokeRun(p *widget.Painter, path *gfx.Path, pts []gfx.Point, w float64, col gfx.Color) {
	path.Reset()
	path.MoveTo(pts[0].X, pts[0].Y)
	for _, q := range pts[1:] {
		path.LineTo(q.X, q.Y)
	}
	p.Canvas.Stroke(path, gfx.StrokeStyle{Width: w, Join: gfx.BevelJoin, Cap: gfx.RoundCap}, col)
}

// Event handles hovering, the arrow keys, and losing the pointer or
// the focus.
func (c *LineChart) Event(e widget.Event) bool {
	switch e := e.(type) {
	case *widget.PointerEvent:
		switch e.Kind {
		case widget.PointerMove:
			// Not on PointerEnter: the Root hides tooltips after
			// that, when the hovered widgets change.
			c.pointerAt(e.Pos)
			return true
		case widget.PointerLeave:
			c.clearHoverLater()
		}
	case *widget.KeyEvent:
		if e.Pressed {
			return c.key(e.Key, e.Mods)
		}
	case *widget.FocusEvent:
		if !e.Focused && c.hover != nil && c.hover.Keyboard {
			c.clearHover()
		}
		c.Invalidate()
	}
	return false
}

// shown returns the index range of series i's points inside the x
// range shown (c.vis also has one point either side, for drawing).
func (c *LineChart) shown(s *Series) (int, int) {
	return s.search(c.xs[0]), s.searchAfter(c.xs[1])
}

// pointerAt hovers the point nearest pos (widget coordinates), or
// clears the hover when pos is outside the plot.
func (c *LineChart) pointerAt(pos gfx.Point) {
	c.ptr = pos
	x, ok := c.nearestX(pos)
	if !ok {
		c.clearHover()
		return
	}
	c.ptrY = c.WindowRect().Y + pos.Y
	c.hoverAt(x, false)
}

// nearestX returns the x of the point shown nearest pos (widget
// coordinates); false when pos is outside the plot or no point is
// shown.
func (c *LineChart) nearestX(pos gfx.Point) (float64, bool) {
	f := &c.fr
	pr := f.plot
	if pos.X < pr.X || pos.X > pr.X+pr.W || pos.Y < pr.Y || pos.Y > pr.Y+pr.H || len(c.vis) != len(c.series) {
		return 0, false
	}
	v := f.xValue(pos.X)
	best, bestD := math.NaN(), math.Inf(1)
	for _, s := range c.series {
		i0, i1 := c.shown(s)
		j := s.nearestIn(v, i0, i1)
		if j < 0 {
			continue
		}
		x, _ := s.At(j)
		if d := math.Abs(f.xAt(x) - pos.X); d < bestD {
			best, bestD = x, d
		}
	}
	return best, !math.IsNaN(best)
}

// hoverAt moves the crosshair to x, shows the tooltip and tells
// OnHover; a keyboard step is also spoken. A pointer move to the x
// already hovered does nothing while the tooltip is up.
func (c *LineChart) hoverAt(x float64, keyboard bool) {
	if h := c.hover; h != nil && h.X == x && !h.Keyboard && !keyboard && (c.noTip || tipShown(c)) {
		return
	}
	c.update(x, keyboard, keyboard, false, true)
}

// update hovers x: the crosshair, the tooltip and OnHover, and when
// speak is set the spoken text. again marks an update after a series
// change: the tooltip is moved only while it is up, and OnHover is
// called only when notify is set and the points differ.
func (c *LineChart) update(x float64, keyboard, speak, again, notify bool) {
	f := &c.fr
	prev := c.hover
	h := &Hover{X: x, Keyboard: keyboard}
	for _, s := range c.series {
		i0, i1 := c.shown(s)
		j := s.nearestIn(x, i0, i1)
		if j < 0 {
			continue
		}
		px, py := s.At(j)
		if math.Abs(f.xAt(px)-f.xAt(x)) > snapPixels {
			continue
		}
		h.Points = append(h.Points, HoverPoint{Series: s, Index: j, X: px, Y: py})
	}
	c.hover = h
	c.Invalidate()
	rows := c.tipRows(h)
	wr := c.WindowRect()
	at := gfx.Point{X: wr.X + f.xAt(x), Y: c.ptrY}
	if keyboard {
		y := f.plot.Y + f.plot.H/2
		for _, hp := range h.Points {
			if finite(hp.Y) {
				y = min(max(f.yAt(hp.Y), f.plot.Y), f.plot.Y+f.plot.H)
				break
			}
		}
		at.Y = wr.Y + y
	}
	if !c.noTip && (!again || tipShown(c)) {
		c.tip.set(rows)
		showTip(c, &c.tip, at, !keyboard)
	}
	if speak {
		c.sp.announce(c, joinRows(rows))
	}
	if c.OnHover != nil && (!again || notify && !sameHover(prev, h)) {
		c.OnHover(h)
	}
}

// sameHover reports whether a and b hover the same points.
func sameHover(a, b *Hover) bool {
	if a == nil || b == nil || a.X != b.X || a.Keyboard != b.Keyboard || len(a.Points) != len(b.Points) {
		return false
	}
	for i, p := range a.Points {
		q := b.Points[i]
		if p.Series != q.Series || p.Index != q.Index || p.X != q.X || p.Y != q.Y && !(math.IsNaN(p.Y) && math.IsNaN(q.Y)) {
			return false
		}
	}
	return true
}

// clearHover removes the crosshair and tooltip and tells OnHover.
func (c *LineChart) clearHover() {
	if c.hover == nil {
		return
	}
	c.hover = nil
	hideTip(c)
	c.Invalidate()
	if c.OnHover != nil {
		c.OnHover(nil)
	}
}

// clearHoverLater clears the hover after the event being handled. A
// tooltip hidden while the Root sends PointerLeave changes the hovered
// widgets under it (Root.Pop updates them), so it waits.
func (c *LineChart) clearHoverLater() {
	if r := c.Root(); r != nil {
		r.Post(func() {
			if c.hover != nil && !c.hover.Keyboard {
				c.clearHover()
			}
		})
		return
	}
	c.clearHover()
}

// tipRows is the tooltip of h: the x value, then a line per point.
func (c *LineChart) tipRows(h *Hover) []tipRow {
	th := c.Theme()
	pal := paletteFor(c.palette, th)
	rows := []tipRow{{text: c.xText(h.X)}}
	for _, hp := range h.Points {
		rows = append(rows, tipRow{color: hp.Series.colorIn(pal, th.TextMuted), swatch: true, text: c.pointText(hp)})
	}
	return rows
}

// xText formats an x value for the tooltip and speech.
func (c *LineChart) xText(x float64) string {
	return c.fr.lab.value(&c.xAxis, x, c.fr.bottom.t.step, c.fr.bottom.t.unit)
}

// pointText is the tooltip line of one point.
func (c *LineChart) pointText(hp HoverPoint) string {
	if c.PointLabel != nil {
		return c.PointLabel(hp)
	}
	return hp.Series.Name() + ": " + c.fr.lab.value(&c.yAxis, hp.Y, c.fr.side.t.step, unitNone)
}

// key steps the keyboard cursor.
func (c *LineChart) key(k window.Key, mods window.Mods) bool {
	if mods&(window.ModCtrl|window.ModAlt|window.ModSuper) != 0 || len(c.vis) != len(c.series) {
		return false
	}
	var x float64
	var ok bool
	cur := c.hover
	switch k {
	case window.KeyRight:
		if cur == nil {
			x, ok = c.edgeX(true)
		} else {
			x, ok = c.stepX(cur.X, 1)
		}
	case window.KeyLeft:
		if cur == nil {
			x, ok = c.edgeX(false)
		} else {
			x, ok = c.stepX(cur.X, -1)
		}
	case window.KeyHome:
		x, ok = c.edgeX(true)
	case window.KeyEnd:
		x, ok = c.edgeX(false)
	case window.KeyEscape:
		if cur == nil {
			return false
		}
		c.clearHover()
		return true
	default:
		return false
	}
	if ok {
		c.hoverAt(x, true)
	}
	return true
}

// edgeX returns the first (or last) x of the points shown.
func (c *LineChart) edgeX(first bool) (float64, bool) {
	best, ok := 0.0, false
	for _, s := range c.series {
		i0, i1 := c.shown(s)
		if i0 >= i1 {
			continue
		}
		j := i0
		if !first {
			j = i1 - 1
		}
		x, _ := s.At(j)
		if !ok || first && x < best || !first && x > best {
			best, ok = x, true
		}
	}
	return best, ok
}

// stepX returns the next x after cur (dir 1) or before it (dir -1)
// among the points shown.
func (c *LineChart) stepX(cur float64, dir int) (float64, bool) {
	best, ok := 0.0, false
	for _, s := range c.series {
		i0, i1 := c.shown(s)
		var j int
		if dir > 0 {
			j = max(i0, s.searchAfter(cur))
			if j >= i1 {
				continue
			}
		} else {
			j = min(i1, s.search(cur)) - 1
			if j < i0 {
				continue
			}
		}
		x, _ := s.At(j)
		if !ok || dir > 0 && x < best || dir < 0 && x > best {
			best, ok = x, true
		}
	}
	return best, ok
}

// Access describes the chart to assistive technology as an image with
// a description (widget.Accessible).
func (c *LineChart) Access(ac *widget.AccessContext) {
	ac.Node.Role = a11y.RoleImage
	if c.desc != "" {
		ac.Node.Description = c.desc
		return
	}
	ac.Node.Description = c.Summary()
}

// Summary returns the generated description: "Line chart, 2 series.
// CPU: 12 to 88, latest 45. Memory: ..." over the points shown, with
// the y axis's number format. It is English; SetDescription replaces
// it.
func (c *LineChart) Summary() string {
	c.fr.prepareLocale(c)
	c.ranges()
	n := len(c.series)
	if n == 0 {
		return "Line chart, no data."
	}
	head := "Line chart, 1 series"
	if n > 1 {
		head = "Line chart, " + strconv.Itoa(n) + " series"
	}
	parts := []string{head}
	step := valueStep(c.ys[0], c.ys[1])
	for i, s := range c.series {
		i0, i1 := c.shown(s)
		lo, hi, ok := s.yRange(i0, i1)
		if !ok || i >= len(c.vis) {
			parts = append(parts, s.Name()+": no data")
			continue
		}
		v := func(y float64) string { return c.fr.lab.value(&c.yAxis, y, step, unitNone) }
		latest := ""
		for j := i1 - 1; j >= i0; j-- {
			if _, y := s.At(j); finite(y) {
				latest = ", latest " + v(y)
				break
			}
		}
		parts = append(parts, s.Name()+": "+v(lo)+" to "+v(hi)+latest)
	}
	return sentence(parts...)
}

// CopyText returns the data shown as tab-separated text, as "Copy
// data" puts it on the clipboard: a header row with "x" and the series
// names, then one row per x value of any series shown, oldest first,
// with an empty field where a series has no point at that x. x values
// on a time axis are RFC 3339 times in the axis's location; numbers
// are written in Go's shortest form ('g'), not in the locale's.
func (c *LineChart) CopyText() string {
	c.ranges()
	var b strings.Builder
	b.WriteString("x")
	for _, s := range c.series {
		b.WriteByte('\t')
		b.WriteString(tsvField(s.Name()))
	}
	b.WriteByte('\n')
	// Merge the series by x: each keeps a cursor.
	type cur struct{ i, end int }
	cs := make([]cur, len(c.series))
	for k, s := range c.series {
		cs[k] = cur{s.search(c.xs[0]), s.searchAfter(c.xs[1])}
	}
	for {
		x, any := math.Inf(1), false
		for k, s := range c.series {
			if cs[k].i < cs[k].end {
				if v, _ := s.At(cs[k].i); v < x {
					x = v
				}
				any = true
			}
		}
		if !any {
			break
		}
		if c.xAxis.Time && timeOK(x, x) {
			b.WriteString(XTime(x).In(c.xAxis.location()).Format(time.RFC3339Nano))
		} else {
			b.WriteString(strconv.FormatFloat(x, 'g', -1, 64))
		}
		for k, s := range c.series {
			b.WriteByte('\t')
			if cs[k].i < cs[k].end {
				if v, y := s.At(cs[k].i); v == x {
					if finite(y) {
						b.WriteString(strconv.FormatFloat(y, 'g', -1, 64))
					}
					cs[k].i++
				}
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// tsvField makes s safe for one field of tab-separated text.
func tsvField(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, s)
}
