package widget

import (
	"git.radon.win/radon/radgo/radui/gfx"
)

// Axis is a layout direction.
type Axis uint8

// Axis values.
const (
	Horizontal Axis = iota
	Vertical
)

// Justify distributes free space along a Flex container's main axis.
type Justify uint8

// Justify values.
const (
	JustifyStart Justify = iota
	JustifyCenter
	JustifyEnd
	JustifySpaceBetween // free space between children, none at the ends
	JustifySpaceAround  // equal space around each child
	JustifySpaceEvenly  // equal gaps, ends included
)

// Flex lays children out in a row or column, CSS flexbox style: each
// child gets its measured size along the main axis, then free space goes
// to children with Grow (or is taken from children with Shrink when
// there is too little), and Justify places what remains. On the cross
// axis children stretch or align by Align and their AlignSelf.
//
// Row and Column make one with the theme's spacing between children.
// The zero Flex is usable: a horizontal row with no gap or padding.
//
// In a right-to-left subtree (see Base.SetDirection) the layout is the
// mirror image of the left-to-right one: a row runs from the right
// edge, JustifyStart and AlignStart mean the right, and Padding.Left
// and Margin.Left are kept on the right.
//
// With Wrap set, children that do not fit on one line move to the next
// one, as for chips, tags and filter buttons (see Wrap).
type Flex struct {
	Base
	// Axis is the main axis. Gap is the space between children, in
	// logical pixels; a negative Gap means the theme's Spacing (Row and
	// Column set -1). Padding is kept inside the edges, and Justify
	// places the children along the main axis when they do not grow to
	// fill it.
	Axis    Axis
	Gap     float64
	Padding Insets
	Justify Justify
	Align   Align // cross axis; AlignAuto means stretch
	// Background, if not transparent, fills the container, with
	// corners of radius Radius.
	Background gfx.Color
	Radius     float64
	// BorderColor, if not transparent, outlines the container, with
	// corners of radius Radius. BorderWidth is the line's width in
	// logical pixels; 0 means the theme's BorderWidth. The border is
	// drawn inside the edges and under the children, and takes no room:
	// keep Padding at least as wide so children do not cover it.
	BorderColor gfx.Color
	BorderWidth float64
	// Wrap, when set and the main axis is bounded, starts a new line (a
	// new column, for a vertical Flex) whenever the next child would
	// not fit, CSS flex-wrap style. Lines are Gap apart and stacked
	// from the start of the cross axis, each as tall as its tallest
	// child; Grow, Shrink, Justify and Align work within each line. A
	// child wider than the whole line gets a line of its own. While
	// everything fits on one line the layout is the same as without
	// Wrap.
	Wrap bool

	sizes []Size
}

// Row returns a horizontal Flex with the theme's spacing as the gap.
func Row(children ...Widget) *Flex {
	f := &Flex{Axis: Horizontal, Gap: -1}
	f.SetChildren(children...)
	return f
}

// Column returns a vertical Flex with the theme's spacing as the gap.
func Column(children ...Widget) *Flex {
	f := &Flex{Axis: Vertical, Gap: -1}
	f.SetChildren(children...)
	return f
}

// WithGap sets the gap between children and returns f.
func (f *Flex) WithGap(g float64) *Flex { f.Gap = g; f.Relayout(); return f }

// WithPadding sets the inner padding and returns f.
func (f *Flex) WithPadding(p Insets) *Flex { f.Padding = p; f.Relayout(); return f }

// WithAlign sets the cross-axis alignment and returns f.
func (f *Flex) WithAlign(a Align) *Flex { f.Align = a; f.Relayout(); return f }

// WithJustify sets the main-axis distribution and returns f.
func (f *Flex) WithJustify(j Justify) *Flex { f.Justify = j; f.Relayout(); return f }

// WithWrap sets Wrap and returns f.
func (f *Flex) WithWrap(on bool) *Flex { f.Wrap = on; f.Relayout(); return f }

