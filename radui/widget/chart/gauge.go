package chart

import (
	"math"
	"slices"
	"strconv"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/number"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
)

// Level is how a value reads against thresholds. Each level has a
// colour and may have a word (Threshold.Label), so the state never
// rests on colour alone.
type Level uint8

// Level values.
const (
	LevelNormal  Level = iota // the theme's Accent
	LevelGood                 // the theme's Success
	LevelWarning              // the theme's Warning
	LevelDanger               // the theme's Danger
)

// color is the level's colour in theme th.
func (l Level) color(th *widget.Theme) gfx.Color {
	switch l {
	case LevelGood:
		return th.Success
	case LevelWarning:
		return th.Warning
	case LevelDanger:
		return th.Danger
	}
	return th.Accent
}

// Threshold switches a Gauge to Level from value From up (inclusive).
// Label is shown under the value and spoken, for example "High"; empty
// means no word.
type Threshold struct {
	From  float64
	Level Level
	Label string
}

// GaugeStyle picks a Gauge's shape.
type GaugeStyle uint8

// GaugeStyle values.
const (
	GaugeArc  GaugeStyle = iota // a 270 degree dial open at the bottom
	GaugeRing                   // a full ring starting at the top, like a progress donut
)

// gaugeEase is how long a change of value takes to show.
const gaugeEase = 200 * time.Millisecond

// Gauge shows one value on a range as a dial or ring, with the value as
// text in the middle and the word of the threshold reached under it. A
// change of value eases over 200 ms, or jumps when the Root asks for
// reduced motion. Its natural size is 120 by 120 logical pixels; it
// keeps its shape round in any size.
//
// It is not focusable. To screen readers it is a progress bar with the
// range and value (as a ProgressBar reads), the value's text, and the
// threshold's word as its description.
//
// Use NewGauge. Use it from the UI goroutine.
type Gauge struct {
	widget.Base

	min, max float64
	value    float64 // target
	shown    float64 // eased value drawn
	style    GaugeStyle
	thr      []Threshold
	num      *number.Options
	format   func(float64) string

	stop     func() // running animation
	animRoot *widget.Root
	from     float64
	started  time.Time
	lab      labeler
	path     gfx.Path
}

// NewGauge returns a gauge over min to max showing value. It panics if
// min >= max or either is not finite.
func NewGauge(min, max, value float64) *Gauge {
	g := &Gauge{}
	g.SetRange(min, max)
	g.value = g.clamp(value)
	g.shown = g.value
	return g
}

// Value returns the value shown, after clamping (NaN for none).
func (g *Gauge) Value() float64 { return g.value }

// Range returns the gauge's range.
func (g *Gauge) Range() (min, max float64) { return g.min, g.max }

func (g *Gauge) clamp(v float64) float64 {
	if math.IsNaN(v) {
		return v
	}
	return max(g.min, min(g.max, v))
}

// SetValue changes the value, clamped to the range. NaN shows "-" and
// no fill. The arc eases to it.
func (g *Gauge) SetValue(v float64) {
	v = g.clamp(v)
	if v == g.value || math.IsNaN(v) && math.IsNaN(g.value) {
		return
	}
	g.value = v
	g.animate()
	g.Invalidate()
}

// SetRange changes the range and clamps the value to it. It panics if
// min >= max or either is not finite.
func (g *Gauge) SetRange(min, max float64) {
	if !finite(min) || !finite(max) || min >= max {
		panic("chart: Gauge range must be finite with min < max")
	}
	g.min, g.max = min, max
	g.value, g.shown = g.clamp(g.value), g.clamp(g.shown)
	g.Invalidate()
}

// SetStyle sets the shape. The default is GaugeArc.
func (g *Gauge) SetStyle(s GaugeStyle) { g.style = s; g.Invalidate() }

// SetThresholds sets the levels, copied and sorted by From. Below the
// lowest threshold the level is LevelNormal with no word.
func (g *Gauge) SetThresholds(t []Threshold) {
	g.thr = slices.Clone(t)
	slices.SortStableFunc(g.thr, func(a, b Threshold) int {
		switch {
		case a.From < b.From:
			return -1
		case a.From > b.From:
			return 1
		}
		return 0
	})
	g.Invalidate()
}

// SetNumber sets how the value text is formatted, with intl/number in
// the Root's locale. o is copied. Nil, the default, means decimal with
// up to 1 fraction digit.
func (g *Gauge) SetNumber(o *number.Options) {
	if o != nil {
		c := *o
		o = &c
	}
	g.num = o
	g.lab = labeler{}
	g.Invalidate()
}

// SetFormat sets a function that makes the value text, in place of
// SetNumber's format. Nil removes it.
func (g *Gauge) SetFormat(f func(v float64) string) { g.format = f; g.Invalidate() }

// BindValue shows v's value now and after each change, until unbind is
// called. The gauge does not change v.
func (g *Gauge) BindValue(v *widget.Value[float64]) (unbind func()) {
	g.SetValue(v.Get())
	return v.Subscribe(g.SetValue)
}

// Threshold returns the threshold that value reaches, and false below
// the lowest one or for NaN.
func (g *Gauge) threshold(v float64) (Threshold, bool) {
	var t Threshold
	ok := false
	if math.IsNaN(v) {
		return t, false
	}
	for _, th := range g.thr {
		if v >= th.From {
			t, ok = th, true
		}
	}
	return t, ok
}

