package widget

import (
	"unicode/utf8"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
	"git.radon.win/radon/radui-go/v2/window"
)

// NavMode is how a NavView shows its sidebar.
type NavMode uint8

const (
	NavExpanded NavMode = iota // a sidebar of icons and labels beside the page
	NavRail                    // a narrow sidebar of icons only beside the page
	NavDrawer                  // no sidebar; a button above the page opens it over the page
)

// NavView sizes, in logical pixels.
const (
	// DefaultNavSidebarWidth is the width of an expanded sidebar when
	// NavView.SidebarWidth is zero.
	DefaultNavSidebarWidth = 220
	// DefaultNavRailWidth is the NavView width below which the sidebar
	// collapses to icons when NavView.RailWidth is zero.
	DefaultNavRailWidth = 720
	// DefaultNavDrawerWidth is the NavView width below which the
	// sidebar becomes a drawer when NavView.DrawerWidth is zero.
	DefaultNavDrawerWidth = 480
)

// NavView is the sidebar shell of many apps (a podcast player, a photo
// manager, a chat or settings window): a sidebar of destinations, each
// an icon, a label and an optional badge (an unread count), grouped
// under optional section titles, and beside it the page of the chosen
// destination. Choosing another destination shows its page; the others
// stay in the tree, hidden, so each keeps its state.
//
// The sidebar adapts to the NavView's width (see NavMode): expanded
// when wide, icons only (with the labels as tooltips) below RailWidth,
// and a drawer below DrawerWidth, opened over the page by the button
// above it, and closed by choosing a destination, Escape or a click
// beside it. The button at the top of the sidebar collapses it to icons
// and back (SetCollapsed); NoAdapt keeps that choice at every width.
// While the width alone calls for icons only, the button is disabled.
//
// Mouse and touch: a press on a destination chooses it. Keyboard: Tab
// goes from the sidebar button to the sidebar, then into the page; the
// sidebar is one Tab stop; Up and Down move among the destinations,
// Home and End to the first and last, and Enter or Space chooses the
// one marked; Ctrl+Page Down and Ctrl+Page Up choose the next and
// previous from anywhere inside. Each choice the user makes calls
// OnChange; Select does not. In a right-to-left subtree the sidebar is
// at the right.
//
// Assistive technologies see the sidebar as a list (named by
// Strings.Navigation, or Base.Label) of destinations with the shown
// one selected and its badge as the description.
//
// Make one with NewNavView; the zero NavView is not usable.
//
// Experimental: new in 2.1 and tested only in the package's tests
// (offscreen, with the test fonts), not yet with a screen reader or in
// an application on a desktop; its look may still change.
type NavView struct {
	Base
	// OnChange, if set, is called with the index of the destination
	// the user chooses. It is not called by Select, nor for a press on
	// the destination already shown.
	OnChange func(index int)
	// OnCollapse, if set, is called after the user collapses the
	// sidebar to icons or expands it with its button, so the app can
	// remember the choice. SetCollapsed does not call it.
	OnCollapse func(collapsed bool)

	// SidebarWidth is the expanded sidebar's width, and the drawer's.
	// Zero means DefaultNavSidebarWidth.
	SidebarWidth float64
	// RailWidth is the NavView width below which the sidebar shows
	// only icons. Zero means DefaultNavRailWidth.
	RailWidth float64
	// DrawerWidth is the NavView width below which the sidebar becomes
	// a drawer. Zero means DefaultNavDrawerWidth.
	DrawerWidth float64
	// NoAdapt keeps the sidebar expanded, or collapsed to icons by
	// SetCollapsed, at every width.
	NoAdapt bool

	items     []*navRow // destinations and section titles, in order
	dests     []*navRow // destinations only, by index
	pages     []Widget
	sel       int
	collapsed bool
	open      bool // the drawer is open
	mode      NavMode
	list      *navList
	scroll    *ScrollView
	panel     *navPanel // holds scroll and paints the sidebar's background
	toggle    *Button
	scrim     *navScrim
	bound     bindSlot[int] // BindSelected
}

