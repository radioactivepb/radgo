package widget

import (
	"math"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/number"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Slider picks a number in [Min, Max] by dragging a knob along a track,
// or with the arrow keys, Page Up/Down, Home and End. Make one with
// NewSlider; a Slider literal is not focusable.
//
// In a right-to-left layout (Base.Direction) Min is at the right, as
// GTK, Qt, Windows, Material and Apple's guidelines all do, and Left
// raises the value; Up and Page Up always raise it. Pin a slider that
// stands for time going by, such as a media position, to DirLTR with
// SetDirection: those are not mirrored on any platform.
//
// With Axis set to Vertical the slider stands upright, Min at the bottom
// in either direction, as the sliders of an equalizer or a volume mixer.
// The keys are the same. Give it room along its length: a Row stretches
// it to the row's height.
type Slider struct {
	Base
	// Axis is the way the track runs: Horizontal, the zero value, or
	// Vertical.
	//
	// Experimental: new in 1.5, may change in a minor release.
	Axis Axis
	// Min and Max are the ends of the range (Max may be below Min).
	// SetValue clamps to them; changing them does not move the value
	// until it is next set.
	Min, Max float64
	// Step rounds values to multiples of Step from Min; 0 is continuous.
	// Max can be picked even when it is no such multiple.
	// Right, Up and Page Up move the value toward Max, also when Max is
	// below Min.
	Step  float64
	value float64
	// OnChange, if set, is called when the user changes the value (drag,
	// click, keys, assistive technology). SetValue does not call it.
	OnChange func(v float64)
	dragOff  float64
	wheel    scrollSteps
	bound    bindSlot[float64] // BindValue
}

// NewSlider returns a horizontal slider; set Axis for an upright one.
func NewSlider(lo, hi, v float64, onChange func(float64)) *Slider {
	s := &Slider{Min: lo, Max: hi, OnChange: onChange}
	s.value = s.clampValue(v)
	s.SetFocusable(true)
	return s
}

// Value returns the value.
func (s *Slider) Value() float64 { return s.value }

// SetValue sets the value without calling OnChange.
func (s *Slider) SetValue(v float64) {
	v = s.clampValue(v)
	if v != s.value {
		s.value = v
		s.Invalidate()
	}
}

// BindValue keeps the slider's value and v in step until unbind: the
// slider shows v's value now and whenever it changes (clamped and
// rounded as SetValue does; v keeps what was set), and the user's
// changes set v before OnChange is called. Binding again (or
// BindValue(nil)) ends the previous binding. See Bind.
func (s *Slider) BindValue(v *Value[float64]) (unbind func()) {
	return s.bound.bind(v, s.SetValue)
}

func (s *Slider) clampValue(v float64) float64 {
	if math.IsNaN(v) {
		v = s.Min
	}
	// Not rounded at or past Max, which End, a drag to the end and a
	// last step reach even when it is off the grid.
	if past := v >= s.Max && s.Max >= s.Min || v <= s.Max && s.Max < s.Min; s.Step > 0 && !past {
		v = s.Min + math.Round((v-s.Min)/s.Step)*s.Step
	}
	return clamp(v, min(s.Min, s.Max), max(s.Min, s.Max))
}

func (s *Slider) change(v float64) {
	v = s.clampValue(v)
	if v != s.value {
		s.value = v
		s.Invalidate()
		s.bound.report(v, s.Value, func(v float64) {
			if s.OnChange != nil {
				s.OnChange(v)
			}
		})
	}
}

const knobR = 8

// Measure returns the size the Slider wants within c (Widget).
func (s *Slider) Measure(c Constraints) Size {
	across := s.Theme().ControlHeight - 6
	if s.Axis == Vertical {
		return c.Clamp(Size{across, max(c.MinH, 120)})
	}
	return c.Clamp(Size{max(c.MinW, 120), across})
}

func (s *Slider) frac() float64 {
	if s.Max == s.Min {
		return 0
	}
	return (s.value - s.Min) / (s.Max - s.Min)
}

func (s *Slider) knobX() float64 {
	x := knobR + s.frac()*(s.rect.W-2*knobR)
	if s.rtl() {
		return s.rect.W - x
	}
	return x
}

// knobPos is the knob's place along the track, in widget coordinates: x,
// or, upright, y.
func (s *Slider) knobPos() float64 {
	if s.Axis == Vertical {
		return s.rect.H - knobR - s.frac()*(s.rect.H-2*knobR)
	}
	return s.knobX()
}

// along is p's coordinate along the track.
func (s *Slider) along(p gfx.Point) float64 {
	if s.Axis == Vertical {
		return p.Y
	}
	return p.X
}

// Overflows reports that the Slider draws outside its rectangle (Overflower).
func (s *Slider) Overflows() bool { return true }

// Paint draws the Slider (Widget).
func (s *Slider) Paint(p *Painter) {
	t := p.Theme
	kx, cy := s.knobX(), s.rect.H/2
	track := gfx.Rect{X: knobR, Y: cy - 2, W: s.rect.W - 2*knobR, H: 4}
	if s.Axis == Vertical {
		kx, cy = s.rect.W/2, s.knobPos()
		track = gfx.Rect{X: kx - 2, Y: knobR, W: 4, H: s.rect.H - 2*knobR}
	}
	p.FillRound(track, 2, t.BorderStrong)
	accent := t.Accent
	if s.Disabled() {
		accent = Mix(t.Accent, t.Window, 0.55)
	}
	fill := gfx.Rect{X: track.X, Y: track.Y, W: kx - track.X, H: 4} // from Min to the knob
	switch {
	case s.Axis == Vertical:
		fill = gfx.Rect{X: track.X, Y: cy, W: 4, H: track.Y + track.H - cy}
	case s.rtl():
		fill = gfx.Rect{X: kx, Y: track.Y, W: track.X + track.W - kx, H: 4}
	}
	p.FillRound(fill, 2, accent)
	p.FillCircle(kx, cy+1, knobR, t.Shadow.WithAlpha(t.Shadow.A/2))
	p.FillCircle(kx, cy, knobR, t.Control)
	p.StrokeCircle(kx, cy, knobR, 1, t.BorderStrong)
	if s.pressed || s.hovered {
		p.FillCircle(kx, cy, knobR-4, accent)
	}
	if s.focused && s.Root().WindowFocused() {
		p.StrokeCircle(kx, cy, knobR+t.FocusWidth, t.FocusWidth, t.Accent.WithAlpha(170))
	}
}

// valueAt is the value at x along the track (see along).
func (s *Slider) valueAt(x float64) float64 {
	w := s.rect.W - 2*knobR
	if s.Axis == Vertical {
		w = s.rect.H - 2*knobR
	}
	if w <= 0 {
		return s.Min
	}
	f := clamp((x-knobR)/w, 0, 1)
	if s.Axis == Vertical || s.rtl() {
		f = 1 - f
	}
	return s.Min + f*(s.Max-s.Min)
}

// Event handles an input event for the Slider and reports whether it used it (Widget).
func (s *Slider) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerDown:
			if e.Button != window.ButtonLeft {
				return false
			}
			x, kx := s.along(e.Pos), s.knobPos()
			if math.Abs(x-kx) <= knobR {
				s.dragOff = x - kx // grab the knob where it was hit
			} else {
				s.dragOff = 0
				s.change(s.valueAt(x))
			}
			return true
		case PointerMove:
			if s.pressed {
				s.change(s.valueAt(s.along(e.Pos) - s.dragOff))
				return true
			}
		case PointerUp:
			return true
		case PointerScroll:
			if s.focused {
				y := e.Scroll.Y
				if s.Step > 0 {
					// Less than a step would be rounded away: a
					// touchpad's small deltas add up to whole steps, and
					// a part of a wheel notch is a step.
					if e.Precise {
						y = float64(s.wheel.take(e))
					} else if y != 0 && math.Abs(y) < 1 {
						y = math.Copysign(1, y)
					}
				}
				if y != 0 {
					s.nudge(-y)
				}
				return true
			}
		}
	case *KeyEvent:
		if !e.Pressed || commandMods(e) {
			return false
		}
		switch s.visualKey(e.Key) {
		case window.KeyRight, window.KeyUp:
			s.nudge(1)
		case window.KeyLeft, window.KeyDown:
			s.nudge(-1)
		case window.KeyPageUp:
			s.nudge(10)
		case window.KeyPageDown:
			s.nudge(-10)
		case window.KeyHome:
			s.change(s.Min)
		case window.KeyEnd:
			s.change(s.Max)
		default:
			return false
		}
		return true
	}
	return false
}

