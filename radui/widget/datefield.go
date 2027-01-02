package widget

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"git.radon.win/radon/radgo/radlib/intl/datetime"

	"git.radon.win/radon/radgo/radui/window"
)

// DateField is a field a date is typed into, with a button that opens
// a calendar: for a birthday or an expiry date, which is quicker to
// type than to find in a month grid. A DatePicker only picks.
//
// The date is written in numbers, in the order of the locale (the
// Root's, or the calendar's Locale): 12/31/2027 in the United States,
// 31.12.2027 in Germany. The year first, as in 2027-12-31, is read
// everywhere, a two-digit year is the one within 80 years back and 19
// ahead, and a date without a year is in this year. The placeholder
// shows the order.
//
// The typed date counts when the user presses Enter or leaves the
// field. Text that is not a date, or a day the calendar does not
// allow (Calendar: Min, Max, DayDisabled), shows a message under the
// field, and Selected is then the zero time, as it is for a day that
// Validate refuses. ValidateAll checks it as it does a TextField.
//
// Down or Alt+Down opens the calendar. Make one with NewDateField; the
// zero DateField is not usable.
//
// Experimental: new in 1.5, may change in a minor release.
type DateField struct {
	Base
	// OnChange is called when the user changes the date, by typing one
	// or by picking it in the calendar. The day is the zero time when
	// there is none: the field is empty, its text is not a date, or the
	// calendar or Validate refuses the day. SetSelected does not call
	// it.
	OnChange func(day time.Time)
	// Validate, if set, checks the day on top of the calendar's limits,
	// as TextField.Validate checks text: the zero time is an empty
	// field, so a required date is checked here.
	Validate func(day time.Time) error

	field  *TextField
	cal    *Calendar
	value  time.Time
	close  func()
	edited bool // the user changed the text since it was last read
	set    bool // the DateField is changing the text
	defPH  string
	fmtr   *datetime.Formatter
	fmtTag string
	order  string   // the numbers' order: "mdy", "dmy" or "ymd"
	words  []string // letters the locale writes around them
	bound  bindSlot[time.Time]
	now    func() time.Time // time.Now, but for tests
}

// NewDateField returns a field showing sel; a zero sel leaves it
// empty.
//
// Experimental: new in 1.5, may change in a minor release.
func NewDateField(sel time.Time, onChange func(day time.Time)) *DateField {
	d := &DateField{OnChange: onChange, now: time.Now}
	d.cal = NewCalendar(sel, nil)
	d.cal.OnChange = d.picked
	d.value = d.cal.Selected()
	f := NewTextField("")
	d.field = f
	f.date = d
	f.Validate = func(s string) error {
		_, err := d.check(s)
		return err
	}
	f.changeHook = func(string) {
		if d.set {
			return
		}
		d.edited = true
		if !f.Focused() {
			d.commit() // a paste or a screen reader's edit from outside
		}
	}
	f.focusHook = func(focused bool) {
		if !focused {
			d.commit()
		}
	}
	f.keyHook = func(e *KeyEvent) bool {
		switch {
		case !e.Pressed:
		case e.Key == window.KeyDown && e.Mods&^(window.ModAlt|window.ModCapsLock|window.ModNumLock) == 0:
			d.Open()
			return true
		case e.Key == window.KeyEnter || e.Key == window.KeyKPEnter:
			d.commit() // and on to OnSubmit or the default button
		}
		return false
	}
	d.Add(f)
	d.show()
	return d
}

// Field returns the text field inside, for its placeholder or OnSubmit.
// Leave its Validate and OnChange alone: use the DateField's. Set the
// date with SetSelected, not Field().SetText.
func (d *DateField) Field() *TextField { return d.field }

// Calendar returns the calendar the button opens, to configure: Min,
// Max, DayDisabled, Locale, WeekNumbers. Its OnChange belongs to the
// DateField.
func (d *DateField) Calendar() *Calendar { return d.cal }

// Selected returns the date, or the zero time if the field has none.
func (d *DateField) Selected() time.Time { return d.value }