// NewNavView returns a NavView with no destinations; add them with
// AddItem, and section titles with AddSection.
func NewNavView() *NavView {
	n := &NavView{sel: -1}
	n.list = &navList{n: n, cursor: -1}
	n.list.SetFocusable(true)
	n.scroll = NewScrollView(n.list)
	n.panel = &navPanel{n: n}
	n.panel.SetChildren(n.scroll)
	n.toggle = NewIconButton(hamburger, englishStrings.ToggleNavigation, n.userToggle)
	n.scrim = &navScrim{n: n}
	n.scrim.SetHidden(true)
	n.SetChildren(n.toggle, n.panel, n.scrim)
	return n
}

// order puts the children in Tab order (the sidebar button, the
// sidebar, the pages) while keeping what overlaps painted in the right
// order: in NavDrawer mode the drawer comes after the pages and the
// scrim, so it covers them; the button never overlaps a page.
func (n *NavView) order() {
	kids := make([]Widget, 0, len(n.children))
	kids = append(kids, n.toggle)
	if n.mode != NavDrawer {
		kids = append(kids, n.panel)
	}
	kids = append(kids, n.pages...)
	kids = append(kids, n.scrim)
	if n.mode == NavDrawer {
		kids = append(kids, n.panel)
	}
	if len(kids) != len(n.children) {
		return // children the NavView did not add: leave them alone
	}
	if copy(n.children, kids) > 0 {
		n.Invalidate()
		n.accessChanged()
	}
}

// hamburger draws three short lines: the sidebar button's icon.
func hamburger(p *Painter, r gfx.Rect, c gfx.Color) {
	w := r.W * 0.7
	x := r.X + (r.W-w)/2
	for i := -1; i <= 1; i++ {
		y := r.Y + r.H/2 + float64(i)*r.H*0.25
		p.Line(x, y, x+w, y, 1.6, c)
	}
}

// AddSection adds a section title after the destinations added so far
// and returns n, so calls chain. In an icons-only sidebar it shows as
// a line.
func (n *NavView) AddSection(title string) *NavView {
	row := &navRow{n: n, index: -1, label: title}
	n.items = append(n.items, row)
	n.list.Add(row)
	return n
}

// AddItem adds a destination: its icon (nil for none; an icons-only
// sidebar then shows the label's first letter), its label and its page,
// and returns n, so calls chain. The NavView takes page as a child (a
// page that had another parent is removed from it). The first
// destination added is shown.
func (n *NavView) AddItem(ic Icon, label string, page Widget) *NavView {
	if page == nil {
		page = &Spacer{}
	}
	row := &navRow{n: n, index: len(n.dests), icon: ic, label: label}
	n.items = append(n.items, row)
	n.dests = append(n.dests, row)
	n.pages = append(n.pages, page)
	n.list.Add(row)
	page.WidgetBase().hidden = true
	n.Insert(0, page)
	n.order()
	if n.sel < 0 {
		n.Select(0)
	}
	return n
}

// anyIcon reports whether a destination has an icon.
func (n *NavView) anyIcon() bool {
	for _, d := range n.dests {
		if d.icon != nil {
			return true
		}
	}
	return false
}

// Len returns the number of destinations (section titles not counted).
func (n *NavView) Len() int { return len(n.dests) }

// ItemLabel returns destination i's label. It panics if i is not in
// [0, Len).
func (n *NavView) ItemLabel(i int) string { return n.dests[i].label }

// Page returns destination i's page. It panics if i is not in [0, Len).
func (n *NavView) Page(i int) Widget { return n.pages[i] }

// Badge returns destination i's badge text. It panics if i is not in
// [0, Len).
func (n *NavView) Badge(i int) string { return n.dests[i].badge }

// SetBadge shows text, such as an unread count, in a pill at the end of
// destination i (a dot on its icon when only icons show); "" removes
// it. It panics if i is not in [0, Len).
func (n *NavView) SetBadge(i int, text string) {
	d := n.dests[i]
	if d.badge != text {
		d.badge, d.blay = text, nil
		d.Invalidate()
		n.list.accessChanged()
	}
}

// Selected returns the index of the destination shown, or -1 when there
// are none.
func (n *NavView) Selected() int { return n.sel }

