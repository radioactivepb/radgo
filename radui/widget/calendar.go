package widget

import (
	"strconv"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/datetime"
	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radlib/intl/number"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// DayState describes a day cell of a Calendar for painting.
type DayState struct {
	Selected bool // the chosen day
	Today    bool
	Outside  bool // in the month before or after the one shown
	Disabled bool // outside Min and Max, or DayDisabled says so
	Hovered  bool // under the pointer
	Cursor   bool // the keyboard cursor, while the calendar has the focus
	Weekend  bool // a weekend day in the calendar's locale
}

// Calendar shows a month as a grid of days to pick one from. Month and
// weekday names, the first day of the week and the weekend follow the
// locale (the Root's, or Locale).
//
// In a right-to-left layout (Base.Direction) the grid is mirrored, the
// first day of the week on the right, and the previous month's arrow
// at the right. It follows the layout direction, not the locale: an
// app opts in with Root.SetDirection(LocaleDirection(locale)), and a
// calendar given an Arabic or Hebrew Locale inside a left-to-right
// layout keeps a left-to-right grid.
//
// Keys: the arrows move a day or a week (left and right as they look), Home and End go to the start
// and end of the week, Page Up and Page Down move a month (with Shift,
// a year), and Enter or Space picks the day. The scroll wheel changes
// the month. From a month with no day inside Min and Max (today's, when
// Max is years back), a step toward them goes straight there.
//
// Days are time.Time values at midnight in the location of the day
// given to NewCalendar or SetSelected (time.Local if none); only their
// year, month and day matter. A day whose clocks go forward over
// midnight has no midnight and starts when they have (01:00).
//
// Make one with NewCalendar; the zero Calendar is not usable.
type Calendar struct {
	Base
	// OnChange is called with the day the user picks, also when it is
	// the day already chosen. SetSelected does not call it.
	OnChange func(day time.Time)
	// Min and Max, when not zero, bound the days that can be picked.
	Min, Max time.Time
	// DayDisabled, if set, reports more days that cannot be picked
	// (holidays, booked dates).
	DayDisabled func(day time.Time) bool
	// WeekNumbers shows the week of the year before each row, counted
	// by the locale's rules (ISO 8601 in most of Europe).
	WeekNumbers bool
	// Locale, if not empty, is a BCP 47 tag used instead of the Root's
	// locale.
	Locale string
	// Today, if not zero, is the day marked as today instead of the
	// current date.
	Today time.Time
	// PaintDay, if set, paints each day cell instead of PaintDayDefault,
	// which it may call to decorate the default look (a dot under days
	// with events, say). cell is in the calendar's coordinates.
	PaintDay func(p *Painter, cell gfx.Rect, day time.Time, s DayState)

	sel    time.Time // zero: none
	cursor time.Time
	year   int
	month  time.Month
	loc    *time.Location
	hover  int                 // cell index, calPrev, calNext, or -1
	bound  bindSlot[time.Time] // BindSelected

	names *calNames
	// layout, from Arrange
	cell        float64
	gridX, rowY float64 // top left of the day grid
	headH       float64
}

// Hit test results besides day cells (0 to 41), which are also the
// accessibility keys of the month buttons.
const (
	calPrev = 42
	calNext = 43
)

// NewCalendar returns a calendar showing the month of sel, with sel
// chosen. A zero sel chooses nothing and shows the current month.
func NewCalendar(sel time.Time, onChange func(day time.Time)) *Calendar {
	c := &Calendar{OnChange: onChange, hover: -1}
	c.SetSelected(sel)
	c.SetFocusable(true)
	return c
}

// Selected returns the chosen day, or the zero time if none is.
func (c *Calendar) Selected() time.Time { return c.sel }

// SetSelected chooses a day and shows its month, without calling
// OnChange. A zero day clears the choice.
func (c *Calendar) SetSelected(day time.Time) {
	if day.IsZero() {
		c.sel = time.Time{}
		if c.loc == nil {
			c.loc = time.Local
		}
		c.cursor = c.dayOf(c.today())
	} else {
		c.loc = day.Location()
		c.sel = c.dayOf(day)
		c.cursor = c.sel
	}
	c.year, c.month = c.cursor.Year(), c.cursor.Month()
	c.Invalidate()
}

// BindSelected keeps the chosen day and v in step until unbind: the
// calendar chooses v's day now and whenever it changes (as SetSelected,
// so it shows that month; the zero time clears), and the user's picks
// set v, to midnight of the day, before OnChange is called. Make v with
// NewValueFunc(day, time.Time.Equal), since == on time.Time also
// compares the location. Binding again (or BindSelected(nil)) ends the
// previous binding. See Bind.
//
// Experimental: see Value.
func (c *Calendar) BindSelected(v *Value[time.Time]) (unbind func()) {
	return c.bound.bind(v, func(day time.Time) {
		if !day.Equal(c.sel) {
			c.SetSelected(day)
		}
	})
}

// Month returns the month shown.
func (c *Calendar) Month() (year int, month time.Month) { return c.year, c.month }

// ShowMonth shows a month without changing the choice.
func (c *Calendar) ShowMonth(year int, month time.Month) {
	first := c.date(year, month, 1)
	c.year, c.month = first.Year(), first.Month()
	if c.cursor.Year() != c.year || c.cursor.Month() != c.month {
		c.cursor = first
	}
	c.Invalidate()
}

func (c *Calendar) location() *time.Location {
	if c.loc == nil {
		return time.Local
	}
	return c.loc
}

// dayOf returns the first instant, in the Calendar's zone, of the
// calendar date t falls on in its own zone.
func (c *Calendar) dayOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return startOfDay(y, m, d, c.location())
}

