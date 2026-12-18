package widget

import (
	"strings"
	"time"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
	"git.radon.win/radon/radui-go/v2/window"
)

// SettingsView is a ready-made preferences page: a sidebar of
// categories (pages) on the start side, and on the other side a search
// field above the current page, which shows titled sections of rows.
// Each row is a label, an optional description under it, and a control
// at the end of the line (a Switch, Dropdown, SpinBox, Button or any
// other widget):
//
//	v := widget.NewSettingsView()
//	v.AddPage("General", nil,
//		widget.NewSettingsSection("Startup",
//			widget.NewSettingsRow("Open last project", "Reopen the project you had open when you quit.", reopen),
//		),
//	)
//	v.AddPage("Appearance", nil, ...)
//
// The rows hold plain widgets, so the view knows nothing about where
// the values live: wire each control's OnChange (or a binding) to the
// app's settings store as usual.
//
// Typing in the search field shows, in place of the current page, every
// row of every page whose label, description, Keywords, section title or
// page title contains each word of the query (ignoring case), under its
// page and section titles; with no match it shows an empty state
// (Strings.NoResults). Picking a page in the sidebar clears the search.
// Primary+F anywhere in the view puts the keyboard in the search field,
// and Escape there clears it.
//
// With one page or none the sidebar is hidden. In a right-to-left
// layout (Base.SetDirection) the whole view is mirrored.
//
// Status: experimental (2.1). Tested with an offscreen Root only, not
// yet on a real desktop or with a screen reader.
//
// Make one with NewSettingsView; the zero SettingsView is not usable.
type SettingsView struct {
	Flex
	// OnPageChange is called when the user picks a page in the sidebar,
	// with its index. SetPage does not call it.
	OnPageChange func(page int)

	sidebar *List
	search  *SearchField
	body    *Flex
	scroll  *ScrollView
	empty   *EmptyState
	pages   []*SettingsPage
	page    int
	query   []string // the query's words, in lower case
}

// settingsSidebarWidth and settingsContentWidth are the sidebar's width
// and the widest the page column grows, in logical pixels.
const (
	settingsSidebarWidth = 200
	settingsContentWidth = 720
)

// NewSettingsView returns a settings view with no pages.
func NewSettingsView() *SettingsView {
	v := &SettingsView{}
	v.Axis, v.Align, v.Gap = Horizontal, AlignStretch, 0

	v.sidebar = NewList(0, func(i int) string { return v.pages[i].Title() })
	v.sidebar.PaintRow = v.paintSidebarRow
	v.sidebar.OnSelect = v.sidebarSelected
	WithSize(v.sidebar, settingsSidebarWidth, 0)
	v.sidebar.Margin = Insets{Top: 8, Right: 0, Bottom: 8, Left: 8}

	v.search = NewSearchField("", v.filter)
	v.search.Delay = 150 * time.Millisecond

	v.empty = NewEmptyState(searchIcon, "", "")
	v.empty.SetHidden(true)
	v.body = Column(v.empty)
	v.body.Gap = 24
	v.body.Padding = Insets{Top: 4, Right: 16, Bottom: 16, Left: 16}
	v.scroll = NewScrollView(newSettingsCenter(v.body))
	v.scroll.SetAxes(false, true)
	v.scroll.Grow = 1

	top := newSettingsCenter(Padded(Insets{Top: 12, Right: 16, Bottom: 8, Left: 16}, v.search))
	main := Column(top, v.scroll)
	main.Gap = 0
	main.Grow, main.Shrink = 1, 1
	v.SetChildren(v.sidebar, main)
	v.apply()
	v.stringsChanged()
	return v
}

// stringsChanged takes the search field's text and the empty state's
// title from the Root's Strings.
func (v *SettingsView) stringsChanged() {
	str := stringsOf(v)
	v.search.Placeholder, v.search.Label = str.SearchSettings, str.SearchSettings
	v.sidebar.Label = str.SettingsCategories
	v.empty.SetTitle(str.NoResults)
}