// Select shows destination i's page without calling OnChange. Values
// outside the destinations are ignored. If the keyboard focus was in
// the page shown before, it moves to the first widget in the new page
// that can take it, or else to the sidebar.
func (n *NavView) Select(i int) {
	if i < 0 || i >= len(n.pages) || i == n.sel {
		return
	}
	r := n.Root()
	hadFocus := n.sel >= 0 && r.focusWithin(n.pages[n.sel])
	defer func() {
		if hadFocus {
			n.focusPage(r)
		}
	}()
	if n.sel >= 0 {
		n.pages[n.sel].WidgetBase().SetHidden(true)
		n.dests[n.sel].Invalidate()
	}
	n.sel = i
	n.pages[i].WidgetBase().SetHidden(false)
	n.dests[i].Invalidate()
	n.list.cursor = -1
	n.list.accessChanged()
	n.Relayout()
}

// focusPage moves the focus to the shown page's first focusable
// widget, or else to the sidebar, or the button that opens it.
func (n *NavView) focusPage(r *Root) {
	if f := firstFocusable(n.pages[n.sel]); f != nil && canFocus(f, r) {
		r.SetFocus(f)
	} else if canFocus(n.list, r) {
		r.SetFocus(n.list)
	} else if canFocus(n.toggle, r) {
		r.SetFocus(n.toggle)
	}
}

// BindSelected keeps the destination shown and v in step until unbind:
// the NavView shows destination v's value now and whenever it changes
// (as Select: values outside the destinations are ignored), and the
// user's choices set v before OnChange is called. Binding again (or
// BindSelected(nil)) ends the previous binding. See Bind.
//
// Experimental: see Value.
func (n *NavView) BindSelected(v *Value[int]) (unbind func()) {
	return n.bound.bind(v, n.Select)
}

// pick shows destination i for the user, calling OnChange, and closes
// the drawer.
func (n *NavView) pick(i int) {
	if i < 0 || i >= len(n.pages) || n.Disabled() {
		return
	}
	n.SetDrawerOpen(false)
	if i == n.sel {
		return
	}
	n.Select(i)
	n.bound.report(i, n.Selected, func(i int) {
		if n.OnChange != nil {
			n.OnChange(i)
		}
	})
}

// Collapsed reports whether SetCollapsed or the user collapsed the
// sidebar to icons. Mode says how it shows at the current width.
func (n *NavView) Collapsed() bool { return n.collapsed }

// SetCollapsed collapses the sidebar to icons, or expands it, without
// calling OnCollapse. While the width calls for icons only or a drawer
// (and NoAdapt is false), that wins; the choice shows again when the
// NavView is wide enough.
func (n *NavView) SetCollapsed(collapsed bool) {
	if n.collapsed != collapsed {
		n.collapsed = collapsed
		n.Relayout()
		n.Invalidate()
	}
}

// Mode returns how the sidebar shows, as of the last layout.
func (n *NavView) Mode() NavMode { return n.mode }

// DrawerOpen reports whether the drawer is open.
func (n *NavView) DrawerOpen() bool { return n.open }

// SetDrawerOpen opens or closes the drawer. Opening it moves the
// keyboard focus into it; closing it moves the focus from it to the
// button that opens it. It does nothing unless Mode is NavDrawer.
func (n *NavView) SetDrawerOpen(open bool) {
	if n.open == open || (open && n.mode != NavDrawer) {
		return
	}
	r := n.Root()
	hadFocus := r != nil && r.focusWithin(n.panel)
	n.open = open
	n.scrim.SetHidden(!open)
	n.panel.SetHidden(n.mode == NavDrawer && !open)
	n.Relayout()
	n.Invalidate()
	if r == nil {
		return
	}
	if open {
		r.SetFocus(n.list)
	} else if hadFocus && canFocus(n.toggle, r) {
		r.SetFocus(n.toggle)
	}
}

// userToggle is the sidebar button: it opens or closes the drawer, or
// collapses or expands the sidebar.
func (n *NavView) userToggle() {
	if n.mode == NavDrawer {
		n.SetDrawerOpen(!n.open)
		return
	}
	n.SetCollapsed(!n.collapsed)
	if n.OnCollapse != nil {
		n.OnCollapse(n.collapsed)
	}
}

