package chart

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/intl/number"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/fonthook"
	"git.radon.win/radon/radgo/radui/window"
)

// minRing is the smallest ring, across, that a legend may leave.
const minRing = 64

// MaxSlices is the most slices a Donut shows. With more, the largest
// MaxSlices-1 are shown and the rest are folded into one "Other" slice.
const MaxSlices = 8

// Slice is one part of a Donut.
type Slice struct {
	// Label names the slice in the legend, tooltips and speech.
	Label string
	// Value is the slice's size. A value that is not positive and
	// finite leaves the slice out.
	Value float64
	// Color is the slice's colour. Zero means the palette colour of its
	// position among the slices shown; "Other" is the theme's
	// TextMuted.
	Color gfx.Color
}

// Donut shows parts of a whole as a ring, with a legend beside it (or
// under it when the donut is taller than wide) and optional text in the
// middle. In a small box the legend moves to where the ring stays at
// least 64 pixels across, or is left out; tooltips and keys still name
// every slice. Centre text too wide for the ring is left out, at the
// natural size too. Slices are
// drawn clockwise from the top, in the order given, with a 2 pixel gap
// between them. Its natural size is 280 by 160 logical pixels.
//
// Hovering a slice shows its label, value and share. The donut is
// focusable: Left and Right step through the slices, Home and End go
// to the first and last, Escape clears; each step shows the tooltip
// and is spoken. The context menu has "Copy data" (CopyText). To
// screen readers it is an image whose name is Base.Label and whose
// description is SetDescription's text or a generated summary.
//
// Use NewDonut. Use it from the UI goroutine.
type Donut struct {
	widget.Base
	// OnHover, if set, is called with the index of the slice hovered or
	// stepped to among the slices shown (Shown), and with -1 when
	// hovering ends.
	OnHover func(slice int)

	slices  []Slice
	center  string
	other   string
	num     *number.Options
	palette *Palette
	desc    string

	shown       []Slice // after leaving out and folding
	folded      bool    // the last slice shown is "Other"
	total       float64 // of the values shown, times scale
	scale       float64
	otherScaled float64 // the folded slice's value times scale
	lab         labeler
	tip         tipContent
	sp          speaker
	path        gfx.Path
	cx, cy      float64 // ring centre and radii, from the last paint
	ro, ri      float64
	legend      []placedText
	swatch      []gfx.Rect
	hover       int
	kb          bool
	painted     bool
	hooked      bool // release is known to the widget
}

// NewDonut returns a donut of slices, copied.
func NewDonut(slices ...Slice) *Donut {
	d := &Donut{hover: -1}
	d.SetFocusable(true)
	d.SetSlices(slices...)
	d.ContextMenu = func() []*widget.MenuItem {
		return []*widget.MenuItem{{Label: "Copy data", Action: func() {
			if r := d.Root(); r != nil {
				r.SetClipboard(d.CopyText())
			}
		}}}
	}
	return d
}

// SetSlices replaces the slices with copies.
func (d *Donut) SetSlices(slices ...Slice) {
	d.slices = append([]Slice(nil), slices...)
	d.fold()
	d.painted = false // laid out again before the next hit test
	d.clearHover()
	d.Invalidate()
}

// SetCenterText sets the text in the middle of the ring, such as the
// total. Empty, the default, means none. Text too wide for the ring is not
// drawn, at any size of the donut.
func (d *Donut) SetCenterText(s string) { d.center = s; d.Invalidate() }

// SetOtherLabel sets the label of the folded slice. Empty, the
// default, means "Other".
func (d *Donut) SetOtherLabel(s string) { d.other = s; d.fold(); d.painted = false; d.Invalidate() }

// SetNumber sets how values are shown in the legend, tooltips and
// speech, with intl/number in the Root's locale. o is copied. Nil, the
// default, means each slice's share of the total as a percent.
func (d *Donut) SetNumber(o *number.Options) {
	if o != nil {
		c := *o
		o = &c
	}
	d.num = o
	d.lab = labeler{}
	d.Invalidate()
}

// SetPalette sets the colours of slices without a colour of their own.
// Nil, the default, means LightPalette or DarkPalette by the theme's
// scheme. p is copied.
func (d *Donut) SetPalette(p *Palette) {
	if p != nil {
		c := *p
		p = &c
	}
	d.palette = p
	d.Invalidate()
}

