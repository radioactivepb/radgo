package widget

import (
	"math"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// SpinBox is a number field with step buttons. Type a number and press
// Enter (or leave the field), click the arrows (hold to repeat), or use
// Up/Down and Page Up/Down; the scroll wheel steps it while focused.
// Text that is not a number goes back to the value. Enter takes the
// typed number and goes on to what is around the box, such as a
// dialog's default button. Make one with NewSpinBox; the zero SpinBox
// has no field.
//
// By default the number is shown with ASCII digits and a point
// ("1234.5"), and typed text may use a point or a comma as the decimal
// separator. Set LocaleFormat to show and read it in the locale's
// digits, separators and sign placement instead.
//
// Validate and SetError show an error or warning under the box, as on
// a TextField; text that is not a number still just goes back to the
// value.
type SpinBox struct {
	Base
	// Min and Max bound the value; Step is the arrows' step.
	Min, Max float64
	Step     float64 // 0 means 1
	// Decimals is how many digits after the point it shows; values are
	// rounded to it. NewSpinBox rounds its value with Decimals at 0, so
	// set Decimals and then call SetValue to keep a fraction. Values
	// round to at most 15 decimal places; a Decimals above 15 still shows
	// that many digits but rounds as if it were 15.
	Decimals int
	// LocaleFormat shows the value the way the locale writes numbers
	// (digits, decimal and grouping separators, minus sign and its
	// placement, from intl/number) and reads typed text the same way.
	// Plain ASCII input such as "1234.5" or "-3,5" is still accepted,
	// except where it is also a valid grouped number: in a locale that
	// groups with "." (de), "1.234" is read as 1234, not 1.234. Without
	// a Root the locale comes from LC_ALL, LC_NUMERIC or LANG. The zero
	// value keeps the ASCII display.
	LocaleFormat bool
	// Locale is the BCP 47 tag LocaleFormat uses (for example "de-DE" or
	// "ar-EG"). Empty means the Root's locale; an invalid tag is ignored.
	Locale string
	// OnChange, if set, is called when the user changes the value
	// (arrows, keys, typed text on Enter or leaving the box, assistive
	// technology). SetValue does not call it.
	OnChange func(v float64)
	// Validate, if set, checks the value, as TextField.Validate checks
	// text: nil accepts it, a FieldWarning accepts it with a warning,
	// and any other error shows under the box and makes it invalid. It
	// runs when the user changes the value (before OnChange), when
	// SetValue changes it while a message shows, and on Check and
	// ValidateAll. Min and Max are enforced already; Validate is for
	// other rules (an even number, no more than what is in stock).
	Validate func(v float64) error

	field   *TextField
	value   float64
	press   int // +1 or -1 while an arrow is held
	hot     int // arrow under the pointer
	repeat  func()
	wheel   scrollSteps
	invalid bool
	nf      *spinFmt
	vmsg    fieldMsg          // the validation message (SetError)
	bound   bindSlot[float64] // BindValue
}

const spinButtons = 22 // width of the arrow column

// NewSpinBox returns a spin box over [lo, hi] showing v.
func NewSpinBox(lo, hi, v, step float64, onChange func(float64)) *SpinBox {
	s := &SpinBox{Min: lo, Max: hi, Step: step, OnChange: onChange}
	s.field = NewTextField("")
	s.field.spin = s
	s.field.rightPad = spinButtons
	s.field.keyHook = s.key
	s.field.focusHook = func(f bool) {
		if !f {
			s.field.finishComposing()
			blurCheck(s, &s.vmsg, s.commit)
		}
	}
	s.Add(s.field)
	s.value = s.clampValue(v)
	s.show()
	return s
}

// Value returns the value.
func (s *SpinBox) Value() float64 { return s.value }

// SetValue sets the value without calling OnChange. While the spin box
// shows a message, Validate (if set) runs again on the new value.
func (s *SpinBox) SetValue(v float64) {
	old := s.value
	s.value = s.clampValue(v)
	s.show()
	if s.Validate != nil && s.vmsg.err != nil && s.value != old {
		s.SetError(s.Validate(s.value))
	}
}

// BindValue keeps the spin box's value and v in step until unbind: the
// box shows v's value now and whenever it changes (clamped and rounded
// as SetValue does; v keeps what was set), and the user's changes set v
// before OnChange is called. Binding again (or BindValue(nil)) ends the
// previous binding. See Bind.
func (s *SpinBox) BindValue(v *Value[float64]) (unbind func()) {
	return s.bound.bind(v, s.SetValue)
}

// Field returns the text field inside, for its label or tooltip.
func (s *SpinBox) Field() *TextField { return s.field }

func (s *SpinBox) step() float64 {
	if s.Step > 0 {
		return s.Step
	}
	return 1
}

func (s *SpinBox) clampValue(v float64) float64 {
	if math.IsNaN(v) {
		v = s.Min
	}
	lo, hi := min(s.Min, s.Max), max(s.Min, s.Max)
	v = clamp(v, lo, hi)
	// Round to Decimals places only where v*10^Decimals is finite: past
	// that v has no fractional digits left to round. Decimals past 15
	// add no float64 digits, so they are capped there (#220).
	p := math.Pow(10, float64(min(max(0, s.Decimals), 15)))
	if r := math.Round(v*p) / p; !math.IsInf(r, 0) && !math.IsNaN(r) {
		v = clamp(r, lo, hi)
	}
	if v == 0 {
		v = 0 // not -0, which shows as "-0"
	}
	return v
}

func (s *SpinBox) format(v float64) string {
	if s.LocaleFormat {
		if f := s.localeFmt(); f != nil {
			return f.format(v)
		}
	}
	return strconv.FormatFloat(v, 'f', max(0, s.Decimals), 64)
}

func (s *SpinBox) show() {
	s.invalid = false
	if t := s.format(s.value); s.field.Text() != t {
		s.field.ed.setText(t)
	}
	s.Invalidate()
	s.field.accessChanged() // the field's node holds the value
}

func (s *SpinBox) change(v float64) {
	v = s.clampValue(v)
	changed := v != s.value
	s.value = v
	s.show()
	if changed && s.Validate != nil {
		s.SetError(s.Validate(v))
	}
	if changed {
		s.bound.report(v, s.Value, func(v float64) {
			if s.OnChange != nil {
				s.OnChange(v)
			}
		})
	}
}

// commit parses what was typed; text that is not a number goes back to
// the value.
func (s *SpinBox) commit() {
	if s.LocaleFormat {
		if f := s.localeFmt(); f != nil {
			if v, ok := f.parse(s.field.Text()); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
				s.change(v)
				return
			}
		}
	}
	t := strings.TrimSpace(strings.ReplaceAll(s.field.Text(), ",", "."))
	v, err := strconv.ParseFloat(t, 64)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) { // ParseFloat takes "nan" (#198)
		s.show()
		return
	}
	s.change(v)
}