// stringsChanged names the sidebar button from the Root's table.
func (n *NavView) stringsChanged() {
	s := stringsOf(n).ToggleNavigation
	n.toggle.Label, n.toggle.Tooltip = s, s
	n.list.accessChanged()
}

func (n *NavView) sidebarW() float64 {
	if n.SidebarWidth > 0 {
		return n.SidebarWidth
	}
	return DefaultNavSidebarWidth
}

// railW is the width of an icons-only sidebar.
func (n *NavView) railW() float64 { return n.Theme().ControlHeight + 2*navPad + 2*navInset }

// topH is the height of the strip holding the sidebar button.
func (n *NavView) topH() float64 { return n.Theme().ControlHeight + 2*navPad }

// railAt is the width below which the sidebar shows only icons.
func (n *NavView) railAt() float64 {
	if n.RailWidth > 0 {
		return n.RailWidth
	}
	return DefaultNavRailWidth
}

// modeFor returns the mode at width w.
func (n *NavView) modeFor(w float64) NavMode {
	rail, drawer := n.railAt(), n.DrawerWidth
	if drawer <= 0 {
		drawer = DefaultNavDrawerWidth
	}
	switch {
	case !n.NoAdapt && w < drawer:
		return NavDrawer
	case n.collapsed || (!n.NoAdapt && w < rail):
		return NavRail
	}
	return NavExpanded
}

// NavView metrics, in logical pixels.
const (
	navPad   = 6 // around the sidebar button
	navInset = 6 // a row's highlight inside the sidebar
	navIcon  = 18
)

// Measure returns the sidebar beside the largest page (Widget).
func (n *NavView) Measure(c Constraints) Size {
	if n.Theme() == nil {
		return c.Clamp(Size{})
	}
	mode := n.modeFor(c.MaxW)
	side := 0.0
	switch mode {
	case NavExpanded:
		side = n.sidebarW() + 1
	case NavRail:
		side = n.railW() + 1
	}
	top := n.topH()
	list := MeasureChild(n.list, Constraints{MaxW: max(0, side-1), MaxH: c.MaxH})
	var ps Size
	for _, p := range n.pages {
		pc := Constraints{MaxW: max(0, c.MaxW-side), MaxH: c.MaxH}
		if mode == NavDrawer {
			pc.MaxH = max(0, c.MaxH-top)
		}
		s := MeasureChild(p, pc)
		ps.W, ps.H = max(ps.W, s.W), max(ps.H, s.H)
	}
	h := max(ps.H, list.H+top)
	if mode == NavDrawer {
		h = ps.H + top
	}
	return c.Clamp(Size{side + ps.W, h})
}

// Arrange places the sidebar, its button, the pages and the drawer's
// scrim (Widget).
func (n *NavView) Arrange() {
	W, H := n.rect.W, n.rect.H
	mode := n.modeFor(W)
	if mode != n.mode {
		n.mode = mode
		if mode != NavDrawer && n.open {
			n.open = false
		}
		n.order()
		n.accessChanged()
	}
	// Where the width alone calls for icons only, the button could not
	// expand the sidebar: it is disabled until the NavView is wider.
	n.toggle.SetDisabled(mode == NavRail && !n.NoAdapt && W < n.railAt())
	r := n.Root()
	hadFocus := r != nil && r.focusWithin(n.panel)
	top := n.topH()
	place := func(w Widget, r gfx.Rect) {
		if n.rtl() {
			r = mirrorX(r, W)
		}
		w.WidgetBase().SetRect(r)
	}
	ch := n.Theme().ControlHeight
	place(n.toggle, gfx.Rect{X: navPad + navInset, Y: navPad, W: ch, H: ch})
	side := 0.0
	var pageR gfx.Rect
	switch mode {
	case NavExpanded, NavRail:
		side = n.sidebarW()
		if mode == NavRail {
			side = n.railW()
		}
		side = min(side, W)
		n.panel.SetHidden(false)
		place(n.panel, gfx.Rect{Y: top, W: side, H: max(0, H-top)})
		pageR = gfx.Rect{X: side + 1, W: max(0, W-side-1), H: H}
	case NavDrawer:
		n.panel.SetHidden(!n.open)
		place(n.panel, gfx.Rect{Y: top, W: min(n.sidebarW(), W*0.85), H: max(0, H-top)})
		pageR = gfx.Rect{Y: top, W: W, H: max(0, H-top)}
	}
	n.scrim.SetHidden(!n.open)
	place(n.scrim, gfx.Rect{Y: top, W: W, H: max(0, H-top)})
	for _, p := range n.pages {
		place(p, pageR)
	}
	if hadFocus && !r.focusWithin(n.panel) && canFocus(n.toggle, r) {
		r.SetFocus(n.toggle) // the sidebar became a closed drawer
	}
}