// SetDescription sets what screen readers read as the description.
// Empty, the default, means a generated summary in English (Summary).
func (d *Donut) SetDescription(text string) { d.desc = text; d.Invalidate() }

// Shown returns the slices drawn: those with a positive finite value,
// in order, with any past MaxSlices-1 folded into a last "Other" slice
// (the largest are kept). The slice is a copy.
func (d *Donut) Shown() []Slice { return append([]Slice(nil), d.shown...) }

// fold computes the slices shown and their total.
func (d *Donut) fold() {
	d.shown, d.total = d.shown[:0], 0
	var valid []int
	for i, s := range d.slices {
		if s.Value > 0 && finite(s.Value) {
			valid = append(valid, i)
		}
	}
	keep := map[int]bool{}
	d.folded = len(valid) > MaxSlices
	if d.folded {
		bySize := append([]int(nil), valid...)
		sort.SliceStable(bySize, func(a, b int) bool { return d.slices[bySize[a]].Value > d.slices[bySize[b]].Value })
		for _, i := range bySize[:MaxSlices-1] {
			keep[i] = true
		}
	}
	// Shares are taken of values scaled by the largest, so that huge
	// values cannot add up past MaxFloat64.
	big := 0.0
	for _, i := range valid {
		big = max(big, d.slices[i].Value)
	}
	d.scale = 1
	if big > 1e300 {
		d.scale = 1 / big
	}
	other, raw := 0.0, 0.0 // scaled (may underflow to 0) and as given
	for _, i := range valid {
		s := d.slices[i]
		if d.folded && !keep[i] {
			other += s.Value * d.scale
			raw = min(raw+s.Value, math.MaxFloat64)
			continue
		}
		d.shown = append(d.shown, s)
	}
	if d.folded {
		label := d.other
		if label == "" {
			label = "Other"
		}
		// Shown values are in the caller's units; one past MaxFloat64
		// is shown as MaxFloat64, but its share is kept in otherScaled.
		d.shown = append(d.shown, Slice{Label: label, Value: raw})
	}
	d.otherScaled = other
	for i, s := range d.shown {
		if d.folded && i == len(d.shown)-1 {
			d.total += other
		} else {
			d.total += s.Value * d.scale
		}
	}
}

func (d *Donut) colorOf(i int, pal *Palette, muted gfx.Color) gfx.Color {
	s := d.shown[i]
	if s.Color != (gfx.Color{}) {
		return s.Color
	}
	if d.folded && i == len(d.shown)-1 {
		return muted // "Other"
	}
	if i < len(pal) {
		return pal[i]
	}
	return muted
}

// valueText is slice i's value as the legend and tooltips show it:
// its share, or its value in SetNumber's format.
func (d *Donut) valueText(i int) string {
	return d.formatValue(i, d.num)
}

// formatValue formats slice i's value with o, or its share as a
// percent when o is nil.
func (d *Donut) formatValue(i int, o *number.Options) string {
	v := d.shown[i].Value
	tag := "en-US"
	if r := d.Root(); r != nil {
		tag = r.Locale().String()
	}
	d.lab.setLocale(tag)
	if o == nil {
		o, v = &donutPercent, d.shareOf(i)
	}
	if f := d.lab.customFormatter(o); f != nil {
		return f.Format(v)
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

// share is v's part of the total shown, 0 to 1.
func (d *Donut) share(v float64) float64 {
	if !(d.total > 0) {
		return 0
	}
	return v * d.scale / d.total
}

// shareOf is slice i's part of the total shown, 0 to 1.
func (d *Donut) shareOf(i int) float64 {
	if d.folded && i == len(d.shown)-1 && d.total > 0 {
		return d.otherScaled / d.total
	}
	return d.share(d.shown[i].Value)
}

// donutPercent is the default value format. Not modified.
var donutPercent = number.Options{Style: "percent", MaximumFractionDigits: number.Int(1)}

// Measure returns the natural size, 280 by 160, within c.
func (d *Donut) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: 280, H: 160})
}

// release drops the laid-out legend. The next Paint places it again, or
// a hit test that comes before it (ready).
func (d *Donut) release() { d.legend, d.painted = nil, false }