// nudge moves the value by n key steps, toward Max for a positive n.
func (s *Slider) nudge(n float64) {
	v, st := s.value, s.keyStep()
	if n < 0 && s.Step > 0 && v == s.Max {
		// A Max off the grid counts as the grid point past it, so a
		// step down reaches the last one before Max.
		v = s.Min + math.Ceil((s.Max-s.Min)/st-1e-9)*st
	}
	s.change(v + n*st)
}

func (s *Slider) keyStep() float64 {
	if s.Step > 0 {
		// Toward Max, like the unstepped step below, also when Max is
		// below Min (#197).
		return math.Copysign(s.Step, s.Max-s.Min)
	}
	return (s.Max - s.Min) / 100
}

// ProgressBar shows how much of a task is done. Where that is not
// known, a negative value (NewProgressBar(0), then SetValue(-1)) makes
// it indeterminate: a moving mark. The zero ProgressBar is usable and
// shows 0. In a right-to-left layout (Base.Direction) it fills from the
// right. ShowPercent writes the share done after it.
type ProgressBar struct {
	Base
	// ShowPercent writes the share done, as "40%" in the locale's way,
	// after the bar; an indeterminate bar shows none. Set it before the
	// bar is shown, or call Relayout after.
	//
	// Experimental: new in 1.5, may change in a minor release.
	ShowPercent bool
	pct         *number.Formatter
	pctTag      string

	value    float64 // 0..1, or negative for indeterminate
	phase    float64
	stop     func() // the running animation
	animRoot *Root  // the Root it runs on
}