// Paint draws the line beside the sidebar, or under the drawer's
// button strip (Widget).
func (n *NavView) Paint(p *Painter) {
	t := p.Theme
	if n.mode == NavDrawer {
		p.Fill(gfx.Rect{Y: n.topH() - 1, W: n.rect.W, H: 1}, t.Border)
		return
	}
	side := n.panel.Rect().W
	bg := gfx.Rect{W: side, H: n.topH()} // behind the sidebar button
	line := gfx.Rect{X: side, W: 1, H: n.rect.H}
	if n.rtl() {
		bg, line = mirrorX(bg, n.rect.W), mirrorX(line, n.rect.W)
	}
	p.Fill(bg, navSidebarBg(t))
	p.Fill(line, t.Border)
}

// navSidebarBg is the sidebar's background: the window's, a shade
// towards the text.
func navSidebarBg(t *Theme) gfx.Color { return Mix(t.Window, t.Text, 0.03) }

// navPanel holds the sidebar's scroll view and paints its background,
// and the open drawer's shadow.
type navPanel struct {
	Base
	n *NavView
}

// Overflows is true while the drawer's shadow shows (Overflower).
func (pn *navPanel) Overflows() bool { return pn.n.open }

// Paint draws the sidebar's background (Widget).
func (pn *navPanel) Paint(p *Painter) {
	if pn.n.open {
		p.Shadow(pn.Bounds(), 0, 12, p.Theme.Shadow)
	}
	p.Fill(pn.Bounds(), navSidebarBg(p.Theme))
}

// Event takes Ctrl+Page Down and Ctrl+Page Up from anywhere inside, and
// Escape to close the drawer (Widget).
func (n *NavView) Event(e Event) bool {
	k, ok := e.(*KeyEvent)
	if !ok || !k.Pressed || len(n.dests) == 0 {
		return false
	}
	m := k.Mods &^ (window.ModCapsLock | window.ModNumLock)
	switch {
	case k.Key == window.KeyEscape && m == 0 && n.open:
		n.SetDrawerOpen(false)
	case k.Key == window.KeyPageDown && m == window.ModCtrl:
		n.pick((n.sel + 1) % len(n.dests))
	case k.Key == window.KeyPageUp && m == window.ModCtrl:
		n.pick((n.sel - 1 + len(n.dests)) % len(n.dests))
	default:
		return false
	}
	return true
}

// navScrim dims the page behind an open drawer; a press closes it.
type navScrim struct {
	Base
	n *NavView
}

// Paint dims the page (Widget).
func (s *navScrim) Paint(p *Painter) { p.Fill(s.Bounds(), p.Theme.Scrim) }

// Event closes the drawer on a press and takes every pointer event (Widget).
func (s *navScrim) Event(e Event) bool {
	if pe, ok := e.(*PointerEvent); ok {
		if pe.Kind == PointerDown {
			s.n.SetDrawerOpen(false)
		}
		return true
	}
	return false
}

// navList is the sidebar: a column of navRows, one Tab stop with a
// keyboard cursor. It is icons only (rail) when narrower than an
// expanded sidebar's half.
type navList struct {
	Base
	n      *NavView
	cursor int // the destination the keyboard marks; -1 means the selected one
}

func (l *navList) rail() bool { return l.railFor(l.rect.W) }

// railFor reports whether a sidebar w wide shows only icons.
func (l *navList) railFor(w float64) bool { return w < l.n.railW()+1 }