// ThemeChanged follows a change of the Root's locale (Widget).
func (s *SpinBox) ThemeChanged() {
	if s.LocaleFormat && s.field != nil {
		old := s.nf
		if f := s.localeFmt(); f != old && (old == nil || s.field.Text() == old.format(s.value)) {
			s.show()
		}
	}
}

func (s *SpinBox) stepBy(n float64) {
	s.commit()
	s.change(s.value + n*s.step())
	s.field.Select(0, len(s.field.Text()))
}

func (s *SpinBox) key(e *KeyEvent) bool {
	if e.Pressed && (e.Key == window.KeyEnter || e.Key == window.KeyKPEnter) {
		// Not used up: Enter goes on to a dialog's default button.
		s.commit()
		return false
	}
	if !e.Pressed || commandMods(e) {
		return false
	}
	switch e.Key {
	case window.KeyUp:
		s.stepBy(1)
	case window.KeyDown:
		s.stepBy(-1)
	case window.KeyPageUp:
		s.stepBy(10)
	case window.KeyPageDown:
		s.stepBy(-10)
	default:
		return false
	}
	return true
}

// Measure returns the size the SpinBox wants within c (Widget).
func (s *SpinBox) Measure(c Constraints) Size {
	f := MeasureChild(s.field, c.Loosen())
	return c.Clamp(Size{max(c.MinW, 110), f.H + s.vmsg.height(s.Theme())})
}