// date returns the first instant of a date in the Calendar's zone. The
// parts may be out of range, as for time.Date: day 0 is the last day
// of the month before.
func (c *Calendar) date(y int, m time.Month, d int) time.Time {
	y, m, d = time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Date()
	return startOfDay(y, m, d, c.location())
}

// startOfDay returns the first instant of a date (parts in range) in
// loc. That is midnight, except on a day whose clocks go forward over
// midnight (Cuba, Chile, Lebanon, Brazil until 2018), which has none.
// For such a day time.Date gives either the instant the gap ends
// (01:00, Asia/Beirut) or an hour before it, which is 23:00 on the day
// before (America/Havana, America/Santiago, America/Sao_Paulo): a day
// built at midnight would then be the wrong date (#253).
func startOfDay(y int, m time.Month, d int, loc *time.Location) time.Time {
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	on := func(u time.Time) bool {
		uy, um, ud := u.Date()
		return uy == y && um == m && ud == d
	}
	if on(t) && t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 {
		return t
	}
	// There is no midnight. The day starts where the gap ends, which is
	// the change of zone offset next to t.
	start, end := t.ZoneBounds()
	if on(t) {
		if !start.IsZero() && on(start) {
			return start
		}
		return t
	}
	if !end.IsZero() && on(end) {
		return end
	}
	// A date the zone left out altogether (30 December 2011 in
	// Pacific/Apia) has no instant: the day after it stands in.
	if ty, tm, td := t.Date(); !end.IsZero() && (ty < y || ty == y && (tm < m || tm == m && td < d)) {
		return end
	}
	return t
}

func (c *Calendar) today() time.Time {
	if !c.Today.IsZero() {
		return c.Today
	}
	return time.Now()
}

// Selectable reports whether day can be picked: inside Min and Max and
// not disabled by DayDisabled.
func (c *Calendar) Selectable(day time.Time) bool {
	d := c.dayOf(day)
	if !c.Min.IsZero() && d.Before(c.dayOf(c.Min)) {
		return false
	}
	if !c.Max.IsZero() && d.After(c.dayOf(c.Max)) {
		return false
	}
	return c.DayDisabled == nil || !c.DayDisabled(d)
}