// Measure stacks the rows (Widget).
func (l *navList) Measure(c Constraints) Size {
	rail := l.railFor(c.MaxW)
	h := 0.0
	for _, r := range l.n.items {
		h += r.height(rail)
	}
	return c.Clamp(Size{c.MaxW, h + navPad})
}

// Arrange stacks the rows and gives each destination its tooltip when
// only icons show (Widget).
func (l *navList) Arrange() {
	rail := l.rail()
	y := 0.0
	for _, r := range l.n.items {
		h := r.height(rail)
		r.SetRect(gfx.Rect{Y: y, W: l.rect.W, H: h})
		y += h
		r.Tooltip = ""
		if rail && r.index >= 0 {
			r.Tooltip = r.label
		}
	}
}

func (l *navList) mark() int {
	if l.cursor >= 0 && l.cursor < len(l.n.dests) {
		return l.cursor
	}
	return l.n.sel
}

func (l *navList) moveTo(i int) {
	if len(l.n.dests) == 0 {
		return
	}
	i = min(max(i, 0), len(l.n.dests)-1)
	l.cursor = i
	if sv := l.n.scroll; sv != nil {
		sv.s.reveal(l.n.dests[i].Rect())
	}
	l.Invalidate()
	l.accessChanged()
}

// Event moves the cursor and chooses with the keyboard (Widget).
func (l *navList) Event(e Event) bool {
	k, ok := e.(*KeyEvent)
	if !ok || !k.Pressed || commandMods(k) || len(l.n.dests) == 0 {
		return false
	}
	if k.Mods&^(window.ModCapsLock|window.ModNumLock) != 0 {
		return false
	}
	switch k.Key {
	case window.KeyUp:
		l.moveTo(l.mark() - 1)
	case window.KeyDown:
		l.moveTo(l.mark() + 1)
	case window.KeyHome:
		l.moveTo(0)
	case window.KeyEnd:
		l.moveTo(len(l.n.dests) - 1)
	case window.KeyEnter, window.KeyKPEnter, window.KeySpace:
		l.n.pick(l.mark())
	default:
		return false
	}
	return true
}

// Access describes the sidebar as a list of destinations (Accessible).
func (l *navList) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleList
	if c.Node.Name == "" {
		c.Node.Name = l.n.Label
		if c.Node.Name == "" {
			c.Node.Name = stringsOf(l).Navigation
		}
	}
	for i, d := range l.n.dests {
		v := c.Virtual(i, d.Rect())
		v.Role = a11y.RoleListItem
		v.Name = d.label
		v.Description = d.badge
		v.States |= a11y.Selectable
		if i == l.n.sel {
			v.States |= a11y.Selected
		}
		v.Actions = []a11y.Action{a11y.Click}
	}
	if m := l.mark(); m >= 0 {
		c.FocusVirtual(m)
	}
}

// AccessRequest chooses destination key for an assistive technology
// (AccessActor).
func (l *navList) AccessRequest(key int, r a11y.Request) bool {
	if key < 0 || key >= len(l.n.dests) || r.Kind != a11y.DoAction || l.Disabled() {
		return false
	}
	switch r.Action {
	case a11y.Click:
		l.n.pick(key)
	case a11y.Focus:
		l.moveTo(key)
	default:
		return false
	}
	return true
}

// navRow is one destination (index >= 0) or section title (index -1).
type navRow struct {
	Base
	n     *NavView
	index int
	icon  Icon
	label string
	badge string
	lay   *text.Layout
	layW  float64 // the width lay was made for
	blay  *text.Layout
}

// layout returns the label laid out in f, truncated to width w.
func (r *navRow) layout(f *text.Face, w float64) *text.Layout {
	if r.lay == nil || r.layW != w {
		r.lay, r.layW = f.Layout(r.label, text.Options{MaxWidth: max(1, w), Truncate: true}), w
	}
	return r.lay
}

// height is the row's height.
func (r *navRow) height(rail bool) float64 {
	t := r.n.Theme()
	if r.index < 0 {
		if rail {
			return 9
		}
		return t.Font(TypeLabel).Metrics().LineHeight() + 14
	}
	return t.ControlHeight + 4
}

// ThemeChanged drops the cached layouts.
func (r *navRow) ThemeChanged() { r.lay, r.blay = nil, nil }