// NewProgressBar returns a bar at v, clamped to 0 to 1.
func NewProgressBar(v float64) *ProgressBar {
	return &ProgressBar{value: clamp(v, 0, 1)}
}

// SetValue sets the fraction done; a negative value makes the bar
// indeterminate (animated).
func (b *ProgressBar) SetValue(v float64) {
	if v < 0 {
		v = -1
	} else {
		v = clamp(v, 0, 1)
	}
	if v == b.value {
		return
	}
	b.value = v
	b.Invalidate()
	b.animate()
}

// Value returns the fraction done, or -1 when indeterminate.
func (b *ProgressBar) Value() float64 { return b.value }

// Attached starts the indeterminate animation if needed.
func (b *ProgressBar) Attached() { b.animate() }

func (b *ProgressBar) animate() {
	r := b.Root()
	if b.stop != nil && (b.value >= 0 || b.animRoot != r) {
		b.stop() // one on a Root the bar has left may never run
		b.stop = nil
	}
	if b.value >= 0 || r == nil || b.stop != nil {
		return
	}
	var last float64
	b.animRoot = r
	b.stop = r.Animate(func(now time.Time) bool {
		if b.Root() != r || b.value >= 0 {
			b.stop = nil
			return false
		}
		t := float64(now.UnixNano()) / 1e9
		if last != 0 {
			b.phase = math.Mod(b.phase+(t-last)*0.8, 1)
		}
		last = t
		b.Invalidate()
		return true
	})
}