// --- locale data ---

// calNames is what a Calendar takes from its locale.
type calNames struct {
	tag      string
	week     locale.WeekInfo
	title    *datetime.Formatter // "December 2026"
	full     *datetime.Formatter // "Tuesday, December 8, 2026"
	days     [32]string          // day numbers in the locale's digits
	short    [7]string           // weekday names by time.Weekday
	narrow   [7]string
	num      *number.Formatter // week numbers
	weekNums map[int]string
}

func newCalNames(tag locale.Tag) *calNames {
	n := &calNames{tag: tag.String(), week: tag.WeekInfo(), weekNums: map[int]string{}}
	mk := func(o datetime.Options) *datetime.Formatter {
		o.TimeZone = "UTC"
		f, err := datetime.New(n.tag, o)
		if err != nil {
			f, _ = datetime.New("en", o)
		}
		return f
	}
	n.num, _ = number.New(n.tag, number.Options{})
	n.title = mk(datetime.Options{Year: "numeric", Month: "long"})
	n.full = mk(datetime.Options{DateStyle: "full"})
	day := mk(datetime.Options{Day: "numeric"})
	for d := 1; d <= 31; d++ {
		n.days[d] = day.Format(time.Date(2026, 1, d, 12, 0, 0, 0, time.UTC))
	}
	short := mk(datetime.Options{Weekday: "short"})
	narrow := mk(datetime.Options{Weekday: "narrow"})
	for i := 0; i < 7; i++ {
		t := time.Date(2026, 1, 4+i, 12, 0, 0, 0, time.UTC) // 4 Jan 2026 is a Sunday
		n.short[t.Weekday()] = short.Format(t)
		n.narrow[t.Weekday()] = narrow.Format(t)
	}
	return n
}

func (n *calNames) weekNum(w int) string {
	if s, ok := n.weekNums[w]; ok {
		return s
	}
	s := strconv.Itoa(w)
	if n.num != nil {
		s = n.num.FormatInt(int64(w))
	}
	n.weekNums[w] = s
	return s
}

func (c *Calendar) localeData() *calNames {
	tag := resolveLocale(c.Locale, c.Root(), "LC_TIME")
	if c.names == nil || c.names.tag != tag.String() {
		c.names = newCalNames(tag)
	}
	return c.names
}

// resolveLocale returns the locale a widget uses: override if it is a
// valid tag, else the Root's, else the environment's.
//
// env is the environment variable that gives the locale when there is
// no Root: LC_TIME for dates, LC_NUMERIC for numbers (LC_ALL wins, then
// LANG, see locale.FromEnv).
func resolveLocale(override string, r *Root, env string) locale.Tag {
	if override != "" {
		if t, err := locale.Parse(override); err == nil {
			return t.Canonical()
		}
	}
	if r != nil {
		return r.Locale()
	}
	return locale.FromEnv(env)
}

// ThemeChanged drops the cached locale data, since the locale may have
// changed too.
func (c *Calendar) ThemeChanged() { c.names = nil }

// --- dates in the grid ---

// firstCell returns the day in the grid's top left cell.
func (c *Calendar) firstCell() time.Time {
	first := c.date(c.year, c.month, 1)
	back := (int(first.Weekday()) - int(c.localeData().week.FirstDay) + 7) % 7
	return c.addDays(first, -back)
}

// cellDay returns the day in cell i (0 to 41, row by row).
func (c *Calendar) cellDay(i int) time.Time { return c.addDays(c.firstCell(), i) }