func (f *Flex) gap() float64 {
	if f.Gap >= 0 {
		return f.Gap
	}
	if t := f.Theme(); t != nil {
		return t.Spacing
	}
	return 8
}

// main and cross pick components of a size by axis.
func (f *Flex) main(s Size) float64 {
	if f.Axis == Horizontal {
		return s.W
	}
	return s.H
}

func (f *Flex) cross(s Size) float64 {
	if f.Axis == Horizontal {
		return s.H
	}
	return s.W
}

func (f *Flex) size(m, c float64) Size {
	if f.Axis == Horizontal {
		return Size{m, c}
	}
	return Size{c, m}
}

func (f *Flex) visible() []Widget {
	out := make([]Widget, 0, len(f.children))
	for _, c := range f.children {
		if !c.WidgetBase().hidden {
			out = append(out, c)
		}
	}
	return out
}

func marginMain(f *Flex, b *Base) float64 {
	if f.Axis == Horizontal {
		return b.Margin.H()
	}
	return b.Margin.V()
}

func marginCross(f *Flex, b *Base) float64 {
	if f.Axis == Horizontal {
		return b.Margin.V()
	}
	return b.Margin.H()
}

// childConstraints returns the constraints for measuring a child given
// the cross size available, and the main size (Inf while measuring
// natural sizes).
func (f *Flex) childConstraints(b *Base, mainMax, crossAvail float64, stretch bool) Constraints {
	cm := max(0, crossAvail-marginCross(f, b))
	mm := mainMax
	if mm < Inf {
		mm = max(0, mm-marginMain(f, b))
	}
	minC := 0.0
	if stretch && cm < Inf {
		minC = cm
	}
	if f.Axis == Horizontal {
		return Constraints{0, minC, mm, cm}
	}
	return Constraints{minC, 0, cm, mm}
}

func (f *Flex) stretches(b *Base) bool {
	a := b.AlignSelf
	if a == AlignAuto {
		a = f.Align
	}
	return a == AlignAuto || a == AlignStretch
}

// layout computes child sizes for a container of the given inner size
// (main may be Inf when measuring). It returns the sizes and the total
// main length used.
func (f *Flex) layout(vis []Widget, innerMain, innerCross float64) ([]Size, float64) {
	gap := f.gap() * float64(max(0, len(vis)-1))
	sizes := f.sizes[:0]
	total, grow, shrink := gap, 0.0, 0.0
	bounded := innerMain < Inf
	// Fixed children first; growing ones, when the space is bounded, are
	// then measured against their share of what the fixed ones leave, so
	// a growing child with a lot of content (a long note) cannot push its
	// siblings out of the container.
	for _, c := range vis {
		b := c.WidgetBase()
		grow += b.Grow
		if bounded && b.Grow > 0 {
			sizes = append(sizes, Size{})
			continue
		}
		s := MeasureChild(c, f.childConstraints(b, Inf, innerCross, false))
		sizes = append(sizes, s)
		total += f.main(s) + marginMain(f, b)
	}
	if bounded && grow > 0 {
		left := max(0, innerMain-total)
		for i, c := range vis {
			b := c.WidgetBase()
			if b.Grow <= 0 {
				continue
			}
			share := left * b.Grow / grow
			sizes[i] = MeasureChild(c, f.childConstraints(b, share, innerCross, false))
		}
		total = gap
		for i, c := range vis {
			total += f.main(sizes[i]) + marginMain(f, c.WidgetBase())
		}
	}
	for i, c := range vis {
		shrink += c.WidgetBase().Shrink * f.main(sizes[i])
	}
	if innerMain < Inf {
		free := innerMain - total
		for i, c := range vis {
			b := c.WidgetBase()
			m := f.main(sizes[i])
			switch {
			case free > 0 && grow > 0 && b.Grow > 0:
				m += free * b.Grow / grow
			case free < 0 && shrink > 0 && b.Shrink > 0:
				m = max(0, m+free*b.Shrink*m/shrink)
			default:
				continue
			}
			// Re-measure at the new main size: wrapping text gets taller.
			cons := f.childConstraints(b, m+marginMain(f, b), innerCross, false)
			if f.Axis == Horizontal {
				cons.MinW, cons.MaxW = m, m
			} else {
				cons.MinH, cons.MaxH = m, m
			}
			sizes[i] = MeasureChild(c, cons)
		}
		total = gap
		for i, c := range vis {
			total += f.main(sizes[i]) + marginMain(f, c.WidgetBase())
		}
	}
	f.sizes = sizes
	return sizes, total
}

