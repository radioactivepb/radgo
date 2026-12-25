package widget

import (
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/intl/datetime"
	"git.radon.win/radon/radgo/radlib/unicode/bidi"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// TimePicker is a field for a time of day: hour and minute (and, with
// Seconds, second) fields, plus AM/PM where the locale writes the
// 12-hour clock, in the locale's order, digits and separators (from
// radlib's intl/datetime: "1:05 PM" in en-US, "13:05" in de-DE,
// "١:٠٥ م" in ar-EG). It sits beside DatePicker. Make one with
// NewTimePicker; the zero TimePicker is not usable.
//
// It is one Tab stop. Left and Right choose a field, Up and Down step
// it (wrapping, without carrying into the next field), Home and End
// go to its first and last value, and typing digits sets it, moving on
// once the field is full; a letter picks AM or PM by its first letter.
// A click chooses the field under the pointer; the arrow buttons at
// the end, and the scroll wheel while focused, step the chosen field.
//
// The time keeps the date, location and sub-second part it was given
// (NewTimePicker, SetTime); only the hour, minute and second change.
// On a day when the clock jumps (a daylight saving change), a time that
// does not exist is moved as time.Date moves it; stepping skips the
// missing hour, so a step always changes the time shown. In an hour
// that comes twice, a change keeps the time's zone offset, so a step of
// the minutes moves by a minute in either of the two.
//
// In a right-to-left layout (Base.Direction) the time is laid out right
// to left, Left and Right still follow the screen, and the arrows are
// at the left. To screen readers it is a group (named by Label, or a
// form label) of spin buttons, one per field, named by Strings.Hour,
// Minute, Second and DayPeriod; the chosen one has the focus.
//
// New in 0.3.
type TimePicker struct {
	Base
	// OnChange, if set, is called with the new time when the user
	// changes it. SetTime does not call it.
	OnChange func(t time.Time)
	// Seconds adds a field for the seconds. Call Relayout after
	// changing it.
	Seconds bool
	// Locale is the BCP 47 tag whose clock (12 or 24 hours), order,
	// digits and separators the picker follows (for example "de-DE");
	// empty means the Root's locale. Call Relayout after changing it.
	Locale string

	t     time.Time
	cur   int // the chosen field (an index into segs), or -1
	typed int // the digits typed into the chosen field so far
	ntyp  int // how many digits were typed, 0 for none
	press int // +1 or -1 while an arrow button is held
	hot   int // the arrow under the pointer
	wheel scrollSteps
	fm    *timeFormat
	bound bindSlot[time.Time] // BindTime
}

// timeSeg kinds.
const (
	segLiteral = iota
	segHour
	segMinute
	segSecond
	segPeriod
)

// timeSeg is one part of the shown time.
type timeSeg struct {
	kind int
	lit  string // segLiteral's text
}

// timeFormat is what the picker takes from the locale.
type timeFormat struct {
	key    string // the locale and Seconds it is for
	segs   []timeSeg
	hc     string        // the hour cycle: h11, h12, h23 or h24
	hours  [24]string    // the hour field's text for each hour
	mins   [60]string    // the minute and second fields' text for each value
	period [2]string     // AM and PM
	digits map[rune]rune // the locale's digits -> ASCII
}

// twelve reports whether the format has a 12-hour clock.
func (f *timeFormat) twelve() bool { return f.hc == "h11" || f.hc == "h12" }

// newTimeFormat learns the format of tag from intl/datetime by
// formatting the hours, minutes and day periods and picking the parts.
func newTimeFormat(tag string, seconds bool) *timeFormat {
	// The locale's own short and medium time patterns ("HH:mm" in de,
	// "H:mm" in ja, "h:mm a" in en-US), not a skeleton, which would
	// lose a leading zero the locale writes.
	o := datetime.Options{TimeStyle: "short", TimeZone: "UTC"}
	if seconds {
		o.TimeStyle = "medium"
	}
	df, err := datetime.New(tag, o)
	if err != nil {
		df, _ = datetime.New("en", o)
	}
	f := &timeFormat{key: tag, hc: df.Resolved().HourCycle, digits: map[rune]rune{}}
	at := func(h, m int) []datetime.Part {
		return df.FormatToParts(time.Date(2000, 1, 1, h, m, m, 0, time.UTC))
	}
	part := func(ps []datetime.Part, typ string) string {
		for _, p := range ps {
			if p.Type == typ {
				return stripBidi(p.Value)
			}
		}
		return ""
	}
	for _, p := range at(13, 5) {
		switch p.Type {
		case "hour":
			f.segs = append(f.segs, timeSeg{kind: segHour})
		case "minute":
			f.segs = append(f.segs, timeSeg{kind: segMinute})
		case "second":
			f.segs = append(f.segs, timeSeg{kind: segSecond})
		case "dayPeriod":
			f.segs = append(f.segs, timeSeg{kind: segPeriod})
		default:
			lit := stripBidi(p.Value)
			if n := len(f.segs); n > 0 && f.segs[n-1].kind == segLiteral {
				f.segs[n-1].lit += lit
			} else if lit != "" {
				f.segs = append(f.segs, timeSeg{kind: segLiteral, lit: lit})
			}
		}
	}
	for h := range 24 {
		f.hours[h] = part(at(h, 0), "hour")
	}
	for m := range 60 {
		f.mins[m] = part(at(0, m), "minute")
	}
	f.period = [2]string{part(at(1, 0), "dayPeriod"), part(at(13, 0), "dayPeriod")}
	for d := range 10 {
		if r, _ := utf8.DecodeLastRuneInString(f.mins[d]); r != utf8.RuneError {
			f.digits[r] = rune('0' + d)
		}
	}
	return f
}

// NewTimePicker returns a picker showing t's time of day; a zero t
// shows midnight.
func NewTimePicker(t time.Time, onChange func(t time.Time)) *TimePicker {
	p := &TimePicker{t: t, OnChange: onChange, cur: -1}
	p.SetFocusable(true)
	return p
}

// Time returns the time.
func (p *TimePicker) Time() time.Time { return p.t }

// SetTime shows t's time of day without calling OnChange.
func (p *TimePicker) SetTime(t time.Time) {
	p.t = t
	p.ntyp = 0
	p.Invalidate()
	p.accessChanged()
}

// BindTime keeps the time and v in step until unbind: the picker shows
// v's time now and whenever it changes, and the user's changes set v
// before OnChange is called. Make v with NewValueFunc(t,
// time.Time.Equal). Binding again (or BindTime(nil)) ends the previous
// binding. See Bind.
func (p *TimePicker) BindTime(v *Value[time.Time]) (unbind func()) {
	return p.bound.bind(v, func(t time.Time) {
		if !t.Equal(p.t) {
			p.SetTime(t)
		}
	})
}

// format returns the locale's time format, made again when the locale
// or Seconds changed.
func (p *TimePicker) format() *timeFormat {
	tag := resolveLocale(p.Locale, p.Root(), "LC_TIME").String()
	key := tag
	if p.Seconds {
		key += " s"
	}
	if p.fm == nil || p.fm.key != key {
		p.fm = newTimeFormat(tag, p.Seconds)
		p.fm.key = key
		if p.cur >= len(p.fm.segs) || p.cur >= 0 && p.fm.segs[p.cur].kind == segLiteral {
			p.cur = -1
		}
	}
	return p.fm
}

// ThemeChanged drops the format, as the locale may have changed.
func (p *TimePicker) ThemeChanged() { p.fm = nil }

// segText returns the text of segment i for the time.
func (p *TimePicker) segText(fm *timeFormat, i int) string {
	s := fm.segs[i]
	switch s.kind {
	case segHour:
		return fm.hours[p.t.Hour()]
	case segMinute:
		return fm.mins[p.t.Minute()]
	case segSecond:
		return fm.mins[p.t.Second()]
	case segPeriod:
		return fm.period[p.t.Hour()/12]
	}
	return s.lit
}

// Text returns the time as the picker shows it.
func (p *TimePicker) Text() string {
	fm := p.format()
	var b strings.Builder
	for i := range fm.segs {
		b.WriteString(p.segText(fm, i))
	}
	return b.String()
}

// fields returns the indexes of the segments that are fields, in
// reading order.
func (fm *timeFormat) fields() []int {
	var out []int
	for i, s := range fm.segs {
		if s.kind != segLiteral {
			out = append(out, i)
		}
	}
	return out
}

// active returns the chosen segment, the first field when none is.
func (p *TimePicker) active() int {
	fm := p.format()
	if p.cur >= 0 && p.cur < len(fm.segs) && fm.segs[p.cur].kind != segLiteral {
		return p.cur
	}
	if f := fm.fields(); len(f) > 0 {
		return f[0]
	}
	return -1
}

// rangeOf returns the values field kind takes and the value it shows
// now, in the field's own numbers: 1 to 12 for a 12-hour hour, 0 or 1
// for the day period.
func (p *TimePicker) rangeOf(kind int) (lo, hi, now int) {
	fm := p.format()
	switch kind {
	case segHour:
		h := p.t.Hour()
		switch fm.hc {
		case "h12":
			return 1, 12, (h+11)%12 + 1
		case "h11":
			return 0, 11, h % 12
		case "h24":
			return 1, 24, (h+23)%24 + 1
		}
		return 0, 23, h
	case segMinute:
		return 0, 59, p.t.Minute()
	case segSecond:
		return 0, 59, p.t.Second()
	case segPeriod:
		return 0, 1, p.t.Hour() / 12
	}
	return 0, 0, 0
}

// setField sets field kind to v (its own numbers, within rangeOf) as
// the user's change.
func (p *TimePicker) setField(kind, v int) {
	fm := p.format()
	t := p.t
	h, m, s := t.Hour(), t.Minute(), t.Second()
	switch kind {
	case segHour:
		switch {
		case fm.twelve():
			h = v%12 + 12*(h/12)
		default:
			h = v % 24
		}
	case segMinute:
		m = v
	case segSecond:
		s = v
	case segPeriod:
		h = h%12 + 12*v
	}
	nt := wallTime(t, h, m, s)
	if nt.Equal(p.t) && nt.Location() == p.t.Location() {
		return
	}
	p.t = nt
	p.Invalidate()
	p.accessChanged()
	p.bound.report(nt, p.Time, func(t time.Time) {
		if p.OnChange != nil {
			p.OnChange(t)
		}
	})
}

// wallTime returns t with its clock set to h:m:s. In an hour that the
// clock shows twice (the end of daylight saving time), it stays on the
// side t is on: t's zone offset is kept where that gives this clock
// time, and time.Date decides where it does not.
func wallTime(t time.Time, h, m, s int) time.Time {
	y, mo, d := t.Date()
	_, off := t.Zone()
	same := time.Date(y, mo, d, h, m, s, t.Nanosecond(), time.UTC).Add(-time.Duration(off) * time.Second).In(t.Location())
	if sy, smo, sd := same.Date(); sy == y && smo == mo && sd == d && same.Hour() == h && same.Minute() == m && same.Second() == s {
		return same
	}
	return time.Date(y, mo, d, h, m, s, t.Nanosecond(), t.Location())
}

// stepField moves the chosen field by d, wrapping.
func (p *TimePicker) stepField(d int) {
	i := p.active()
	if i < 0 {
		return
	}
	p.cur, p.ntyp = i, 0
	kind := p.format().segs[i].kind
	lo, hi, now := p.rangeOf(kind)
	n := hi - lo + 1
	// A value that does not exist (the hour skipped on a daylight
	// saving change day) can come back from time.Date as the time
	// already shown: keep going the same way, at most one full turn,
	// so a step skips it instead of sticking (#296).
	for k := 1; k < n; k++ {
		old := p.t
		p.setField(kind, lo+((now-lo+k*d)%n+n)%n)
		if !p.t.Equal(old) {
			break
		}
	}
	p.Invalidate()
}

// moveField chooses the field next to the chosen one on screen: to its
// right for d > 0, its left for d < 0.
func (p *TimePicker) moveField(d int) {
	fm := p.format()
	cur := p.active()
	if cur < 0 {
		return
	}
	rects := p.segRects()
	best, bestX := -1, 0.0
	cx := rects[cur].X
	for _, i := range fm.fields() {
		x := rects[i].X
		if (d > 0 && x > cx || d < 0 && x < cx) && (best < 0 || d > 0 && x < bestX || d < 0 && x > bestX) {
			best, bestX = i, x
		}
	}
	if best >= 0 {
		p.cur, p.ntyp = best, 0
		p.Invalidate()
		p.accessChanged()
	}
}

// typeDigit takes digit d typed into the chosen field.
func (p *TimePicker) typeDigit(d int) {
	i := p.active()
	if i < 0 {
		return
	}
	p.cur = i
	kind := p.format().segs[i].kind
	lo, hi, _ := p.rangeOf(kind)
	if kind == segPeriod {
		return
	}
	v := d
	if p.ntyp > 0 && p.typed*10+d <= hi {
		v = p.typed*10 + d
		p.ntyp++
	} else {
		p.ntyp = 1
	}
	p.typed = v
	if v >= lo {
		p.setField(kind, v)
	}
	// Full when a second digit could not follow.
	if p.ntyp >= 2 || v*10 > hi {
		p.ntyp = 0
		if v >= lo {
			p.nextField()
		}
	}
	p.Invalidate()
}

// nextField chooses the field after the chosen one in reading order
// (the order of the format, whatever the screen shows), if any.
func (p *TimePicker) nextField() {
	f := p.format().fields()
	for k, i := range f {
		if i == p.cur && k+1 < len(f) {
			p.cur = f[k+1]
			p.accessChanged()
			return
		}
	}
}

// typePeriod picks AM or PM by the first letter of s, if the chosen
// field is the day period.
func (p *TimePicker) typePeriod(s string) bool {
	i := p.active()
	fm := p.format()
	if i < 0 || fm.segs[i].kind != segPeriod {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	for v, name := range fm.period {
		if f, _ := utf8.DecodeRuneInString(name); f != utf8.RuneError && unicode.ToLower(f) == unicode.ToLower(r) {
			p.setField(segPeriod, v)
			return true
		}
	}
	return false
}

// timePickerArrows is the width of the arrow buttons.
const timePickerArrows = 22.0

// layout lays the time out, right to left in a right-to-left layout,
// and returns it with the byte offset each segment starts at.
func (p *TimePicker) layout() (*text.Layout, []int) {
	fm := p.format()
	starts := make([]int, len(fm.segs)+1)
	var b strings.Builder
	for i := range fm.segs {
		starts[i] = b.Len()
		b.WriteString(p.segText(fm, i))
	}
	starts[len(fm.segs)] = b.Len()
	o := text.Options{}
	if p.rtl() {
		o.Dir = bidi.RightToLeft
	}
	return p.Theme().Body().Layout(b.String(), o), starts
}

// textBox is where the time is drawn: the box less its padding and
// the arrows.
func (p *TimePicker) textBox() gfx.Rect {
	t := p.Theme()
	r := gfx.Rect{X: t.Padding, W: max(1, p.rect.W-2*t.Padding-timePickerArrows), H: p.rect.H}
	if p.rtl() {
		r.X = timePickerArrows + t.Padding
	}
	return r
}

// textX is the x of the laid out time's left edge: it starts at the
// box's start edge.
func (p *TimePicker) textX(lay *text.Layout) float64 {
	b := p.textBox()
	if p.rtl() {
		return b.X + b.W - lay.Width
	}
	return b.X
}

// segRects returns each segment's rectangle in the picker, from the
// glyphs that show it: caret positions are ambiguous where the
// direction changes (Arabic digits in a right-to-left time).
func (p *TimePicker) segRects() []gfx.Rect { return p.segRectsOf(p.layout()) }

// segRectsOf is segRects for a layout already made.
func (p *TimePicker) segRectsOf(lay *text.Layout, starts []int) []gfx.Rect {
	x0 := p.textX(lay)
	y := (p.rect.H - lay.Height) / 2
	out := make([]gfx.Rect, len(starts)-1)
	lo := make([]float64, len(out))
	hi := make([]float64, len(out))
	for i := range out {
		lo[i], hi[i] = math.Inf(1), math.Inf(-1)
	}
	for _, ln := range lay.Lines {
		for _, run := range ln.Runs {
			for _, g := range run.Glyphs {
				// The segment holding the glyph's first byte.
				k := sort.SearchInts(starts, g.Cluster+1) - 1
				if k < 0 || k >= len(out) {
					continue
				}
				x := ln.X + run.X + g.X
				lo[k], hi[k] = min(lo[k], x), max(hi[k], x+g.Advance)
			}
		}
	}
	for i := range out {
		if lo[i] > hi[i] { // no glyphs: an empty segment
			lo[i], hi[i] = 0, 0
		}
		out[i] = gfx.Rect{X: x0 + lo[i], Y: y, W: hi[i] - lo[i], H: lay.Height}
	}
	return out
}

// arrows returns the up and down arrow buttons.
func (p *TimePicker) arrows() (up, down gfx.Rect) {
	x := p.rect.W - timePickerArrows
	if p.rtl() {
		x = 0
	}
	h := p.rect.H / 2
	return gfx.Rect{X: x, W: timePickerArrows, H: h}, gfx.Rect{X: x, Y: h, W: timePickerArrows, H: p.rect.H - h}
}

func (p *TimePicker) arrowAt(pt gfx.Point) int {
	up, down := p.arrows()
	switch {
	case contains(up, pt):
		return 1
	case contains(down, pt):
		return -1
	}
	return 0
}

// Measure returns the size the TimePicker wants within c (Widget): as
// wide as the widest time, so it does not change size as the time does.
func (p *TimePicker) Measure(c Constraints) Size {
	t := p.Theme()
	fm := p.format()
	f := t.Body()
	w := 0.0
	for _, s := range fm.segs {
		var opts []string
		switch s.kind {
		case segHour:
			opts = fm.hours[:]
		case segMinute, segSecond:
			opts = fm.mins[:]
		case segPeriod:
			opts = fm.period[:]
		default:
			opts = []string{s.lit}
		}
		m := 0.0
		for _, o := range opts {
			m = max(m, f.Advance(o))
		}
		w += m
	}
	return c.Clamp(Size{w + 2*t.Padding + timePickerArrows + 4, t.ControlHeight})
}

// Paint draws the TimePicker (Widget).
func (p *TimePicker) Paint(pt *Painter) {
	t := pt.Theme
	r := p.Bounds()
	focused := p.focused && p.Root().WindowFocused()
	bg, border := t.Field, t.BorderStrong
	if p.Disabled() {
		bg, border = Mix(t.Field, t.Window, 0.6), t.Border
	} else if focused {
		border = t.Accent
	} else if p.hovered {
		border = Mix(t.BorderStrong, t.Text, 0.25)
	}
	pt.FillRound(r, t.Radius, bg)
	pt.StrokeRound(r, t.Radius, t.BorderWidth, border)
	if focused {
		pt.StrokeRound(r, t.Radius, t.FocusWidth, t.Accent.WithAlpha(110))
	}
	col := t.Text
	if p.Disabled() {
		col = t.TextDisabled
	}
	lay, starts := p.layout()
	if focused {
		if i := p.active(); i >= 0 {
			sr := p.segRectsOf(lay, starts)[i]
			pt.FillRound(sr.Inset(-2), 3, t.Selection)
		}
	}
	pt.Save()
	pt.Clip(p.textBox().Inset(-3))
	pt.DrawLayout(lay, p.textX(lay), (r.H-lay.Height)/2, col)
	pt.Restore()
	up, down := p.arrows()
	for _, a := range []struct {
		r   gfx.Rect
		dir int
		n   int
	}{{up, 3, 1}, {down, 1, -1}} {
		ar := a.r.Inset(2)
		switch {
		case p.Disabled():
		case p.press == a.n:
			pt.FillRound(ar, 3, t.ControlPress)
		case p.hot == a.n:
			pt.FillRound(ar, 3, t.ControlHover)
		}
		c := t.TextMuted
		if p.Disabled() {
			c = t.TextDisabled
		}
		pt.Chevron(ar.X+ar.W/2, ar.Y+ar.H/2, 8, a.dir, 1.5, c)
	}
}

// PaintsHover reports that the picker draws its hover state.
func (p *TimePicker) PaintsHover() bool { return true }

// Event handles an input event for the TimePicker and reports whether it used it (Widget).
func (p *TimePicker) Event(e Event) bool {
	if p.Disabled() {
		return false
	}
	switch e := e.(type) {
	case *KeyEvent:
		if !e.Pressed {
			return false
		}
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		if m != 0 {
			return false
		}
		switch e.Key {
		case window.KeyUp:
			p.stepField(1)
		case window.KeyDown:
			p.stepField(-1)
		case window.KeyLeft:
			p.moveField(-1)
		case window.KeyRight:
			p.moveField(1)
		case window.KeyHome, window.KeyEnd:
			if i := p.active(); i >= 0 {
				p.cur, p.ntyp = i, 0
				kind := p.format().segs[i].kind
				lo, hi, _ := p.rangeOf(kind)
				if e.Key == window.KeyHome {
					p.setField(kind, lo)
				} else {
					p.setField(kind, hi)
				}
			}
		default:
			return false
		}
		return true
	case *TextEvent:
		r, n := utf8.DecodeRuneInString(e.Text)
		if n == 0 || n != len(e.Text) {
			return false
		}
		if d, ok := p.format().digits[r]; ok {
			r = d
		}
		if r >= '0' && r <= '9' {
			p.typeDigit(int(r - '0'))
			return true
		}
		return p.typePeriod(e.Text)
	case *FocusEvent:
		p.ntyp = 0
		p.Invalidate()
	case *PointerEvent:
		return p.pointer(e)
	}
	return false
}

func (p *TimePicker) pointer(e *PointerEvent) bool {
	switch e.Kind {
	case PointerMove, PointerEnter, PointerLeave:
		a := 0
		if e.Kind != PointerLeave {
			a = p.arrowAt(e.Pos)
		}
		if a != p.hot {
			p.hot = a
			p.Invalidate()
		}
	case PointerDown:
		if e.Button != window.ButtonLeft {
			return false
		}
		if a := p.arrowAt(e.Pos); a != 0 {
			p.press = a
			p.stepField(a)
			return true
		}
		fm := p.format()
		best, bestD := -1, 0.0
		rects := p.segRects()
		for _, i := range fm.fields() {
			r := rects[i]
			d := absf(r.X + r.W/2 - e.Pos.X)
			if best < 0 || d < bestD {
				best, bestD = i, d
			}
		}
		if best >= 0 {
			p.cur, p.ntyp = best, 0
			p.Invalidate()
			p.accessChanged()
		}
		return true
	case PointerUp, PointerCancel:
		if p.press != 0 {
			p.press = 0
			p.Invalidate()
		}
		return true
	case PointerScroll:
		if p.focused && e.Scroll.Y != 0 {
			for n := p.wheel.take(e); n != 0; n -= sign(n) {
				p.stepField(-sign(n))
			}
			return true
		}
	}
	return false
}

// segName returns the accessible name of a field.
func segName(s Strings, kind int) string {
	switch kind {
	case segHour:
		return s.Hour
	case segMinute:
		return s.Minute
	case segSecond:
		return s.Second
	}
	return s.DayPeriod
}

// Access describes the picker as a group of spin buttons, one per
// field, the chosen one focused while the picker has the focus.
func (p *TimePicker) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleGroup
	c.Node.Description = p.Text()
	fm := p.format()
	var rects []gfx.Rect
	if p.Theme() != nil && !p.rect.Empty() {
		rects = p.segRects()
	}
	str := stringsOf(p)
	for _, i := range fm.fields() {
		var b gfx.Rect
		if rects != nil {
			b = rects[i]
		}
		kind := fm.segs[i].kind
		lo, hi, now := p.rangeOf(kind)
		v := c.Virtual(i, b)
		v.Role = a11y.RoleSpinButton
		v.Name = segName(str, kind)
		v.States |= a11y.Focusable
		v.Value = &a11y.Value{Min: float64(lo), Max: float64(hi), Step: 1, Now: float64(now), Text: p.segText(fm, i)}
		v.Actions = []a11y.Action{a11y.Increment, a11y.Decrement, a11y.Focus}
	}
	if i := p.active(); i >= 0 {
		c.FocusVirtual(i)
	}
}

// AccessRequest steps, sets or focuses a field for assistive
// technology (AccessActor).
func (p *TimePicker) AccessRequest(key int, r a11y.Request) bool {
	fm := p.format()
	if isScroll(r.Kind) || p.Disabled() || key < 0 || key >= len(fm.segs) || fm.segs[key].kind == segLiteral {
		return false
	}
	p.cur, p.ntyp = key, 0
	kind := fm.segs[key].kind
	switch {
	case r.Kind == a11y.DoAction && r.Action == a11y.Increment:
		p.stepField(1)
	case r.Kind == a11y.DoAction && r.Action == a11y.Decrement:
		p.stepField(-1)
	case r.Kind == a11y.DoAction && r.Action == a11y.Focus:
		p.Focus()
	case r.Kind == a11y.SetValue:
		lo, hi, _ := p.rangeOf(kind)
		v := int(r.Number)
		if r.Number != float64(v) || v < lo || v > hi {
			return false
		}
		p.setField(kind, v)
	default:
		return false
	}
	p.Invalidate()
	p.accessChanged()
	return true
}