// addDays returns the day n days after day, at its first instant. Days
// are built from date parts, not with AddDate, which keeps the clock
// time: in a zone whose clocks go forward at midnight the day of the
// change starts at 01:00, and every day after it would too (#196), and
// AddDate onto that day can give the day before it (#253).
func (c *Calendar) addDays(day time.Time, n int) time.Time {
	to := c.date(day.Year(), day.Month(), day.Day()+n)
	if n < 0 && !to.Before(day) {
		// The date is one its zone left out, and the day after stands
		// in for it: going back, the day before does.
		to = c.date(day.Year(), day.Month(), day.Day()+n-1)
	}
	return to
}

// sameDay reports whether a and b fall on the same calendar date.
func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// cellOf returns the cell index of day, or -1 if it is not in the grid.
func (c *Calendar) cellOf(day time.Time) int {
	d := c.dayOf(day)
	f := c.firstCell()
	for i := 0; i < 42; i++ {
		if sameDay(c.addDays(f, i), d) {
			return i
		}
	}
	return -1
}

// WeekOfYear returns the week number of the week starting with day by
// the locale's first day of the week and minimal days in the first week.
func (c *Calendar) weekOfYear(start time.Time) int {
	w := c.localeData().week
	week1 := func(y int) time.Time {
		jan1 := c.date(y, 1, 1)
		back := (int(jan1.Weekday()) - int(w.FirstDay) + 7) % 7
		s := c.addDays(jan1, -back)
		if 7-back < w.MinimalDays {
			s = c.addDays(s, 7)
		}
		return s
	}
	for y := start.Year() + 1; y >= start.Year()-1; y-- {
		if s := week1(y); !start.Before(s) {
			return int(start.Sub(s).Hours()/24+0.5)/7 + 1
		}
	}
	return 1
}

// --- layout ---

func (c *Calendar) cellSize() float64 {
	th := c.Theme()
	f := th.Body()
	w := 0.0
	n := c.localeData()
	for d := 1; d <= 31; d++ {
		w = max(w, f.Advance(n.days[d]))
	}
	return max(th.ControlHeight+2, w+12)
}

// Measure returns the size the Calendar wants within c (Widget).
func (c *Calendar) Measure(cs Constraints) Size {
	th := c.Theme()
	cell := c.cellSize()
	cols := 7.0
	if c.WeekNumbers {
		cols++
	}
	head := th.ControlHeight + 4
	return cs.Clamp(Size{cols * cell, head + cell*0.8 + 6*cell})
}

// Arrange places the Calendar's children in its bounds (Widget).
func (c *Calendar) Arrange() {
	th := c.Theme()
	c.cell = c.cellSize()
	c.headH = th.ControlHeight + 4
	cols := 7.0
	if c.WeekNumbers {
		cols++
	}
	c.gridX = (c.rect.W - cols*c.cell) / 2
	if c.WeekNumbers && !c.rtl() {
		c.gridX += c.cell // week numbers on the left
	}
	c.rowY = c.headH + c.cell*0.8
}

// colX returns the left edge of grid column i (0 is the first day of
// the week), mirrored in a right-to-left layout.
func (c *Calendar) colX(i int) float64 {
	if c.rtl() {
		i = 6 - i
	}
	return c.gridX + float64(i)*c.cell
}

func (c *Calendar) cellRect(i int) gfx.Rect {
	return gfx.Rect{X: c.colX(i % 7), Y: c.rowY + float64(i/7)*c.cell, W: c.cell, H: c.cell}
}

// arrowRect returns the previous or next month button: previous at the
// start of the header, on the left, or the right in a right-to-left
// layout.
func (c *Calendar) arrowRect(next bool) gfx.Rect {
	s := c.Theme().ControlHeight
	if c.rtl() {
		next = !next
	}
	if next {
		return gfx.Rect{X: c.rect.W - s, Y: 0, W: s, H: s}
	}
	return gfx.Rect{X: 0, Y: 0, W: s, H: s}
}

func (c *Calendar) hitTest(p gfx.Point) int {
	if contains(c.arrowRect(false), p) {
		return calPrev
	}
	if contains(c.arrowRect(true), p) {
		return calNext
	}
	for i := 0; i < 42; i++ {
		if contains(c.cellRect(i), p) {
			return i
		}
	}
	return -1
}