// AddPage adds a page titled title to the sidebar, with an optional
// icon (nil for none) drawn before the title, and the given sections,
// and returns it. The first page added is the current one.
func (v *SettingsView) AddPage(title string, icon Icon, sections ...*SettingsSection) *SettingsPage {
	p := &SettingsPage{view: v, icon: icon}
	p.Axis, p.Align, p.Gap = Vertical, AlignStretch, 16
	p.title = NewLabel(title)
	p.title.Role = TypeTitle
	p.title.Wrap = true
	p.SetChildren(p.title)
	p.addSections(sections)
	v.pages = append(v.pages, p)
	v.body.Insert(len(v.body.Children())-1, p)
	v.sidebar.SetCount(len(v.pages))
	v.apply()
	return p
}

// Pages returns the pages in sidebar order. The slice is the view's
// own; do not modify it.
func (v *SettingsView) Pages() []*SettingsPage { return v.pages }

// Page returns the index of the current page, the one shown when the
// search field is empty, or -1 with no pages.
func (v *SettingsView) Page() int {
	if len(v.pages) == 0 {
		return -1
	}
	return v.page
}

// SetPage makes page i current and clears the search, without calling
// OnPageChange. An i out of range is ignored.
func (v *SettingsView) SetPage(i int) {
	if i < 0 || i >= len(v.pages) {
		return
	}
	v.page = i
	v.SetQuery("")
	v.apply()
	v.scroll.ScrollTo(gfx.Point{})
}

// SearchField returns the search field, to change its placeholder or
// delay. Its OnSearch belongs to the view.
func (v *SettingsView) SearchField() *SearchField { return v.search }

// Query returns the search text.
func (v *SettingsView) Query() string { return v.search.Text() }

// SetQuery puts s in the search field and filters the rows at once.
func (v *SettingsView) SetQuery(s string) {
	if v.search.Text() != s {
		v.search.SetText(s)
	}
	v.filter(s)
}

// filter is the search field's OnSearch.
func (v *SettingsView) filter(s string) {
	q := strings.Fields(strings.ToLower(s))
	if strings.Join(q, " ") == strings.Join(v.query, " ") {
		return
	}
	v.query = q
	v.apply()
	v.scroll.ScrollTo(gfx.Point{})
}

// Matches reports whether row r would be shown for the search query,
// which is how the view filters: every word of the query, ignoring
// case, is in the row's label, description or Keywords, or in the title
// of its section or page. An empty query matches every row.
func (r *SettingsRow) Matches(query string) bool {
	return r.matches(strings.Fields(strings.ToLower(query)))
}

func (r *SettingsRow) matches(words []string) bool {
	if len(words) == 0 {
		return true
	}
	var hay strings.Builder
	hay.WriteString(r.title.Text())
	hay.WriteByte('\n')
	hay.WriteString(r.desc.Text())
	for _, k := range r.Keywords {
		hay.WriteByte('\n')
		hay.WriteString(k)
	}
	if s := r.section; s != nil {
		hay.WriteByte('\n')
		hay.WriteString(s.title.Text())
		if p := s.page; p != nil {
			hay.WriteByte('\n')
			hay.WriteString(p.title.Text())
		}
	}
	h := strings.ToLower(hay.String())
	for _, w := range words {
		if !strings.Contains(h, w) {
			return false
		}
	}
	return true
}

// apply shows and hides pages, sections and rows for the current page
// and query.
func (v *SettingsView) apply() {
	if v == nil {
		return
	}
	if v.page >= len(v.pages) {
		v.page = max(0, len(v.pages)-1)
	}
	searching := len(v.query) > 0
	found := false
	for i, p := range v.pages {
		pageAny := false
		for _, s := range p.sections {
			secAny := false
			for _, r := range s.rows {
				show := !r.userHidden && (!searching || r.matches(v.query))
				r.Base.SetHidden(!show)
				secAny = secAny || show
			}
			// An empty section shows its title off the search.
			show := !s.userHidden && (secAny || !searching && len(s.rows) == 0)
			s.Base.SetHidden(!show)
			// A match in a section the app hid does not show its page.
			pageAny = pageAny || show
		}
		if searching {
			p.SetHidden(!pageAny)
		} else {
			p.SetHidden(i != v.page)
		}
		found = found || pageAny
	}
	v.empty.SetHidden(!searching || found)
	v.sidebar.SetHidden(len(v.pages) <= 1)
	if searching {
		v.sidebar.Select(-1)
	} else if len(v.pages) > 0 {
		v.sidebar.Select(v.page)
	}
	v.Relayout()
}