// Measure returns the size the ProgressBar wants within c (Widget).
func (b *ProgressBar) Measure(c Constraints) Size {
	h := 6.0
	if t := b.Theme(); b.ShowPercent && t != nil {
		h = t.Body().Metrics().LineHeight()
	}
	return c.Clamp(Size{max(c.MinW, 120), h})
}

// percent writes v, a share of 1, in whole percent, never rounded up:
// "100%" means done.
func (b *ProgressBar) percent(v float64) string {
	tag := resolveLocale("", b.Root(), "LC_NUMERIC").String()
	if b.pct == nil || b.pctTag != tag {
		f, err := plainNumber(tag, number.Options{Style: "percent"})
		if err != nil {
			f, _ = plainNumber("en", number.Options{Style: "percent"})
		}
		b.pct, b.pctTag = f, tag
	}
	return b.pct.Format(math.Floor(v*100+1e-7) / 100)
}

// Paint draws the ProgressBar (Widget).
func (b *ProgressBar) Paint(p *Painter) {
	t := p.Theme
	r := b.Bounds()
	whole := r
	r.Y, r.H = (r.H-6)/2, 6
	if b.ShowPercent {
		// The room of "100%" at the end, kept while indeterminate too,
		// so the bar does not change length.
		face := t.Body()
		tw := min(face.Advance(b.percent(1)), whole.W)
		r.W = max(0, r.W-tw-8)
		box := gfx.Rect{X: whole.W - tw, W: tw}
		if b.rtl() {
			r, box = mirrorX(r, whole.W), mirrorX(box, whole.W)
		}
		if b.value >= 0 {
			s := b.percent(b.value)
			x := box.X + box.W - face.Advance(s) // numbers end in line
			if b.rtl() {
				x = box.X
			}
			p.DrawText(face, s, x, (whole.H-face.Metrics().LineHeight())/2, t.TextMuted)
		}
	}
	p.FillRound(r, 3, t.Border)
	// Right to left the bar fills from the right.
	mx := func(g gfx.Rect) gfx.Rect {
		if b.rtl() {
			return mirrorX(g, r.X*2+r.W)
		}
		return g
	}
	if b.value >= 0 {
		p.FillRound(mx(gfx.Rect{X: r.X, Y: r.Y, W: r.W * b.value, H: r.H}), 3, t.Accent)
		return
	}
	w := r.W * 0.3
	x := -w + b.phase*(r.W+w)
	seg := gfx.Rect{X: max(x, 0), Y: r.Y, W: min(x+w, r.W) - max(x, 0), H: r.H}
	p.FillRound(mx(seg), 3, t.Accent)
}

// Separator is a thin line between groups of widgets. The zero
// Separator is usable: a horizontal line.
type Separator struct {
	Base
	Axis Axis // Horizontal draws a horizontal line (use in columns)
}

// NewSeparator returns a horizontal separator.
func NewSeparator() *Separator { return &Separator{} }

// Measure returns the size the Separator wants within c (Widget).
func (s *Separator) Measure(c Constraints) Size {
	if s.Axis == Horizontal {
		return c.Clamp(Size{0, 9})
	}
	return c.Clamp(Size{9, 0})
}

// Paint draws the Separator (Widget).
func (s *Separator) Paint(p *Painter) {
	t := p.Theme
	if s.Axis == Horizontal {
		p.Fill(gfx.Rect{X: 0, Y: math.Floor(s.rect.H / 2), W: s.rect.W, H: 1}, t.Border)
	} else {
		p.Fill(gfx.Rect{X: math.Floor(s.rect.W / 2), Y: 0, W: 1, H: s.rect.H}, t.Border)
	}
}

// PaintsHover reports that the widget paints its hover state.
func (s *Slider) PaintsHover() bool { return true }