// canShow reports whether a step of d months can be taken: the month
// offset by d from the shown one has a day inside Min and Max, or the
// step goes toward them from a month with none, and then lands there.
func (c *Calendar) canShow(d int) bool {
	first := c.date(c.year, c.month+time.Month(d), 1)
	last := c.date(first.Year(), first.Month()+1, 0)
	// From a month before or after the whole range, a step that goes
	// past it (a year at a time) is a step toward it too.
	shownFirst := c.date(c.year, c.month, 1)
	shownLast := c.date(c.year, c.month+1, 0)
	if !c.Min.IsZero() && last.Before(c.dayOf(c.Min)) {
		return d > 0 || !c.Max.IsZero() && shownFirst.After(c.dayOf(c.Max))
	}
	if !c.Max.IsZero() && first.After(c.dayOf(c.Max)) {
		return d < 0 || !c.Min.IsZero() && shownLast.Before(c.dayOf(c.Min))
	}
	return true
}

// --- painting ---

// Overflows reports that the Calendar draws outside its rectangle (Overflower).
func (c *Calendar) Overflows() bool { return true }

func (c *Calendar) state(i int, day time.Time) DayState {
	n := c.localeData()
	s := DayState{
		Selected: !c.sel.IsZero() && sameDay(day, c.sel),
		Today:    sameDay(day, c.dayOf(c.today())),
		Outside:  day.Month() != c.month,
		Disabled: c.Disabled() || !c.Selectable(day),
		Hovered:  i == c.hover,
		Cursor:   c.focused && sameDay(day, c.cursor) && c.Root() != nil && c.Root().WindowFocused(),
	}
	for _, w := range n.week.Weekend {
		if day.Weekday() == w {
			s.Weekend = true
		}
	}
	return s
}

// Paint draws the Calendar (Widget).
func (c *Calendar) Paint(p *Painter) {
	th := p.Theme
	n := c.localeData()
	f := th.Body()

	// Header: previous, title, next.
	title := n.title.Format(time.Date(c.year, c.month, 15, 12, 0, 0, 0, time.UTC))
	bf := th.Face(Bold, 0)
	l := bf.Layout(title, text.Options{})
	p.DrawLayout(l, (c.rect.W-l.Width)/2, (th.ControlHeight-l.Height)/2, th.Text)
	for _, next := range []bool{false, true} {
		r := c.arrowRect(next)
		k, d, dir := calPrev, -1, 2
		if next {
			k, d, dir = calNext, 1, 0
		}
		if c.rtl() {
			dir = 2 - dir
		}
		col := th.Text
		if !c.canShow(d) || c.Disabled() {
			col = th.TextDisabled
		} else if c.hover == k {
			p.FillRound(r.Inset(2), th.Radius, th.Hover)
		}
		p.Chevron(r.X+r.W/2, r.Y+r.H/2, 8, dir, 1.5, col)
	}

	// Weekday names: short ones if they fit, else narrow.
	names := n.short
	for _, s := range names {
		if f.Advance(s) > c.cell-4 {
			names = n.narrow
			break
		}
	}
	hy := c.headH
	for i := 0; i < 7; i++ {
		wd := time.Weekday((int(n.week.FirstDay) + i) % 7)
		s := names[wd]
		w := f.Advance(s)
		p.DrawText(f, s, c.colX(i)+(c.cell-w)/2, hy+(c.cell*0.8-f.Metrics().LineHeight())/2, th.TextMuted)
	}

	first := c.firstCell()
	for i := 0; i < 42; i++ {
		day := c.addDays(first, i)
		r := c.cellRect(i)
		s := c.state(i, day)
		if c.PaintDay != nil {
			c.PaintDay(p, r, day, s)
		} else {
			c.PaintDayDefault(p, r, day, s)
		}
		if c.WeekNumbers && i%7 == 0 {
			ws := n.weekNum(c.weekOfYear(day))
			w := f.Advance(ws)
			x := c.gridX - c.cell
			if c.rtl() {
				x = c.gridX + 7*c.cell
			}
			p.DrawText(f, ws, x+(c.cell-w)/2, r.Y+(r.H-f.Metrics().LineHeight())/2, th.TextDisabled)
		}
	}
}