// sidebarSelected is the sidebar's OnSelect.
func (v *SettingsView) sidebarSelected() {
	i := v.sidebar.SelectedIndex()
	if i < 0 || i >= len(v.pages) {
		return
	}
	changed := i != v.page
	v.SetPage(i)
	if changed && v.OnPageChange != nil {
		v.OnPageChange(i)
	}
}

// paintSidebarRow draws a sidebar entry: the page's icon, if any, then
// its title, mirrored in a right-to-left layout.
func (v *SettingsView) paintSidebarRow(p *Painter, i int, r gfx.Rect, st RowState) {
	t := p.Theme
	pg := v.pages[i]
	col := t.Text
	if st.Selected {
		col = t.SelectionText
	}
	rtl := p.Direction() == DirRTL
	x, w := r.X+t.Padding, r.W-2*t.Padding
	// Titles line up: with an icon on any page, every page gets the
	// room for one.
	if v.anyIcon() {
		sz := min(t.FontSize+4, r.H-4)
		ir := gfx.Rect{X: x, Y: r.Y + (r.H-sz)/2, W: sz, H: sz}
		if rtl {
			ir.X = r.X + r.W - t.Padding - sz
		}
		if pg.icon != nil {
			pg.icon(p, ir, col)
		}
		w -= sz + t.Padding
		if !rtl {
			x += sz + t.Padding
		}
	}
	if w <= 0 {
		return
	}
	align := text.AlignStart
	if rtl {
		align = text.AlignEnd
	}
	lay := t.Body().Layout(pg.Title(), text.Options{MaxWidth: w, Truncate: true, Align: align})
	p.DrawLayout(lay, x, r.Y+(r.H-lay.Height)/2, col)
}

func (v *SettingsView) anyIcon() bool {
	for _, p := range v.pages {
		if p.icon != nil {
			return true
		}
	}
	return false
}

// Event puts the keyboard in the search field on Primary+F, from
// anywhere in the view.
func (v *SettingsView) Event(e Event) bool {
	k, ok := e.(*KeyEvent)
	if ok && k.Pressed && k.Shortcut(window.ModPrimary, window.KeyF) {
		v.search.Focus()
		v.search.Select(0, len(v.search.Text()))
		return true
	}
	return false
}

// settingsCenter centres its one child, as wide as it is up to
// settingsContentWidth.
type settingsCenter struct{ Base }

func newSettingsCenter(w Widget) *settingsCenter {
	c := &settingsCenter{}
	c.SetChildren(w)
	return c
}

func (c *settingsCenter) childWidth(w float64) float64 { return min(w, settingsContentWidth) }

// Measure takes the full width offered and the child's height.
func (c *settingsCenter) Measure(cs Constraints) Size {
	w := cs.MaxW
	if w >= Inf {
		w = settingsContentWidth
	}
	cw := c.childWidth(w)
	s := MeasureChild(c.children[0], Constraints{MinW: cw, MaxW: cw, MaxH: cs.MaxH})
	return cs.Clamp(Size{W: w, H: s.H})
}

// Arrange centres the child.
func (c *settingsCenter) Arrange() {
	cw := c.childWidth(c.rect.W)
	c.children[0].WidgetBase().SetRect(gfx.Rect{X: (c.rect.W - cw) / 2, W: cw, H: c.rect.H})
}

// SettingsPage is one category of a SettingsView: a title and sections.
// Make one with SettingsView.AddPage.
type SettingsPage struct {
	Flex
	view     *SettingsView
	title    *Label
	icon     Icon
	sections []*SettingsSection
}