// Arrange places the SpinBox's children in its bounds (Widget): the
// field takes all of them but the room for a message under it.
func (s *SpinBox) Arrange() {
	r := s.Bounds()
	r.H = s.boxH()
	s.field.SetRect(r)
}

// arrows returns the up and down button rectangles.
func (s *SpinBox) arrows() (up, down gfx.Rect) {
	x := s.rect.W - spinButtons
	if s.rtl() {
		x = 0 // at the end, the left
	}
	bh := s.boxH()
	h := bh / 2
	return gfx.Rect{X: x, Y: 0, W: spinButtons, H: h}, gfx.Rect{X: x, Y: h, W: spinButtons, H: bh - h}
}

func (s *SpinBox) arrowAt(p gfx.Point) int {
	up, down := s.arrows()
	switch {
	case contains(up, p):
		return 1
	case contains(down, p):
		return -1
	}
	return 0
}

// Intercepts takes pointer events over the arrows from the field.
func (s *SpinBox) Intercepts(p gfx.Point) bool { return s.press != 0 || s.arrowAt(p) != 0 }

// PaintOver draws over the SpinBox's children (OverPainter).
func (s *SpinBox) PaintOver(p *Painter) {
	t := p.Theme
	up, down := s.arrows()
	dis := s.Disabled()
	for _, a := range []struct {
		r   gfx.Rect
		dir int
		n   int
	}{{up, 3, 1}, {down, 1, -1}} {
		r := a.r.Inset(2)
		switch {
		case dis:
		case s.press == a.n:
			p.FillRound(r, 3, t.ControlPress)
		case s.hot == a.n:
			p.FillRound(r, 3, t.ControlHover)
		}
		c := t.TextMuted
		if dis || (a.n > 0 && s.value >= max(s.Min, s.Max)) || (a.n < 0 && s.value <= min(s.Min, s.Max)) {
			c = t.TextDisabled
		}
		p.Chevron(r.X+r.W/2, r.Y+r.H/2, 8, a.dir, 1.5, c)
	}
	sep := up.X
	if s.rtl() {
		sep = up.X + up.W - 1
	}
	bh := s.boxH()
	p.Fill(gfx.Rect{X: sep, Y: 5, W: 1, H: bh - 10}, t.Border)
	s.vmsg.paint(p, &s.Base, bh, t.Padding*0.8)
}

func (s *SpinBox) stopRepeat() {
	if s.repeat != nil {
		s.repeat()
		s.repeat = nil
	}
}

func (s *SpinBox) startRepeat(delay time.Duration) {
	r := s.Root()
	if r == nil {
		return
	}
	s.repeat = r.After(delay, func() {
		if s.press == 0 {
			return
		}
		s.stepBy(float64(s.press))
		if s.press != 0 { // OnChange may have hidden or disabled it (#201)
			s.startRepeat(60 * time.Millisecond)
		}
	})
}

