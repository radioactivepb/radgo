package widget

import (
	"time"
	"weak"

	"git.radon.win/radon/radgo/radlib/intl/datetime"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// DatePicker shows a date and opens a Calendar below it to change it,
// when clicked or with Space, Enter or Alt+Down. The date is formatted
// for the locale (the Root's, or the calendar's Locale) in DateStyle.
//
// Configure the calendar (Min, Max, DayDisabled, WeekNumbers, PaintDay)
// through Calendar; its OnChange belongs to the picker.
//
// In a right-to-left layout (Base.Direction) the date is at the right,
// the calendar icon at the left, and the calendar hangs from the
// picker's right edge with a mirrored grid.
//
// Make one with NewDatePicker; the zero DatePicker is not usable.
type DatePicker struct {
	Button
	// OnChange is called with the day the user picks in the calendar.
	// SetSelected does not call it.
	OnChange func(day time.Time)
	// DateStyle is how the date is written: "short", "medium" (the
	// default), "long" or "full", as in Intl.DateTimeFormat.
	DateStyle string
	// Placeholder is shown while no date is chosen. NewDatePicker sets
	// it to the Root's Strings.PickADate ("Pick a date" in English),
	// and SetStrings changes it while the app has not.
	Placeholder string
	defPH       string // the placeholder last taken from Strings

	cal   *Calendar
	close func()
	fmtr  *datetime.Formatter
	fmtK  string // locale and style fmtr was made for

	// The width of the widest date, and the face, locale and style it
	// was measured for.
	wideW float64
	wideF faceID
	wideK string

	bound bindSlot[time.Time] // BindSelected
}

// NewDatePicker returns a picker showing sel; a zero sel shows the
// placeholder until a date is picked.
func NewDatePicker(sel time.Time, onChange func(day time.Time)) *DatePicker {
	d := &DatePicker{OnChange: onChange, Placeholder: englishStrings.PickADate}
	d.defPH = d.Placeholder
	d.cal = NewCalendar(sel, nil)
	d.cal.OnChange = d.picked
	d.SetFocusable(true)
	d.OnClick = d.Open
	return d
}

// Calendar returns the calendar the picker opens, to configure.
func (d *DatePicker) Calendar() *Calendar { return d.cal }

// Selected returns the chosen day, or the zero time.
func (d *DatePicker) Selected() time.Time { return d.cal.Selected() }

// SetSelected chooses a day without calling OnChange; zero clears it.
func (d *DatePicker) SetSelected(day time.Time) {
	d.cal.SetSelected(day)
	d.Relayout()
}

// BindSelected keeps the chosen day and v in step until unbind, as
// Calendar.BindSelected does: the picker shows v's day now and whenever
// it changes (the zero time shows the placeholder), and the user's
// picks set v before OnChange is called. Make v with
// NewValueFunc(day, time.Time.Equal). Binding again (or
// BindSelected(nil)) ends the previous binding. See Bind.
//
// Experimental: see Value.
func (d *DatePicker) BindSelected(v *Value[time.Time]) (unbind func()) {
	return d.bound.bind(v, func(day time.Time) {
		if !day.Equal(d.cal.sel) {
			d.SetSelected(day)
		}
	})
}

// Open shows the calendar, at the chosen day's month.
func (d *DatePicker) Open() {
	if d.close != nil || d.Root() == nil {
		return
	}
	if sel := d.cal.Selected(); !sel.IsZero() {
		d.cal.SetSelected(sel) // back to its month and cursor
	}
	d.close = d.ShowPopover(d.cal, window.PopupBelow, func() {
		d.close = nil
		d.Invalidate()
	})
	d.Invalidate()
}

// IsOpen reports whether the calendar is showing.
func (d *DatePicker) IsOpen() bool { return d.close != nil }

func (d *DatePicker) picked(day time.Time) {
	if d.close != nil {
		d.close()
	}
	d.Relayout()
	d.bound.report(day, d.Selected, func(day time.Time) {
		if d.OnChange != nil {
			d.OnChange(day)
		}
	})
}

// Text returns the text the picker shows: the formatted date, or the
// placeholder.
func (d *DatePicker) Text() string {
	sel := d.cal.Selected()
	tag := resolveLocale(d.cal.Locale, d.Root(), "LC_TIME").String()
	style := d.DateStyle
	if style == "" {
		style = "medium"
	}
	if k := tag + " " + style; d.fmtr == nil || d.fmtK != k {
		f, err := datetime.New(tag, datetime.Options{DateStyle: style, TimeZone: "UTC"})
		if err != nil {
			f, _ = datetime.New("en", datetime.Options{DateStyle: "medium", TimeZone: "UTC"})
		}
		d.fmtr, d.fmtK = f, k
	}
	if sel.IsZero() {
		return d.Placeholder
	}
	return d.fmtr.Format(time.Date(sel.Year(), sel.Month(), sel.Day(), 12, 0, 0, 0, time.UTC))
}

// stringsChanged takes the placeholder from the Root's Strings unless
// the app set its own.
func (d *DatePicker) stringsChanged() {
	if d.defPH != "" && d.Placeholder == d.defPH {
		d.Placeholder = stringsOf(d).PickADate
		d.defPH = d.Placeholder
		d.Invalidate()
	}
}

// ThemeChanged drops the cached formatter, as the locale may change.
// The widest date stays cached: widestDate makes it again when the face
// or the formatter's locale and style differ.
func (d *DatePicker) ThemeChanged() {
	d.Button.ThemeChanged()
	d.fmtr = nil
	d.cal.ThemeChanged()
}

// datePickerIcon is the side of the calendar icon, and datePickerGap
// the least space between the icon and the date.
const (
	datePickerIcon = 14.0
	datePickerGap  = 4.0
)

// widestDate returns the width in face f of the widest date of a year
// in the picker's locale and style, or 0 if it has no formatter.
func (d *DatePicker) widestDate(f *text.Face) float64 {
	d.Text() // makes the formatter
	if d.fmtr == nil {
		return 0
	}
	if d.wideF != weak.Make(f) || d.wideK != d.fmtK {
		// Every day of a leap year: the 28th of each month is not the
		// widest date in a style that names the weekday ("full"), or
		// where "30" is wider than "28" (#255). The year gives each
		// month every day number and every weekday, though not every
		// weekday on every day number, and another year's digits can
		// be wider: the space before the icon takes up that pixel or
		// two.
		w := 0.0
		for t := time.Date(2028, 1, 1, 12, 0, 0, 0, time.UTC); t.Year() == 2028; t = t.AddDate(0, 0, 1) {
			w = max(w, f.Advance(d.fmtr.Format(t)))
		}
		d.wideW, d.wideF, d.wideK = w, weak.Make(f), d.fmtK
	}
	return d.wideW
}

// Measure returns the size the DatePicker wants within c (Widget).
func (d *DatePicker) Measure(c Constraints) Size {
	th := d.Theme()
	f := th.Body()
	// As wide as the widest date of a year, so the field does not
	// change size with the date.
	w := max(f.Advance(d.Placeholder), d.widestDate(f))
	return c.Clamp(Size{max(w+2*th.Padding+26, 120), th.ControlHeight})
}

// Paint draws the DatePicker (Widget).
func (d *DatePicker) Paint(p *Painter) {
	th := p.Theme
	saved, savedLay := d.text, d.lay
	d.text, d.lay = "", nil
	d.Button.Paint(p)
	d.text, d.lay = saved, savedLay
	col := th.Text
	if d.Disabled() {
		col = th.TextDisabled
	} else if d.cal.Selected().IsZero() {
		col = th.TextMuted
	}
	f := th.Body()
	s := datePickerIcon
	icon := gfx.Rect{X: d.rect.W - th.Padding - s, Y: (d.rect.H - s) / 2, W: s, H: s}
	// The date has the space from the start padding edge to the icon.
	box := gfx.Rect{X: th.Padding, W: max(1, icon.X-datePickerGap-th.Padding)}
	if d.rtl() {
		icon, box = mirrorX(icon, d.rect.W), mirrorX(box, d.rect.W)
	}
	if txt := d.Text(); f.Advance(txt) <= box.W {
		tx := box.X
		if d.rtl() {
			tx = box.X + box.W - f.Advance(txt) // it ends at the start (right) padding edge
		}
		p.DrawText(f, txt, tx, (d.rect.H-f.Metrics().LineHeight())/2, col)
	} else {
		// Too narrow (a tight constraint, or a date wider than Measure
		// allowed for): the date is cut short with an ellipsis, not
		// drawn over the icon (#255).
		lay := f.Layout(txt, text.Options{MaxWidth: box.W, Truncate: true, Align: d.visualAlign(text.AlignStart)})
		p.DrawLayout(lay, box.X, (d.rect.H-lay.Height)/2, col)
	}
	ic := th.TextMuted
	if d.Disabled() {
		ic = th.TextDisabled
	}
	CalendarIcon(p, icon, ic)
}

// CalendarIcon draws a small calendar sheet filling r in colour c.
func CalendarIcon(p *Painter, r gfx.Rect, c gfx.Color) {
	w := max(1, r.W/12)
	body := gfx.Rect{X: r.X + w/2, Y: r.Y + r.H*0.15 + w/2, W: r.W - w, H: r.H*0.85 - w}
	p.StrokeRound(body, r.W*0.12, w, c)
	p.Fill(gfx.Rect{X: body.X, Y: body.Y, W: body.W, H: r.H * 0.22}, c)
	for _, fx := range []float64{0.3, 0.7} {
		x := r.X + r.W*fx
		p.Line(x, r.Y, x, r.Y+r.H*0.3, w*1.2, c)
	}
	d := r.W * 0.12
	for row := 0; row < 2; row++ {
		for col := 0; col < 3; col++ {
			x := body.X + body.W*(0.22+0.28*float64(col)) - d/2
			y := body.Y + r.H*0.38 + float64(row)*r.H*0.22
			p.Fill(gfx.Rect{X: x, Y: y, W: d, H: d}, c)
		}
	}
}

// Event handles an input event for the DatePicker and reports whether it used it (Widget).
func (d *DatePicker) Event(e Event) bool {
	if k, ok := e.(*KeyEvent); ok && k.Pressed && k.Key == window.KeyDown && k.Mods.Has(window.ModAlt) {
		d.Open()
		return true
	}
	return d.Button.Event(e)
}

// Access describes the picker as a combo box named by its date (with a
// Label or form label, named by that, its value the date), expandable,
// and expanded while the calendar shows.
func (d *DatePicker) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleComboBox
	accessChoice(c, &d.Base, d.Text())
	c.Node.States |= a11y.HasPopup | a11y.Expandable
	if d.close != nil {
		c.Node.States |= a11y.Expanded
	}
	c.Node.Actions = []a11y.Action{a11y.Click}
}

// AccessRequest opens the calendar on a click action.
func (d *DatePicker) AccessRequest(key int, r a11y.Request) bool {
	if key == -1 && r.Kind == a11y.DoAction && r.Action == a11y.Click && !d.Disabled() {
		d.Open()
		return true
	}
	return false
}