// Title returns the page's title.
func (p *SettingsPage) Title() string { return p.title.Text() }

// SetTitle changes the page's title, in the sidebar and above the page.
func (p *SettingsPage) SetTitle(s string) {
	p.title.SetText(s)
	p.view.sidebar.Refresh()
	p.view.apply()
}

// Add appends sections to the page.
func (p *SettingsPage) Add(sections ...*SettingsSection) {
	p.addSections(sections)
	p.view.apply()
}

func (p *SettingsPage) addSections(sections []*SettingsSection) {
	for _, s := range sections {
		if s == nil {
			continue
		}
		if s.page != nil {
			panic("widget: SettingsSection added to two pages")
		}
		s.page = p
		p.sections = append(p.sections, s)
		p.Flex.Add(s)
	}
}

// Sections returns the page's sections. The slice is the page's own;
// do not modify it.
func (p *SettingsPage) Sections() []*SettingsSection { return p.sections }

// Access exposes the page as a group named by its title.
func (p *SettingsPage) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleGroup
	c.Node.Name = p.title.Text()
}

// SettingsSection is a titled group of rows on a SettingsPage, drawn as
// a box with a line between rows. Make one with NewSettingsSection.
type SettingsSection struct {
	Flex
	page       *SettingsPage
	title      *Label
	box        *settingsBox
	rows       []*SettingsRow
	userHidden bool
}

// NewSettingsSection returns a section titled title ("" for none)
// holding rows.
func NewSettingsSection(title string, rows ...*SettingsRow) *SettingsSection {
	s := &SettingsSection{}
	s.Axis, s.Align, s.Gap = Vertical, AlignStretch, 6
	s.title = NewLabel(title)
	s.title.Role = TypeLabel
	s.title.Wrap = true
	s.title.Margin = Insets{Left: 4, Right: 4}
	s.title.SetHidden(title == "")
	s.box = &settingsBox{}
	s.box.Axis, s.box.Align, s.box.Gap = Vertical, AlignStretch, 0
	s.SetChildren(s.title, s.box)
	s.addRows(rows)
	return s
}

// Title returns the section's title.
func (s *SettingsSection) Title() string { return s.title.Text() }

// SetTitle changes the section's title; "" hides it.
func (s *SettingsSection) SetTitle(t string) {
	s.title.SetText(t)
	s.title.SetHidden(t == "")
	s.refilter()
}

// Add appends rows to the section.
func (s *SettingsSection) Add(rows ...*SettingsRow) {
	s.addRows(rows)
	s.refilter()
}

func (s *SettingsSection) addRows(rows []*SettingsRow) {
	for _, r := range rows {
		if r == nil {
			continue
		}
		if r.section != nil {
			panic("widget: SettingsRow added to two sections")
		}
		r.section = s
		s.rows = append(s.rows, r)
		s.box.Flex.Add(r)
	}
}

// Rows returns the section's rows. The slice is the section's own; do
// not modify it.
func (s *SettingsSection) Rows() []*SettingsRow { return s.rows }

// SetHidden hides the section whatever the search, or shows it again
// where the search lets it. (The view hides sections with no matching
// rows on its own; this is for the app's choice, such as a section that
// does not apply on this platform.)
//
// This method shadows Base.SetHidden. Base.SetHidden, called through
// WidgetBase or any Widget, changes only what is shown now, and the
// view undoes it at its next filter. Hidden reports whether the section
// is hidden now, by the app or by the search, not the app's choice.
func (s *SettingsSection) SetHidden(h bool) {
	s.userHidden = h
	if s.page == nil {
		s.Base.SetHidden(h)
		return
	}
	s.refilter()
}

func (s *SettingsSection) refilter() {
	if s.page != nil {
		s.page.view.apply()
	}
}

// Access exposes the section as a group named by its title.
func (s *SettingsSection) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleGroup
	c.Node.Name = s.title.Text()
}