// layout places the ring and the legend.
func (d *Donut) layout() {
	if !d.hooked {
		d.hooked = true
		fonthook.OnRelease(d, d.release)
	}
	th := d.Theme()
	f := th.Font(widget.TypeSmall)
	sz := d.Size()
	rtl := d.Direction() == widget.DirRTL
	lh := f.Layout("0", text.Options{}).Height
	d.legend, d.swatch = d.legend[:0], d.swatch[:0]
	lines := make([]*text.Layout, len(d.shown))
	lw := 0.0
	for i, s := range d.shown {
		lines[i] = f.Layout(s.Label+"  "+d.valueText(i), text.Options{MaxWidth: max(1, sz.W/2), Truncate: true, Align: text.AlignLeft})
		lw = max(lw, lines[i].Width)
	}
	legendW := legendSw + 4 + lw
	legendH := float64(len(d.shown)) * (lh + 4)
	side := sz.W-legendW-3*framePad >= sz.H*0.6 || sz.W >= sz.H
	// The ring each place for the legend leaves, and -1 where the
	// legend does not fit there.
	beside, under := -1.0, -1.0
	if legendH <= sz.H && legendW+2*framePad <= sz.W {
		beside = min(sz.W-legendW-3*framePad, sz.H-2*framePad)
	}
	if legendW+2*framePad <= sz.W {
		under = min(sz.W-2*framePad, sz.H-legendH-3*framePad)
	}
	want := max(0, min(minRing, sz.W-2*framePad, sz.H-2*framePad))
	switch {
	case side && beside < want && under >= want:
		side = false
	case !side && under < want && beside >= want:
		side = true
	}
	legend := side && beside >= want || !side && under >= want
	var ring gfx.Rect
	var lx, ly float64
	if !legend {
		ring = gfx.Rect{X: framePad, Y: framePad, W: max(0, sz.W-2*framePad), H: max(0, sz.H-2*framePad)}
		lines = nil
	} else if side {
		ring = gfx.Rect{X: framePad, Y: framePad, W: max(0, sz.W-legendW-3*framePad), H: max(0, sz.H-2*framePad)}
		lx, ly = ring.X+ring.W+framePad, max(framePad, (sz.H-legendH)/2)
		if rtl {
			ring.X = sz.W - framePad - ring.W
			lx = framePad
		}
	} else {
		ring = gfx.Rect{X: framePad, Y: framePad, W: max(0, sz.W-2*framePad), H: max(0, sz.H-legendH-3*framePad)}
		lx, ly = max(framePad, (sz.W-legendW)/2), ring.Y+ring.H+framePad
	}
	dd := min(ring.W, ring.H)
	d.cx, d.cy = ring.X+ring.W/2, ring.Y+ring.H/2
	d.ro = max(0, dd/2)
	d.ri = d.ro * 0.6
	for i, l := range lines {
		y := ly + float64(i)*(lh+4)
		sx, tx := lx, lx+legendSw+4
		if rtl {
			sx, tx = lx+legendW-legendSw, lx+legendW-legendSw-4-l.Width
		}
		d.swatch = append(d.swatch, gfx.Rect{X: sx, Y: y + (lh-legendSw)/2, W: legendSw, H: legendSw})
		d.legend = append(d.legend, placedText{l, tx, y})
	}
	d.painted = true
}

// sliceAngles returns slice i's start and end angles, clockwise from
// the top, with the gap taken off.
func (d *Donut) sliceAngles(i int) (a0, a1 float64) {
	acc := 0.0
	for j := range i {
		acc += d.shareOf(j)
	}
	frac := d.shareOf(i)
	a0 = -math.Pi/2 + acc*2*math.Pi
	a1 = a0 + frac*2*math.Pi
	if len(d.shown) > 1 {
		gap := 2 / max(1, (d.ro+d.ri)/2) // 2 pixels at the middle of the ring
		if a1-a0 > gap {
			a0, a1 = a0+gap/2, a1-gap/2
		} else {
			m := (a0 + a1) / 2
			a0, a1 = m-1e-3, m+1e-3
		}
	}
	return a0, a1
}