// Measure returns the natural size, or fills the main axis when a child
// grows and the space is bounded.
func (f *Flex) Measure(c Constraints) Size { return f.measure(c, f.visible(), f.Wrap) }

// measure is Measure for the children vis, wrapping them if wrap is
// set.
func (f *Flex) measure(c Constraints, vis []Widget, wrap bool) Size {
	inner := c.Deflate(f.Padding)
	innerMain := f.main(Size{inner.MaxW, inner.MaxH})
	innerCross := f.cross(Size{inner.MaxW, inner.MaxH})
	if wrap {
		if lines := f.wrapLines(vis, innerMain, innerCross); len(lines) > 1 {
			return f.measureLines(c, lines, innerMain, innerCross)
		}
	}
	sizes, total := f.layout(vis, Inf, innerCross)
	// The natural main size never reaches for the space available, so a
	// column with a growing child does not crowd out its siblings in the
	// parent. When the parent fixes the main size, lay out at that size
	// so the cross size reflects grown (or shrunk) children.
	innerMin := f.main(Size{inner.MinW, inner.MinH})
	if innerMain < Inf && (innerMin == innerMain || total > innerMain) {
		sizes, total = f.layout(vis, innerMain, innerCross)
	}
	cross := 0.0
	for i, ch := range vis {
		cross = max(cross, f.cross(sizes[i])+marginCross(f, ch.WidgetBase()))
	}
	s := f.size(total, cross)
	return c.Clamp(Size{s.W + f.Padding.H(), s.H + f.Padding.V()})
}

// Arrange places the children.
func (f *Flex) Arrange() {
	inner := f.Padding.Shrink(f.Bounds())
	vis := f.visible()
	if f.Wrap {
		innerMain := f.main(Size{inner.W, inner.H})
		innerCross := f.cross(Size{inner.W, inner.H})
		if lines := f.wrapLines(vis, innerMain, innerCross); len(lines) > 1 {
			f.arrangeLines(lines, inner)
			return
		}
	}
	f.arrangeLine(vis, inner)
}

// arrangeLine lays vis out as one line filling the rectangle line, in
// f's coordinates.
func (f *Flex) arrangeLine(vis []Widget, line gfx.Rect) {
	innerMain := f.main(Size{line.W, line.H})
	innerCross := f.cross(Size{line.W, line.H})
	sizes, total := f.layout(vis, innerMain, innerCross)
	f.place(vis, sizes, total, line)
}

// place sets the rectangles of vis, measured as sizes with total main
// length, along the line rectangle.
func (f *Flex) place(vis []Widget, sizes []Size, total float64, inner gfx.Rect) {
	innerMain := f.main(Size{inner.W, inner.H})
	innerCross := f.cross(Size{inner.W, inner.H})
	free := max(0, innerMain-total)
	gap := f.gap()
	pos := 0.0
	n := float64(len(vis))
	rtl := len(vis) > 0 && f.rtl()
	switch f.Justify {
	case JustifyCenter:
		pos = free / 2
	case JustifyEnd:
		pos = free
	case JustifySpaceBetween:
		if n > 1 {
			gap += free / (n - 1)
		}
	case JustifySpaceAround:
		if n > 0 {
			gap += free / n
			pos = free / n / 2
		}
	case JustifySpaceEvenly:
		gap += free / (n + 1)
		pos = free / (n + 1)
	}
	for i, c := range vis {
		b := c.WidgetBase()
		m := f.main(sizes[i])
		cs := f.cross(sizes[i])
		availCross := innerCross - marginCross(f, b)
		a := b.AlignSelf
		if a == AlignAuto {
			a = f.Align
		}
		off := 0.0
		switch a {
		case AlignAuto, AlignStretch:
			cs = max(cs, availCross)
		case AlignCenter:
			off = (availCross - cs) / 2
		case AlignEnd:
			off = availCross - cs
		}
		var r gfx.Rect
		if f.Axis == Horizontal {
			r = gfx.Rect{X: inner.X + pos + b.Margin.Left, Y: inner.Y + b.Margin.Top + off, W: m, H: cs}
			pos += m + b.Margin.H() + gap
		} else {
			r = gfx.Rect{X: inner.X + b.Margin.Left + off, Y: inner.Y + pos + b.Margin.Top, W: cs, H: m}
			pos += m + b.Margin.V() + gap
		}
		if rtl {
			r = mirrorX(r, f.rect.W)
		}
		b.SetRect(r)
	}
}