// settingsBox holds a section's rows on the theme's Surface colour,
// with a border and a line between visible rows.
type settingsBox struct{ Flex }

// Paint draws the box and the lines between rows.
func (b *settingsBox) Paint(p *Painter) {
	t := p.Theme
	r := b.Bounds()
	rad := t.Radius + 2
	p.FillRound(r, rad, t.Surface)
	first := true
	for _, c := range b.children {
		cb := c.WidgetBase()
		if cb.hidden {
			continue
		}
		if !first {
			y := cb.rect.Y
			p.Fill(gfx.Rect{X: r.X + 12, Y: y - 0.5, W: max(0, r.W-24), H: 1}, t.Border)
		}
		first = false
	}
}

// PaintOver draws the border over the rows.
func (b *settingsBox) PaintOver(p *Painter) {
	p.StrokeRound(b.Bounds(), p.Theme.Radius+2, 1, p.Theme.Border)
}

// SettingsRow is one setting: a label, an optional description under
// it in smaller, muted text, and a control at the end of the line. The
// control is any widget, so it works the same whether the app wires its
// OnChange by hand or binds it to a value. The label names the control
// for screen readers unless the control's own Label does, and the
// description becomes its description.
//
// Make one with NewSettingsRow.
type SettingsRow struct {
	Flex
	// Keywords are more words the search finds the row by, such as
	// "dark" and "theme" for a row labelled "Appearance". They are not
	// shown. Set them before adding the row; a change takes effect at
	// the next search.
	Keywords []string

	section    *SettingsSection
	title      *Label
	desc       *Label
	control    Widget
	userHidden bool
}

// NewSettingsRow returns a row labelled label, with description under
// it ("" for none) and control (nil for none) at the end of the line.
func NewSettingsRow(label, description string, control Widget) *SettingsRow {
	r := &SettingsRow{control: control}
	r.Axis, r.Align, r.Gap = Horizontal, AlignCenter, 16
	r.Padding = Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}
	r.title = NewLabel(label)
	r.title.Wrap = true
	r.desc = NewLabel(description)
	r.desc.Wrap, r.desc.Muted, r.desc.Role = true, true, TypeSmall
	r.desc.SetHidden(description == "")
	text := Column(r.title, r.desc)
	text.Gap = 2
	text.Grow, text.Shrink = 1, 1
	if control != nil {
		r.SetChildren(text, control)
		cb := control.WidgetBase()
		if cb.formLabel == "" {
			cb.formLabel = label
		}
		if cb.formDesc == "" {
			cb.formDesc = description
		}
	} else {
		r.SetChildren(text)
	}
	return r
}

// Title returns the row's label.
func (r *SettingsRow) Title() string { return r.title.Text() }

// Description returns the row's description.
func (r *SettingsRow) Description() string { return r.desc.Text() }

// SetDescription changes the description; "" hides it. The control's
// accessible description follows it unless the control already had
// another one when the row was made, as in NewSettingsRow.
func (r *SettingsRow) SetDescription(s string) {
	old := r.desc.Text()
	r.desc.SetText(s)
	r.desc.SetHidden(s == "")
	if r.control != nil {
		if cb := r.control.WidgetBase(); cb.formDesc == old {
			cb.formDesc = s
			cb.accessChanged()
		}
	}
	r.refilter()
}

// Control returns the row's control, or nil.
func (r *SettingsRow) Control() Widget { return r.control }

// SetHidden hides the row whatever the search, or shows it again where
// the search lets it, such as for a setting that applies only while
// another is on.
//
// This method shadows Base.SetHidden. Base.SetHidden, called through
// WidgetBase or any Widget, changes only what is shown now, and the
// view undoes it at its next filter. Hidden reports whether the row is
// hidden now, by the app or by the search, not the app's choice.
func (r *SettingsRow) SetHidden(h bool) {
	r.userHidden = h
	if r.section == nil {
		r.Base.SetHidden(h)
		return
	}
	r.refilter()
}

func (r *SettingsRow) refilter() {
	if r.section != nil {
		r.section.refilter()
	}
}