// SetSelected shows a date without calling OnChange; zero empties the
// field.
func (d *DateField) SetSelected(day time.Time) {
	d.cal.SetSelected(day)
	d.value, d.edited = d.cal.Selected(), false
	d.field.SetError(nil)
	d.setText(d.format(d.value))
}

// BindSelected keeps the date and v in step until unbind, as
// DatePicker.BindSelected does.
func (d *DateField) BindSelected(v *Value[time.Time]) (unbind func()) {
	return d.bound.bind(v, func(day time.Time) {
		if !day.Equal(d.value) {
			d.SetSelected(day)
		}
	})
}

// Open shows the calendar, at the date's month.
func (d *DateField) Open() {
	if d.close != nil || d.Root() == nil || d.Disabled() || d.field.ReadOnly() {
		return
	}
	if d.field.Focused() {
		d.commit()
	}
	d.cal.SetSelected(d.value)
	d.close = d.ShowPopover(d.cal, window.PopupBelow, func() { d.close = nil })
}

// IsOpen reports whether the calendar is showing.
func (d *DateField) IsOpen() bool { return d.close != nil }

func (d *DateField) toggle() {
	if d.close != nil {
		d.close()
		return
	}
	d.Open()
}

func (d *DateField) picked(day time.Time) {
	if d.close != nil {
		d.close()
	}
	d.setText(d.format(day))
	d.edited = true
	d.commit()
}

// commit reads what the user typed or picked.
func (d *DateField) commit() {
	if !d.edited {
		return
	}
	d.edited = false
	day, err := d.check(d.field.Text())
	d.field.SetError(err)
	var warn FieldWarning
	switch {
	case err != nil && !errors.As(err, &warn):
		day = time.Time{}
	case !day.IsZero():
		d.setText(d.format(day))
	}
	if day.Equal(d.value) {
		return
	}
	d.value = day
	d.bound.report(day, d.Selected, func(day time.Time) {
		if d.OnChange != nil {
			d.OnChange(day)
		}
	})
}

// check reads s and says what is wrong with it.
func (d *DateField) check(s string) (time.Time, error) {
	var day time.Time
	if strings.TrimSpace(s) != "" {
		y, m, dd, ok := d.parse(s)
		if !ok {
			return day, errors.New(stringsOf(d).NotADate)
		}
		day = d.cal.date(y, time.Month(m), dd)
		if !d.cal.Selectable(day) {
			return day, errors.New(stringsOf(d).DateNotAllowed)
		}
	}
	if d.Validate != nil {
		return day, d.Validate(day)
	}
	return day, nil
}

// parse reads a date written in numbers.
func (d *DateField) parse(s string) (year, month, day int, ok bool) {
	d.formatter()
	for _, w := range d.words {
		s = strings.ReplaceAll(s, w, " ")
	}
	var num, width []int
	in := false
	for _, r := range s {
		if v, isDigit := digitValue(r); isDigit {
			if !in {
				if len(num) == 3 {
					return
				}
				num, width, in = append(num, 0), append(width, 0), true
			}
			i := len(num) - 1
			if width[i]++; width[i] > 4 {
				return
			}
			num[i] = num[i]*10 + v
			continue
		}
		in = false
		if !unicode.IsSpace(r) && !unicode.IsPunct(r) && !unicode.Is(unicode.Cf, r) {
			return
		}
	}
	order := d.order
	switch {
	case len(num) == 3 && width[0] == 4:
		order = "ymd"
	case len(num) == 2:
		order = strings.ReplaceAll(order, "y", "")
	case len(num) != 3:
		return
	}
	now := d.now()
	year = now.Year()
	for i, f := range order {
		v, w := num[i], width[i]
		if f != 'y' && w > 2 {
			return
		}
		switch f {
		case 'm':
			month = v
		case 'd':
			day = v
		case 'y':
			switch w {
			case 4:
				year = v
			case 2:
				year = now.Year() - 80 + (v-(now.Year()-80)%100+100)%100
			default:
				return
			}
		}
	}
	y, m, dd := time.Date(year, time.Month(month), day, 12, 0, 0, 0, time.UTC).Date()
	ok = year > 0 && y == year && int(m) == month && dd == day
	return
}