// animate eases the drawn value to the target.
func (g *Gauge) animate() {
	r := g.Root()
	if r == nil || r.ReducedMotion() || math.IsNaN(g.value) || math.IsNaN(g.shown) {
		g.stopAnim()
		g.shown = g.value
		return
	}
	g.from = g.shown
	g.started = time.Time{}
	if g.stop != nil && g.animRoot == r {
		return // the running animation picks up the new target
	}
	g.stopAnim() // one on a Root the gauge has left would never run
	g.animRoot = r
	g.stop = r.Animate(func(now time.Time) bool {
		if g.started.IsZero() {
			g.started = now
		}
		t := min(1, float64(now.Sub(g.started))/float64(gaugeEase))
		e := 1 - (1-t)*(1-t)*(1-t) // ease out
		g.shown = g.from + (g.value-g.from)*e
		g.Invalidate()
		if t >= 1 || g.Root() == nil {
			g.shown = g.value
			g.stop = nil
			return false
		}
		return true
	})
}

func (g *Gauge) stopAnim() {
	if g.stop != nil {
		g.stop()
		g.stop = nil
	}
}

// Attached finishes an ease that was running on a Root the gauge has
// left (widget.Attacher): that Root may no longer draw frames.
func (g *Gauge) Attached() {
	if g.stop != nil && g.animRoot != g.Root() {
		g.stopAnim()
		g.shown = g.value
		g.Invalidate()
	}
}

// Measure returns the natural size, 120 by 120, within c.
func (g *Gauge) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: 120, H: 120})
}

// text returns the value's text.
func (g *Gauge) text() string {
	if math.IsNaN(g.value) {
		return "-"
	}
	if g.format != nil {
		return g.format(g.value)
	}
	tag := "en-US"
	if r := g.Root(); r != nil {
		tag = r.Locale().String()
	}
	g.lab.setLocale(tag)
	o := g.num
	if o == nil {
		o = &gaugeNumber
	}
	if f := g.lab.customFormatter(o); f != nil {
		return f.Format(g.value)
	}
	return strconv.FormatFloat(g.value, 'g', 6, 64)
}

// gaugeNumber is the default value format. Not modified.
var gaugeNumber = number.Options{MaximumFractionDigits: number.Int(1)}

// angles returns the start angle and the sweep of the full range, in
// radians clockwise from the positive x axis.
func (g *Gauge) angles() (start, sweep float64) {
	if g.style == GaugeRing {
		return -math.Pi / 2, 2 * math.Pi
	}
	return 0.75 * math.Pi, 1.5 * math.Pi
}

// Paint draws the track, the filled part, the value and the word.
func (g *Gauge) Paint(p *widget.Painter) {
	th := p.Theme
	sz := g.Size()
	d := min(sz.W, sz.H)
	if d <= 2 {
		return
	}
	cx, cy := sz.W/2, sz.H/2
	w := max(2, d*0.1)
	r := d/2 - w/2 - 1
	start, sweep := g.angles()
	if g.style == GaugeArc {
		cy += r * 0.15 // the open bottom leaves room: centre the dial
	}
	st := gfx.StrokeStyle{Width: w, Cap: gfx.RoundCap}
	if g.style == GaugeRing {
		st.Cap = gfx.ButtCap
	}
	g.path.Reset()
	g.path.Arc(cx, cy, r, start, start+sweep)
	p.Canvas.Stroke(&g.path, st, th.Border)
	lvl := LevelNormal
	t, hasT := g.threshold(g.value)
	if hasT {
		lvl = t.Level
	}
	if v := g.shown; !math.IsNaN(v) {
		frac := (v - g.min) / (g.max - g.min)
		if frac > 0 {
			g.path.Reset()
			g.path.Arc(cx, cy, r, start, start+sweep*min(1, frac))
			p.Canvas.Stroke(&g.path, st, lvl.color(th))
		}
	}
	// The value, as large as fits inside the ring, and the word.
	inner := 2 * (r - w/2) * 0.75
	face := th.Font(widget.TypeTitle)
	if d < 80 {
		face = th.Font(widget.TypeBody)
	}
	vl := face.Layout(g.text(), text.Options{MaxWidth: max(1, inner), Truncate: true, Align: text.AlignLeft})
	var wl *text.Layout
	if hasT && t.Label != "" {
		wl = th.Font(widget.TypeSmall).Layout(t.Label, text.Options{MaxWidth: max(1, inner), Truncate: true, Align: text.AlignLeft})
	}
	h := vl.Height
	if wl != nil {
		h += wl.Height
	}
	y := cy - h/2
	p.DrawLayout(vl, cx-vl.Width/2, y, th.Text)
	if wl != nil {
		p.DrawLayout(wl, cx-wl.Width/2, y+vl.Height, th.TextMuted)
	}
}

// Access describes the gauge as a progress bar (widget.Accessible).
func (g *Gauge) Access(ac *widget.AccessContext) {
	ac.Node.Role = a11y.RoleProgressBar
	txt := g.text()
	if t, ok := g.threshold(g.value); ok && t.Label != "" {
		txt += ", " + t.Label
		ac.Node.Description = t.Label
	}
	if math.IsNaN(g.value) {
		ac.Node.Value = &a11y.Value{Min: g.min, Max: g.max, Now: g.min, Text: txt}
		return
	}
	ac.Node.Value = &a11y.Value{Min: g.min, Max: g.max, Now: g.value, Text: txt}
}