// PaintDayDefault paints a day cell the built-in way: the day number,
// a filled circle when selected, a ring for today, the hover highlight
// and the keyboard cursor.
func (c *Calendar) PaintDayDefault(p *Painter, cell gfx.Rect, day time.Time, s DayState) {
	th := p.Theme
	f := th.Body()
	cx, cy := cell.X+cell.W/2, cell.Y+cell.H/2
	rad := min(cell.W, cell.H)/2 - 2
	col := th.Text
	switch {
	case s.Disabled:
		col = th.TextDisabled
	case s.Outside:
		col = th.TextMuted
	}
	switch {
	case s.Selected:
		bg, on := accentLabel(th)
		if s.Disabled {
			bg = Mix(bg, th.Window, 0.55)
		}
		p.FillCircle(cx, cy, rad, bg)
		col = on
	case s.Hovered && !s.Disabled:
		p.FillCircle(cx, cy, rad, th.Hover)
	}
	if s.Today && !s.Selected {
		p.StrokeCircle(cx, cy, rad-0.5, 1, th.Accent)
	}
	if s.Cursor {
		p.StrokeCircle(cx, cy, rad+th.FocusWidth/2, th.FocusWidth, th.Accent.WithAlpha(170))
	}
	ds := c.localeData().days[day.Day()]
	w := f.Advance(ds)
	p.DrawText(f, ds, cx-w/2, cy-f.Metrics().LineHeight()/2, col)
}

// --- input ---

func (c *Calendar) setHover(i int) {
	if i != c.hover {
		c.hover = i
		c.Invalidate()
	}
}

// moveCursor puts the keyboard cursor on day, showing its month, if it
// can be shown.
func (c *Calendar) moveCursor(day time.Time) {
	day = c.dayOf(day)
	if !c.Min.IsZero() && day.Before(c.dayOf(c.Min)) {
		day = c.dayOf(c.Min)
	}
	if !c.Max.IsZero() && day.After(c.dayOf(c.Max)) {
		day = c.dayOf(c.Max)
	}
	c.cursor = day
	c.year, c.month = day.Year(), day.Month()
	c.Invalidate()
}

func (c *Calendar) pick(day time.Time) {
	if c.Disabled() || !c.Selectable(day) {
		return
	}
	day = c.dayOf(day)
	c.cursor = day
	if day.Month() != c.month || day.Year() != c.year {
		c.year, c.month = day.Year(), day.Month()
	}
	c.sel = day
	c.Invalidate()
	// Picking the chosen day again calls OnChange too, so that a date
	// picker closes its popover.
	c.bound.report(day, c.Selected, func(day time.Time) {
		if c.OnChange != nil {
			c.OnChange(day)
		}
	})
}

func (c *Calendar) step(months int) {
	if !c.canShow(months) {
		return
	}
	d := c.cursor
	// Keep the day of the month, clamped to the target month's length.
	t := c.date(d.Year(), d.Month()+time.Month(months), 1)
	last := c.date(t.Year(), t.Month()+1, 0).Day()
	c.moveCursor(c.date(t.Year(), t.Month(), min(d.Day(), last)))
}