// digitValue is the value of a decimal digit of any script.
func digitValue(r rune) (int, bool) {
	if r >= '0' && r <= '9' {
		return int(r - '0'), true
	}
	if !unicode.IsDigit(r) {
		return 0, false
	}
	// Each range of Nd is runs of ten, from zero.
	for _, g := range unicode.Nd.R16 {
		if r >= rune(g.Lo) && r <= rune(g.Hi) {
			return int(r-rune(g.Lo)) % 10, true
		}
	}
	for _, g := range unicode.Nd.R32 {
		if r >= rune(g.Lo) && r <= rune(g.Hi) {
			return int(r-rune(g.Lo)) % 10, true
		}
	}
	return 0, false
}

// formatter returns the locale's formatter for numeric dates, and
// learns from it the order the numbers are in.
func (d *DateField) formatter() *datetime.Formatter {
	tag := resolveLocale(d.cal.Locale, d.Root(), "LC_TIME").String()
	if d.fmtr != nil && d.fmtTag == tag {
		return d.fmtr
	}
	o := datetime.Options{Year: "numeric", Month: "2-digit", Day: "2-digit", TimeZone: "UTC"}
	f, err := datetime.New(tag, o)
	if err != nil {
		f, _ = datetime.New("en", o)
	}
	d.fmtr, d.fmtTag = f, tag
	d.order, d.words = "", nil
	for _, p := range f.FormatToParts(time.Date(2027, 11, 22, 12, 0, 0, 0, time.UTC)) {
		switch p.Type {
		case "year", "month", "day":
			d.order += p.Type[:1]
		case "literal":
			if w := strings.TrimSpace(p.Value); strings.ContainsFunc(w, unicode.IsLetter) {
				d.words = append(d.words, w)
			}
		}
	}
	slices.SortFunc(d.words, func(a, b string) int { return len(b) - len(a) })
	return f
}

// format writes day as the field shows it, "" for the zero time.
func (d *DateField) format(day time.Time) string {
	if day.IsZero() {
		return ""
	}
	return d.formatter().Format(time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, time.UTC))
}

// pattern is the placeholder: the locale's order as "mm/dd/yyyy".
func (d *DateField) pattern() string {
	var b strings.Builder
	for _, p := range d.formatter().FormatToParts(time.Date(2027, 11, 22, 12, 0, 0, 0, time.UTC)) {
		switch p.Type {
		case "year":
			b.WriteString("yyyy")
		case "month":
			b.WriteString("mm")
		case "day":
			b.WriteString("dd")
		default:
			b.WriteString(p.Value)
		}
	}
	return b.String()
}

func (d *DateField) setText(s string) {
	d.set = true
	defer func() { d.set = false }()
	d.field.SetText(s)
}

// show writes the date and the placeholder again, for a new locale.
func (d *DateField) show() {
	if d.field.Placeholder == d.defPH {
		d.defPH = d.pattern()
		d.field.Placeholder = d.defPH
		d.field.Invalidate()
	}
	if !d.edited && d.field.Err() == nil && !d.value.IsZero() {
		d.setText(d.format(d.value))
	}
}

// Attached writes the date as the Root's locale does.
func (d *DateField) Attached() { d.show() }

// ThemeChanged writes the date again, as the locale may change.
func (d *DateField) ThemeChanged() {
	d.cal.ThemeChanged()
	d.show()
}

// Access lets the field's node carry the DateField's Label, form label
// and Tooltip (see TextField.Access).
func (d *DateField) Access(c *AccessContext) {
	c.labelsChild = true
	d.field.accDirty = true
}

// Measure returns the size the DateField wants within c (Widget).
func (d *DateField) Measure(c Constraints) Size {
	f := MeasureChild(d.field, c.Loosen())
	return c.Clamp(Size{max(f.W, 160), f.H})
}

// Arrange places the field over the whole DateField (Widget).
func (d *DateField) Arrange() { d.field.SetRect(d.Bounds()) }