// Paint draws the ring, the centre text and the legend.
func (d *Donut) Paint(p *widget.Painter) {
	d.layout()
	th := p.Theme
	pal := paletteFor(d.palette, th)
	if d.ro <= 1 || len(d.shown) == 0 {
		if d.ro > 1 {
			p.StrokeCircle(d.cx, d.cy, d.ro, d.ro-d.ri, th.Border)
		}
	} else {
		for i := range d.shown {
			a0, a1 := d.sliceAngles(i)
			ro := d.ro
			if i == d.hover {
				ro = d.ro
			} else if d.hover >= 0 {
				ro = d.ro - 2
			}
			d.path.Reset()
			d.path.Arc(d.cx, d.cy, ro, a0, a1)
			d.path.Arc(d.cx, d.cy, d.ri, a1, a0)
			d.path.Close()
			p.Canvas.Fill(&d.path, d.colorOf(i, pal, th.TextMuted))
		}
	}
	if l := d.centerLayout(th); l != nil {
		p.DrawLayout(l, d.cx-l.Width/2, d.cy-l.Height/2, th.Text)
	}
	for i, l := range d.legend {
		p.FillRound(d.swatch[i], 2, d.colorOf(i, pal, th.TextMuted))
		c := th.Text
		if d.hover >= 0 && i != d.hover {
			c = th.TextMuted
		}
		p.DrawLayout(l.l, l.x, l.y, c)
	}
	if d.Focused() {
		fw := th.FocusWidth
		p.FocusRing(d.Bounds().Inset(fw), 4)
	}
}

// centerLayout lays the centre text out for the hole: in the small
// type when the label type is too wide, and nil when that is too, as a
// total cut short would read as another number.
func (d *Donut) centerLayout(th *widget.Theme) *text.Layout {
	if d.center == "" {
		return nil
	}
	for _, t := range []widget.TypeRole{widget.TypeLabel, widget.TypeSmall} {
		if l := th.Font(t).Layout(d.center, text.Options{}); l.Width <= d.ri*1.8 {
			return l
		}
	}
	return nil
}

// ready lays the donut out if its slices changed since the last
// paint, so hit tests and keys see the slices shown. It reports false
// when it cannot (no Root yet).
func (d *Donut) ready() bool {
	if !d.painted {
		if d.Root() == nil || d.Theme() == nil {
			return false
		}
		d.layout()
	}
	return true
}

// sliceAt returns the slice under pos (on the ring or its legend
// line), or -1.
func (d *Donut) sliceAt(pos gfx.Point) int {
	if !d.ready() || d.total <= 0 {
		return -1
	}
	for i, l := range d.legend {
		if pos.Y >= l.y && pos.Y < l.y+l.l.Height+4 && pos.X >= min(d.swatch[i].X, l.x) && pos.X <= max(d.swatch[i].X+legendSw, l.x+l.l.Width) {
			return i
		}
	}
	dx, dy := pos.X-d.cx, pos.Y-d.cy
	r := math.Hypot(dx, dy)
	if r < d.ri || r > d.ro {
		return -1
	}
	a := math.Atan2(dy, dx) + math.Pi/2 // clockwise from the top
	if a < 0 {
		a += 2 * math.Pi
	}
	acc := 0.0
	for i := range d.shown {
		acc += d.shareOf(i) * 2 * math.Pi
		if a <= acc {
			return i
		}
	}
	return len(d.shown) - 1
}

// Event handles hovering, the arrow keys, and losing the pointer or
// the focus.
func (d *Donut) Event(e widget.Event) bool {
	switch e := e.(type) {
	case *widget.PointerEvent:
		switch e.Kind {
		case widget.PointerMove:
			if i := d.sliceAt(e.Pos); i >= 0 {
				d.hoverSlice(i, false, e.Pos)
			} else {
				d.clearHover()
			}
			return true
		case widget.PointerLeave:
			if r := d.Root(); r != nil {
				r.Post(func() {
					if !d.kb {
						d.clearHover()
					}
				})
			}
		}
	case *widget.KeyEvent:
		if e.Pressed {
			return d.key(e.Key, e.Mods)
		}
	case *widget.FocusEvent:
		if !e.Focused && d.kb {
			d.clearHover()
		}
		d.Invalidate()
	}
	return false
}