// Event handles an input event for the Calendar and reports whether it used it (Widget).
func (c *Calendar) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerMove, PointerEnter:
			c.setHover(c.hitTest(e.Pos))
		case PointerLeave:
			c.setHover(-1)
		case PointerDown:
			return e.Button == window.ButtonLeft
		case PointerUp:
			if e.Button != window.ButtonLeft || c.Disabled() {
				return false
			}
			switch i := c.hitTest(e.Pos); {
			case i == calPrev:
				c.step(-1)
			case i == calNext:
				c.step(1)
			case i >= 0:
				c.pick(c.cellDay(i))
			}
			return true
		case PointerScroll:
			if e.Scroll.Y > 0 {
				c.step(1)
			} else if e.Scroll.Y < 0 {
				c.step(-1)
			}
			return true
		}
	case *KeyEvent:
		if !e.Pressed || c.Disabled() || commandMods(e) {
			return false
		}
		d := c.cursor
		w := c.localeData().week
		shift := e.Mods.Has(window.ModShift)
		switch e.Key {
		case window.KeyLeft, window.KeyRight:
			// The arrows move visually: left is the next day in a
			// right-to-left grid.
			step := 1
			if (e.Key == window.KeyLeft) != c.rtl() {
				step = -1
			}
			c.moveCursor(c.addDays(d, step))
		case window.KeyUp:
			c.moveCursor(c.addDays(d, -7))
		case window.KeyDown:
			c.moveCursor(c.addDays(d, 7))
		case window.KeyHome:
			c.moveCursor(c.addDays(d, -((int(d.Weekday()) - int(w.FirstDay) + 7) % 7)))
		case window.KeyEnd:
			c.moveCursor(c.addDays(d, 6-((int(d.Weekday())-int(w.FirstDay)+7)%7)))
		case window.KeyPageUp:
			if shift {
				c.step(-12)
			} else {
				c.step(-1)
			}
		case window.KeyPageDown:
			if shift {
				c.step(12)
			} else {
				c.step(1)
			}
		case window.KeyEnter, window.KeyKPEnter, window.KeySpace:
			c.pick(d)
		default:
			return false
		}
		return true
	}
	return false
}

// PaintsHover reports that the calendar paints the hovered day.
func (c *Calendar) PaintsHover() bool { return true }

// --- accessibility ---

// Access describes the calendar as a grid of day cells, named by their
// full dates, with previous and next month buttons.
func (c *Calendar) Access(ac *AccessContext) {
	n := c.localeData()
	str := stringsOf(c)
	ac.Node.Role = a11y.RoleTable
	ac.Node.Name = n.title.Format(time.Date(c.year, c.month, 15, 12, 0, 0, 0, time.UTC))
	for _, next := range []bool{false, true} {
		k, d, name := calPrev, -1, str.PreviousMonth
		if next {
			k, d, name = calNext, 1, str.NextMonth
		}
		b := ac.Virtual(k, c.arrowRect(next))
		b.Role = a11y.RoleButton
		b.Name = name
		b.Actions = []a11y.Action{a11y.Click}
		if !c.canShow(d) {
			b.States |= a11y.Disabled
		}
	}
	first := c.firstCell()
	for i := 0; i < 42; i++ {
		day := c.addDays(first, i)
		s := c.state(i, day)
		v := ac.Virtual(i, c.cellRect(i))
		v.Role = a11y.RoleTableCell
		v.Name = n.full.Format(time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, time.UTC))
		v.States |= a11y.Selectable
		if s.Selected {
			v.States |= a11y.Selected
		}
		if s.Disabled {
			v.States |= a11y.Disabled
		}
		v.Actions = []a11y.Action{a11y.Click}
	}
	if i := c.cellOf(c.cursor); i >= 0 {
		ac.FocusVirtual(i)
	}
}

// AccessRequest picks a day or changes the month.
func (c *Calendar) AccessRequest(key int, r a11y.Request) bool {
	if r.Kind != a11y.DoAction || r.Action != a11y.Click || c.Disabled() {
		return false
	}
	switch {
	case key == calPrev:
		c.step(-1)
	case key == calNext:
		c.step(1)
	case key >= 0 && key < 42:
		c.pick(c.cellDay(key))
	default:
		return false
	}
	return true
}