// PaintsHover reports that a destination paints its hover state.
func (r *navRow) PaintsHover() bool { return r.index >= 0 }

// Paint draws the destination or section title (Widget).
func (r *navRow) Paint(p *Painter) {
	t := p.Theme
	rail := r.n.list.rail()
	rtl := r.rtl()
	put := func(x gfx.Rect) gfx.Rect {
		if rtl {
			return mirrorX(x, r.rect.W)
		}
		return x
	}
	if r.index < 0 {
		if rail {
			p.Fill(gfx.Rect{X: navInset * 2, Y: 4, W: max(0, r.rect.W-navInset*4), H: 1}, t.Border)
			return
		}
		l := r.layout(t.Font(TypeLabel), r.rect.W-4*navInset)
		p.DrawLayout(l, put(gfx.Rect{X: 2 * navInset, W: l.Width}).X, r.rect.H-l.Height-4, t.TextMuted)
		return
	}
	dis := r.Disabled()
	box := gfx.Rect{X: navInset, Y: 2, W: max(0, r.rect.W-2*navInset), H: max(0, r.rect.H-4)}
	sel := r.index == r.n.sel
	switch {
	case sel:
		p.FillRound(box, t.Radius, t.Selection)
		p.FillRound(put(gfx.Rect{X: box.X, Y: box.Y + box.H*0.25, W: 3, H: box.H * 0.5}), 1.5, t.Accent)
	case r.Hovered() && !dis:
		p.FillRound(box, t.Radius, t.Hover)
	}
	fg := t.Text
	switch {
	case dis:
		fg = t.TextDisabled
	case sel:
		fg = t.SelectionText
	}
	iy := box.Y + (box.H-navIcon)/2
	if rail {
		ir := gfx.Rect{X: box.X + (box.W-navIcon)/2, Y: iy, W: navIcon, H: navIcon}
		if r.icon != nil {
			r.icon(p, ir, fg)
		} else if r.label != "" {
			ch, _ := utf8.DecodeRuneInString(r.label)
			l := t.Body().Layout(string(ch), text.Options{})
			p.DrawLayout(l, ir.X+(ir.W-l.Width)/2, ir.Y+(ir.H-l.Height)/2, fg)
		}
		if r.badge != "" {
			p.FillCircle(ir.X+ir.W+1, ir.Y+1, 3.5, t.Accent)
		}
	} else {
		// Labels line up after an icon column when any destination
		// has an icon.
		x := box.X + 10
		if r.icon != nil {
			r.icon(p, put(gfx.Rect{X: x, Y: iy, W: navIcon, H: navIcon}), fg)
		}
		if r.icon != nil || r.n.anyIcon() {
			x += navIcon + 10
		}
		end := box.X + box.W - 8
		if r.badge != "" {
			if r.blay == nil {
				r.blay = t.Font(TypeSmall).Layout(r.badge, text.Options{})
			}
			bw := max(r.blay.Height, r.blay.Width+10)
			pill := gfx.Rect{X: end - bw, Y: box.Y + (box.H-r.blay.Height-2)/2, W: bw, H: r.blay.Height + 2}
			pr := put(pill)
			p.FillRound(pr, pill.H/2, t.Accent)
			p.DrawLayout(r.blay, pr.X+(pr.W-r.blay.Width)/2, pr.Y+1, t.AccentText)
			end = pill.X - 6
		}
		l := r.layout(t.Body(), end-x)
		p.DrawLayout(l, put(gfx.Rect{X: x, W: l.Width}).X, box.Y+(box.H-l.Height)/2, fg)
	}
	l := r.n.list
	if l.focused && l.Root().WindowFocused() && r.index == l.mark() {
		p.FocusRing(box, t.Radius)
	}
}

// Event chooses the destination on a press (Widget).
func (r *navRow) Event(e Event) bool {
	pe, ok := e.(*PointerEvent)
	if !ok || r.index < 0 {
		return false
	}
	switch pe.Kind {
	case PointerDown:
		if pe.Button == window.ButtonLeft {
			r.n.pick(r.index)
			return true
		}
	case PointerUp:
		return pe.Button == window.ButtonLeft
	}
	return false
}