// sliceText is "Label: value" for slice i, with the share when values
// are not shown as shares.
func (d *Donut) sliceText(i int) string {
	t := d.shown[i].Label + ": " + d.valueText(i)
	if d.num != nil {
		t += " (" + d.formatValue(i, nil) + ")"
	}
	return t
}

// hoverSlice shows slice i's tooltip and tells OnHover; a keyboard
// step is also spoken. A pointer move within the slice already hovered
// does nothing while the tooltip is up.
func (d *Donut) hoverSlice(i int, keyboard bool, at gfx.Point) {
	if i == d.hover && !d.kb && !keyboard && tipShown(d) {
		return
	}
	d.hover, d.kb = i, keyboard
	d.Invalidate()
	th := d.Theme()
	pal := paletteFor(d.palette, th)
	rows := []tipRow{{color: d.colorOf(i, pal, th.TextMuted), swatch: true, text: d.sliceText(i)}}
	wr := d.WindowRect()
	pt := gfx.Point{X: wr.X + at.X, Y: wr.Y + at.Y}
	if keyboard {
		a0, a1 := d.sliceAngles(i)
		m := (a0 + a1) / 2
		rr := (d.ro + d.ri) / 2
		pt = gfx.Point{X: wr.X + d.cx + rr*math.Cos(m), Y: wr.Y + d.cy + rr*math.Sin(m)}
	}
	d.tip.set(rows)
	showTip(d, &d.tip, pt, !keyboard)
	if keyboard {
		d.sp.announce(d, joinRows(rows))
	}
	if d.OnHover != nil {
		d.OnHover(i)
	}
}

func (d *Donut) clearHover() {
	if d.hover < 0 {
		return
	}
	d.hover, d.kb = -1, false
	hideTip(d)
	d.Invalidate()
	if d.OnHover != nil {
		d.OnHover(-1)
	}
}

func (d *Donut) key(k window.Key, mods window.Mods) bool {
	n := len(d.shown)
	if mods&(window.ModCtrl|window.ModAlt|window.ModSuper) != 0 || n == 0 || !d.ready() {
		return false
	}
	to := -1
	switch k {
	case window.KeyRight, window.KeyDown:
		to = d.hover + 1
	case window.KeyLeft, window.KeyUp:
		to = d.hover - 1
		if d.hover < 0 {
			to = n - 1
		}
	case window.KeyHome:
		to = 0
	case window.KeyEnd:
		to = n - 1
	case window.KeyEscape:
		if d.hover < 0 {
			return false
		}
		d.clearHover()
		return true
	default:
		return false
	}
	if to >= 0 && to < n && (to != d.hover || !d.kb) {
		d.hoverSlice(to, true, gfx.Point{})
	}
	return true
}

// Access describes the donut as an image (widget.Accessible).
func (d *Donut) Access(ac *widget.AccessContext) {
	ac.Node.Role = a11y.RoleImage
	if d.desc != "" {
		ac.Node.Description = d.desc
		return
	}
	ac.Node.Description = d.Summary()
}

// Summary returns the generated description: "Donut chart, 3 slices.
// Rent: 50%. Food: 30%. Other: 20%." It is English; SetDescription
// replaces it.
func (d *Donut) Summary() string {
	n := len(d.shown)
	if n == 0 {
		return "Donut chart, no data."
	}
	head := "Donut chart, 1 slice"
	if n > 1 {
		head = "Donut chart, " + strconv.Itoa(n) + " slices"
	}
	parts := []string{head}
	if d.center != "" {
		parts = append(parts, d.center)
	}
	for i := range d.shown {
		parts = append(parts, d.sliceText(i))
	}
	return sentence(parts...)
}

// CopyText returns the slices as tab-separated text, as "Copy data"
// puts it on the clipboard: a header row "label", "value", then every
// slice given that has a positive finite value, unfolded, in order.
// Numbers are in Go's shortest form ('g').
func (d *Donut) CopyText() string {
	var b strings.Builder
	b.WriteString("label\tvalue\n")
	for _, s := range d.slices {
		if s.Value > 0 && finite(s.Value) {
			b.WriteString(tsvField(s.Label))
			b.WriteByte('\t')
			b.WriteString(strconv.FormatFloat(s.Value, 'g', -1, 64))
			b.WriteByte('\n')
		}
	}
	return b.String()
}