// wrapLines splits vis into lines for Wrap: each line takes children,
// at their natural main size, while they fit in innerMain. It returns
// a single line when innerMain is unbounded or everything fits.
func (f *Flex) wrapLines(vis []Widget, innerMain, innerCross float64) [][]Widget {
	if innerMain >= Inf || len(vis) < 2 {
		return [][]Widget{vis}
	}
	sizes, total := f.layout(vis, Inf, innerCross)
	if total <= innerMain {
		return [][]Widget{vis}
	}
	gap := f.gap()
	var lines [][]Widget
	start, used := 0, 0.0
	for i, c := range vis {
		m := f.main(sizes[i]) + marginMain(f, c.WidgetBase())
		if i > start && used+gap+m > innerMain+wrapSlack {
			lines = append(lines, vis[start:i:i])
			start, used = i, 0
		}
		if i > start {
			used += gap
		}
		used += m
	}
	return append(lines, vis[start:])
}

// wrapSlack absorbs rounding when a line's children add up to exactly
// the room available.
const wrapSlack = 1e-6

// lineSizes lays out one wrapped line at innerMain and returns a copy of
// the sizes (layout reuses its buffer), the main total and the line's
// cross size.
func (f *Flex) lineSizes(line []Widget, innerMain, innerCross float64) ([]Size, float64, float64) {
	sizes, total := f.layout(line, innerMain, innerCross)
	sizes = append([]Size(nil), sizes...)
	cross := 0.0
	for i, c := range line {
		cross = max(cross, f.cross(sizes[i])+marginCross(f, c.WidgetBase()))
	}
	return sizes, total, cross
}

// measureLines is Measure for more than one wrapped line: as wide as
// the longest line at its natural size, as tall as the lines together.
func (f *Flex) measureLines(c Constraints, lines [][]Widget, innerMain, innerCross float64) Size {
	mainUsed, cross := 0.0, f.gap()*float64(len(lines)-1)
	for _, line := range lines {
		_, natural := f.layout(line, Inf, innerCross)
		mainUsed = max(mainUsed, min(natural, innerMain))
		_, _, lc := f.lineSizes(line, innerMain, innerCross)
		cross += lc
	}
	s := f.size(mainUsed, cross)
	return c.Clamp(Size{s.W + f.Padding.H(), s.H + f.Padding.V()})
}

// arrangeLines places more than one wrapped line, stacked from the
// start of the cross axis.
func (f *Flex) arrangeLines(lines [][]Widget, inner gfx.Rect) {
	innerMain := f.main(Size{inner.W, inner.H})
	innerCross := f.cross(Size{inner.W, inner.H})
	pos := 0.0
	for _, line := range lines {
		sizes, total, lc := f.lineSizes(line, innerMain, innerCross)
		r := inner
		if f.Axis == Horizontal {
			r.Y, r.H = inner.Y+pos, lc
		} else {
			r.X, r.W = inner.X+pos, lc
		}
		f.place(line, sizes, total, r)
		pos += lc + f.gap()
	}
}