// Event handles an input event for the SpinBox and reports whether it used it (Widget).
func (s *SpinBox) Event(e Event) bool {
	pe, ok := e.(*PointerEvent)
	if !ok {
		return false
	}
	switch pe.Kind {
	case PointerMove, PointerEnter:
		if a := s.arrowAt(pe.Pos); a != s.hot {
			s.hot = a
			s.Invalidate()
		}
		return s.press != 0
	case PointerLeave:
		if s.hot != 0 {
			s.hot = 0
			s.Invalidate()
		}
	case PointerDown:
		a := s.arrowAt(pe.Pos)
		if a == 0 || pe.Button != window.ButtonLeft {
			return false
		}
		if r := s.Root(); r != nil {
			r.pressFocus(s.field) // not Focus: no scroll under the pointer
		}
		s.press = a
		s.stepBy(float64(a))
		s.startRepeat(400 * time.Millisecond)
		return true
	case PointerUp, PointerCancel:
		// PointerCancel: the capture ended without a release (hidden,
		// disabled or removed); the repeat must stop (#201, #202).
		if s.press != 0 {
			s.press = 0
			s.stopRepeat()
			s.Invalidate()
			return true
		}
	case PointerScroll:
		if s.field.Focused() && pe.Scroll.Y != 0 {
			if n := s.wheel.take(pe); n != 0 {
				s.stepBy(float64(-n))
			}
			return true
		}
	}
	return false
}

// Spinner is a small spinning arc that says work is in progress. The
// zero Spinner is usable but stopped, and draws nothing until
// SetRunning(true); NewSpinner returns a running one.
type Spinner struct {
	Base
	Size float64 // diameter in logical pixels; 0 means 20
	// running says whether it spins (SetRunning); a stopped spinner
	// draws nothing.
	running  bool
	phase    float64
	stop     func() // the running animation
	animRoot *Root  // the Root it runs on
}

// NewSpinner returns a running spinner.
func NewSpinner() *Spinner { return &Spinner{running: true} }

// SetRunning starts or stops it.
func (s *Spinner) SetRunning(on bool) {
	if on != s.running {
		s.running = on
		s.Invalidate()
		s.animate()
	}
}

// Running reports whether it spins.
func (s *Spinner) Running() bool { return s.running }

// Attached starts the animation if the spinner is running.
func (s *Spinner) Attached() { s.animate() }

// animate starts or stops the animation. It ends by itself while the
// spinner is not shown, so it asks for no frames; Paint, which comes
// when it is shown again, starts it again.
func (s *Spinner) animate() {
	r := s.Root()
	if s.stop != nil && (!s.running || s.animRoot != r) {
		s.stop() // one on a Root the spinner has left may never run
		s.stop = nil
	}
	if !s.running || r == nil || s.stop != nil {
		return
	}
	var last float64
	s.animRoot = r
	s.stop = r.Animate(func(now time.Time) bool {
		if s.Root() != r || !s.running || !shownInTree(s) {
			s.stop = nil
			return false
		}
		t := float64(now.UnixNano()) / 1e9
		if last != 0 {
			s.phase = math.Mod(s.phase+(t-last)*1.2, 1)
		}
		last = t
		s.Invalidate()
		return true
	})
}

func (s *Spinner) diameter() float64 {
	if s.Size > 0 {
		return s.Size
	}
	return 20
}

// Measure returns the size the Spinner wants within c (Widget).
func (s *Spinner) Measure(c Constraints) Size {
	d := s.diameter()
	return c.Clamp(Size{d, d})
}

// Paint draws the Spinner (Widget).
func (s *Spinner) Paint(p *Painter) {
	if !s.running {
		return
	}
	s.animate()
	t := p.Theme
	d := min(s.diameter(), s.rect.W, s.rect.H)
	cx, cy := s.rect.W/2, s.rect.H/2
	w := max(2, d/9)
	r := d/2 - w/2
	p.StrokeCircle(cx, cy, r+w/2, w, t.Border)
	// The arc grows and shrinks as it turns.
	start := s.phase * 2 * math.Pi
	sweep := math.Pi * (0.6 + 0.5*math.Sin(s.phase*2*math.Pi))
	var path gfx.Path
	path.Arc(cx, cy, r, start, start+sweep)
	p.Canvas.Stroke(&path, gfx.StrokeStyle{Width: w, Cap: gfx.RoundCap}, t.Accent)
}