// Paint fills the background and draws the border.
func (f *Flex) Paint(p *Painter) {
	if f.Background.A > 0 {
		p.FillRound(f.Bounds(), f.Radius, f.Background)
	}
	f.paintBorder(p)
}

// paintBorder draws the line of BorderColor, if there is one.
func (f *Flex) paintBorder(p *Painter) {
	if f.BorderColor.A > 0 {
		w := f.BorderWidth
		if w <= 0 {
			w = p.Theme.BorderWidth
		}
		// No thicker than half the box, so that it stays inside a
		// container squeezed thinner than its line.
		w = min(w, f.rect.W/2, f.rect.H/2)
		p.StrokeRound(f.Bounds(), f.Radius, w, f.BorderColor)
	}
}

// Spacer is an empty widget that grows to fill a Flex container. Make
// one with NewSpacer; the zero Spacer has Grow 0 and takes no room
// unless given a size.
type Spacer struct{ Base }

// NewSpacer returns a spacer with Grow 1.
func NewSpacer() *Spacer {
	s := &Spacer{}
	s.Grow = 1
	return s
}

// Measure is empty.
func (s *Spacer) Measure(c Constraints) Size { return c.Clamp(Size{}) }

// Padding wraps one child with insets. The zero Padding is usable:
// add the child with SetChildren.
type Padding struct {
	Base
	// Insets is the space kept around the child.
	Insets Insets
}

// Padded wraps w in insets.
func Padded(in Insets, w Widget) *Padding {
	p := &Padding{Insets: in}
	p.SetChildren(w)
	return p
}

// Measure adds the insets to the child's size.
func (p *Padding) Measure(c Constraints) Size {
	var s Size
	if len(p.children) > 0 {
		s = MeasureChild(p.children[0], c.Deflate(p.Insets))
	}
	return c.Clamp(Size{s.W + p.Insets.H(), s.H + p.Insets.V()})
}

// Arrange insets the child.
func (p *Padding) Arrange() {
	if len(p.children) > 0 {
		r := p.Insets.Shrink(p.Bounds())
		if p.rtl() {
			r = mirrorX(r, p.rect.W)
		}
		p.children[0].WidgetBase().SetRect(r)
	}
}

// Centered returns a widget that shows w at its own size in the middle
// of the room it is given: a sign-in form in a window, a button on an
// empty page. It takes the free space of a Row or Column (Grow is 1),
// and it sets w's AlignSelf to AlignCenter.
//
// Experimental: new in 1.5, may change in a minor release.
func Centered(w Widget) *Stack {
	w.WidgetBase().AlignSelf = AlignCenter
	s := NewStack(w)
	s.Grow = 1
	return s
}

// Stack shows its children on top of each other, each filling it (or
// aligned, for children with AlignSelf set). The zero Stack is usable.
type Stack struct{ Base }

// NewStack returns a stack of the given widgets, first at the bottom.
func NewStack(children ...Widget) *Stack {
	s := &Stack{}
	s.SetChildren(children...)
	return s
}

// Arrange places each child: filling unless AlignSelf says otherwise, in
// which case the child keeps its measured size, aligned on both axes.
func (s *Stack) Arrange() {
	full := s.Bounds()
	rtl := len(s.children) > 0 && s.rtl()
	for _, c := range s.children {
		b := c.WidgetBase()
		r := b.Margin.Shrink(full)
		if a := b.AlignSelf; a != AlignAuto && a != AlignStretch {
			sz := MeasureChild(c, Loose(Size{r.W, r.H}))
			x, y := r.X, r.Y
			switch a {
			case AlignCenter:
				x, y = r.X+(r.W-sz.W)/2, r.Y+(r.H-sz.H)/2
			case AlignEnd:
				x, y = r.X+r.W-sz.W, r.Y+r.H-sz.H
			}
			r = gfx.Rect{X: x, Y: y, W: sz.W, H: sz.H}
		}
		if rtl {
			r = mirrorX(r, s.rect.W)
		}
		b.SetRect(r)
	}
}
