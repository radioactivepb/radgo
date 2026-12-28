package widget

import (
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// MenuItem is an entry of a menu. Make items as literals (Sep makes a
// separator).
type MenuItem struct {
	// Label is the item's text. Action, if set, runs when the item is
	// chosen; Disabled items are drawn muted and cannot be chosen.
	Label string
	// Shortcut is shown at the right (the left in a right-to-left
	// layout), e.g. "Primary+S". In a MenuBar it
	// also binds the key: a press no widget or Root.OnKey used runs
	// Action (see MenuBar.Shortcut). Context menus only show it.
	//
	// It is read with window.ParseShortcut: write "Primary+S" for the
	// platform's usual shortcut (Command-S on macOS, Control-S elsewhere);
	// "Ctrl+" means the Control key on every platform. A label that parses
	// is shown, and read out to screen readers, in the platform's form
	// (window.Shortcut.String: "⌘S" or "Ctrl+S"); any other text is shown
	// as written and binds nothing. A shortcut that is a character
	// ("N", "Space", "Shift+M") does not run while that character is
	// typed into a text widget (see Root.OnKey).
	Shortcut string
	Action   func()
	Disabled bool
	// Checked draws a check mark when not nil and true.
	Checked *bool
	// Icon, if set, is drawn where the check mark goes (unchecked items
	// only), in the item's text colour.
	Icon Icon
	// Separator makes the item a divider line; other fields are ignored.
	Separator bool
	// Submenu opens to the side. An empty Submenu is the same as none.
	Submenu []*MenuItem
	// Role marks an item the platform keeps a place for. In a MenuBar
	// shown in the macOS menu bar (see MenuBar), items with a role move
	// to the application menu: About, Settings and Quit items (see
	// window.MenuRole). In menus drawn in the window it changes nothing.
	Role window.MenuRole

	act *Action // the action the item shows (Action.MenuItem), or nil
}

// Sep returns a separator item.
func Sep() *MenuItem { return &MenuItem{Separator: true} }

// menu is the popup shown for a list of items.
type menu struct {
	Base
	items  []*MenuItem
	hover  int
	layer  *Layer
	parent *menu
	child  *menu
	// childAt is the row child is the submenu of.
	childAt int
	// The items at hover and childAt, for setItems.
	hoverItem, childItem *MenuItem
	onDone               func()    // closes the whole menu tree
	rowY                 []float64 // row tops as shown, scroll applied; one more for the end
	lays                 []*text.Layout
	keys                 []*text.Layout

	// typed is the type-ahead of a Dropdown's list; other menus have
	// none. from is where it searches from while nothing is highlighted.
	typed *typeSearch
	from  int

	// A menu taller than the room it is given scrolls (issue #56).
	scroll     float64 // how far the rows are scrolled up
	scrolling  bool    // the rows do not fit; the scroll arrows show
	reveal     bool    // bring the hover into view at the next layout
	autoDir    int     // the pointer rests on the up (-1) or down (1) arrow
	autoCancel func()  // stops the arrow's repeating scroll
}

const menuPad = 4

// menuArrowH is the height of the scroll arrow bands at the top and
// bottom of a menu that scrolls.
const menuArrowH = 16

func (m *menu) itemH(it *MenuItem) float64 {
	if it.Separator {
		return 9
	}
	return m.Theme().ControlHeight - 4
}

// Measure lays out every item's label and shortcut and returns the menu's
// size, at least 160 wide.
func (m *menu) Measure(c Constraints) Size {
	th := m.Theme()
	f := th.Body()
	m.lays, m.keys = m.lays[:0], m.keys[:0]
	w, h := 160.0, 2.0*menuPad
	for _, it := range m.items {
		if it != nil {
			it.syncAction()
		}
		var l, k *text.Layout
		if !it.Separator {
			l = f.Layout(it.Label, text.Options{})
			lw := l.Width + 28 + 2*th.Padding
			if it.Shortcut != "" {
				k = f.Layout(shortcutText(it.Shortcut), text.Options{})
				lw += k.Width + 24
			}
			if len(it.Submenu) > 0 {
				lw += 20
			}
			w = max(w, lw)
		}
		m.lays, m.keys = append(m.lays, l), append(m.keys, k)
		h += m.itemH(it)
	}
	return c.Clamp(Size{w, h})
}

// Arrange computes the vertical position of each row. A menu given less
// height than it measured (a long menu on a short screen or window)
// scrolls: arrows at its top and bottom show there is more, and the
// rows scroll between them.
func (m *menu) Arrange() {
	m.layoutRows()
	if m.reveal && m.hover >= 0 {
		m.reveal = false
		m.ensureVisible(m.hover)
	}
}

// contentH is the height of all rows.
func (m *menu) contentH() float64 {
	h := 0.0
	for _, it := range m.items {
		h += m.itemH(it)
	}
	return h
}

// view returns the band the rows show in, in the menu's coordinates.
func (m *menu) view() (top, h float64) {
	if !m.scrolling {
		return menuPad, max(0, m.rect.H-2*menuPad)
	}
	return menuPad + menuArrowH, max(0, m.rect.H-2*menuPad-2*menuArrowH)
}

// scale is the device pixels per logical pixel the menu is drawn at:
// its native popup's, else the root's, else 1. Both include the UI
// scale.
func (m *menu) scale() float64 {
	r := m.Root()
	if m.layer != nil && m.layer.win != nil && r != nil {
		if v := m.layer.win.Scale() * r.zoom(); v > 0 {
			return v
		}
	}
	if r != nil {
		if v := r.scale(); v > 0 {
			return v
		}
	}
	return 1
}

// maxScroll is the furthest the rows can scroll, on whole device pixels
// like every other offset (scrollState.max). Unlike scrollState it
// rounds up: a menu's height is whole logical pixels, so at a
// fractional scale its view band can end on half a device pixel, and
// rounding down would leave the last item that much cut off. Rounding
// up shows it whole, with under one device pixel of space below it.
func (m *menu) maxScroll() float64 {
	if !m.scrolling {
		return 0
	}
	_, vh := m.view()
	sc := m.scale()
	return max(0, math.Ceil((m.contentH()-vh)*sc-1e-6)/sc)
}

// layoutRows places the rows for the menu's height and scroll offset.
func (m *menu) layoutRows() {
	total := m.contentH()
	// Half a pixel of slack: a menu given its measured height, rounded,
	// does not scroll.
	m.scrolling = total > m.rect.H-2*menuPad+0.5
	m.scroll = m.snapScroll(m.scroll)
	top, _ := m.view()
	y := top - m.scroll
	m.rowY = m.rowY[:0]
	for _, it := range m.items {
		m.rowY = append(m.rowY, y)
		y += m.itemH(it)
	}
	m.rowY = append(m.rowY, y)
}

// snapScroll returns offset y rounded to whole device pixels and
// clamped to the scrollable range, as scrollState.snap does: the rows
// and their text stay on the pixel grid at fractional scales.
func (m *menu) snapScroll(y float64) float64 {
	sc := m.scale()
	return clamp(math.Round(y*sc)/sc, 0, m.maxScroll())
}

// scrollTo scrolls the rows to offset y and reports whether they moved.
// An open submenu is closed when they do, as GTK and Qt do: it would
// otherwise stay beside rows it does not belong to.
func (m *menu) scrollTo(y float64) bool {
	y = m.snapScroll(y)
	if y == m.scroll {
		return false
	}
	m.closeChild()
	m.scroll = y
	m.layoutRows()
	m.Invalidate()
	return true
}

// ensureVisible scrolls row i fully into view. Before the menu's first
// layout it asks Arrange to do it.
func (m *menu) ensureVisible(i int) {
	if i < 0 || i+1 >= len(m.rowY) || len(m.rowY) != len(m.items)+1 {
		m.reveal = true
		return
	}
	top, vh := m.view()
	// Round away from the row, so that snapping to device pixels never
	// leaves part of it hidden.
	sc := m.scale()
	if y := m.rowY[i]; y < top {
		m.scrollTo(math.Floor((m.scroll-(top-y))*sc+1e-6) / sc)
	} else if y1 := m.rowY[i+1]; y1 > top+vh {
		m.scrollTo(math.Ceil((m.scroll+y1-(top+vh))*sc-1e-6) / sc)
	}
}

// arrowAt returns -1 or 1 when p is on the up or down scroll arrow.
func (m *menu) arrowAt(p gfx.Point) int {
	if !m.scrolling || p.X < 0 || p.X >= m.rect.W {
		return 0
	}
	top, vh := m.view()
	switch {
	case p.Y >= 0 && p.Y < top:
		return -1
	case p.Y >= top+vh && p.Y < m.rect.H:
		return 1
	}
	return 0
}

// rowStep is how far one wheel notch or arrow step scrolls: one row.
func (m *menu) rowStep() float64 { return m.Theme().ControlHeight - 4 }

// setAuto starts or stops scrolling while the pointer rests on an arrow,
// as GTK, Qt and macOS menus do.
func (m *menu) setAuto(dir int) {
	if dir == m.autoDir {
		return
	}
	m.autoDir = dir
	if m.autoCancel != nil {
		m.autoCancel()
		m.autoCancel = nil
	}
	if dir != 0 && m.Root() != nil {
		m.autoTick()
	}
}

func (m *menu) autoTick() {
	r := m.Root()
	if r == nil || m.autoDir == 0 {
		m.autoDir, m.autoCancel = 0, nil
		return
	}
	if !m.scrollTo(m.scroll + float64(m.autoDir)*m.rowStep()/2) {
		return // at the end; a move off the arrow and back starts again
	}
	m.autoCancel = r.After(40*time.Millisecond, m.autoTick)
}

// Overflows reports true: the shadow is drawn past the menu's bounds.
func (m *menu) Overflows() bool { return true }

// Paint draws the menu panel and its items, with separators, hover, shortcuts
// and submenu arrows.
func (m *menu) Paint(p *Painter) {
	th := p.Theme
	r := m.Bounds()
	p.Shadow(r, th.Radius*1.4, 10, th.Shadow)
	p.FillRound(r, th.Radius*1.4, th.Surface)
	p.StrokeRound(r, th.Radius*1.4, 1, th.Border)
	top, vh := m.view()
	if m.scrolling {
		up, down := th.TextMuted, th.TextMuted
		if m.scroll <= 0 {
			up = th.TextDisabled
		}
		if m.scroll >= m.maxScroll() {
			down = th.TextDisabled
		}
		p.Chevron(r.W/2, menuPad+menuArrowH/2, 8, 3, 1.5, up)
		p.Chevron(r.W/2, top+vh+menuArrowH/2, 8, 1, 1.5, down)
		p.Save()
		defer p.Restore()
		p.Clip(gfx.Rect{Y: top, W: r.W, H: vh})
	}
	// Right to left, the row is the mirror image: the check mark or icon
	// and the label at the right, the shortcut and submenu arrow at the
	// left. The icon itself is not mirrored.
	rtl := m.rtl()
	mx := func(x gfx.Rect) gfx.Rect {
		if rtl {
			return mirrorX(x, r.W)
		}
		return x
	}
	for i, it := range m.items {
		if i+1 >= len(m.rowY) || i >= len(m.lays) {
			break
		}
		if m.rowY[i+1] <= top || m.rowY[i] >= top+vh {
			continue // scrolled out of view
		}
		row := gfx.Rect{X: menuPad, Y: m.rowY[i], W: r.W - 2*menuPad, H: m.rowY[i+1] - m.rowY[i]}
		if it.Separator {
			p.Fill(gfx.Rect{X: row.X + 6, Y: row.Y + 4, W: row.W - 12, H: 1}, th.Border)
			continue
		}
		col := th.Text
		if it.Disabled {
			col = th.TextDisabled
		} else if i == m.hover {
			var bg gfx.Color
			bg, col = accentLabel(th)
			p.FillRound(row, th.Radius, bg)
		}
		if it.Checked != nil && *it.Checked {
			p.Check(mx(gfx.Rect{X: row.X + 6, Y: row.Y + (row.H-14)/2, W: 14, H: 14}), 1.8, col)
		} else if it.Icon != nil {
			it.Icon(p, mx(gfx.Rect{X: row.X + 5, Y: row.Y + (row.H-16)/2, W: 16, H: 16}), col)
		}
		l := m.lays[i]
		lr := mx(gfx.Rect{X: row.X + 28, W: l.Width})
		p.DrawLayout(l, lr.X, row.Y+(row.H-l.Height)/2, col)
		if k := m.keys[i]; k != nil {
			kc := th.TextMuted
			if i == m.hover && !it.Disabled {
				kc = col
			}
			kr := mx(gfx.Rect{X: row.X + row.W - k.Width - th.Padding, W: k.Width})
			p.DrawLayout(k, kr.X, row.Y+(row.H-k.Height)/2, kc)
		}
		if len(it.Submenu) > 0 {
			cr, dir := mx(gfx.Rect{X: row.X + row.W - 10}), 0
			if rtl {
				dir = 2 // the submenu opens to the left
			}
			p.Chevron(cr.X, row.Y+row.H/2, 8, dir, 1.5, col)
		}
	}
}

func (m *menu) itemAt(p gfx.Point) int {
	if top, vh := m.view(); m.scrolling && (p.Y < top || p.Y >= top+vh) {
		return -1 // on a scroll arrow
	}
	for i := 0; i+1 < len(m.rowY); i++ {
		if p.Y >= m.rowY[i] && p.Y < m.rowY[i+1] && p.X >= 0 && p.X < m.rect.W {
			if m.items[i].Separator {
				return -1
			}
			return i
		}
	}
	return -1
}

func (m *menu) setHover(i int) {
	if i == m.hover {
		return
	}
	m.hover, m.hoverItem = i, nil
	if i >= 0 {
		m.hoverItem = m.items[i]
	}
	m.Invalidate()
	if m.child != nil && i != m.childAt {
		m.closeChild()
	}
}

func (m *menu) closeChild() {
	if c := m.child; c != nil {
		c.closeChild()
		c.setAuto(0)
		m.Root().Pop(c.layer)
		m.child = nil
	}
}

func (m *menu) openSub(i int, focusFirst bool) {
	it := m.items[i]
	sub := menuItems(it.Submenu)
	if len(sub) == 0 || it.Disabled {
		return
	}
	if m.child == nil {
		if len(m.rowY) <= i+1 && m.Root() != nil {
			m.Root().Layout() // opened by a key before the menu's first frame
		}
		if len(m.rowY) <= i+1 {
			return
		}
		c := &menu{items: sub, hover: -1, parent: m, onDone: m.onDone}
		// Beside the item, overlapping the menu by its padding so the
		// first item lines up with this one. Right to left the layer
		// mirrors PopupRight and the submenu opens to the left.
		row := func() gfx.Rect {
			wr := m.WindowRect()
			i := m.childAt
			if m.child != c || i+1 >= len(m.rowY) {
				return c.layer.Anchor
			}
			a := gfx.Rect{X: wr.X, Y: wr.Y + m.rowY[i] - menuPad, W: wr.W - 4, H: m.rowY[i+1] - m.rowY[i] + 2*menuPad}
			if m.rtl() {
				a.X += 4
			}
			return a
		}
		c.layer = &Layer{Widget: c, Side: window.PopupRight, Dismiss: m.onDone, Owner: m}
		m.child, m.childAt, m.childItem = c, i, it
		c.layer.Anchor = row()
		r := m.Root()
		r.Push(c.layer)
		r.reanchor(c.layer, m, row)
	}
	if focusFirst {
		m.child.move(1)
	}
}

func (m *menu) activate(i int) {
	if i < 0 || i >= len(m.items) {
		return
	}
	it := m.items[i]
	if it.Disabled || it.Separator {
		return
	}
	if len(it.Submenu) > 0 {
		m.openSub(i, true)
		return
	}
	m.onDone()
	if it.Action != nil {
		it.Action()
	}
}

// move moves the hover to the next enabled item in direction d,
// wrapping around, and scrolls it into view.
func (m *menu) move(d int) {
	n := len(m.items)
	i := m.hover
	if i < 0 && d < 0 {
		i = n // nothing highlighted: Up starts at the last item
	}
	for k := 0; k < n; k++ {
		i = (i + d + n) % n
		if m.enabled(i) {
			m.hoverTo(i)
			return
		}
	}
}

func (m *menu) enabled(i int) bool {
	it := m.items[i]
	return !it.Separator && !it.Disabled
}

// hoverTo highlights item i and scrolls it into view.
func (m *menu) hoverTo(i int) {
	m.setHover(i)
	m.ensureVisible(i)
}

// jump highlights the enabled item nearest to index i without wrapping:
// at i or past it in direction d, else back the other way. Home, End,
// Page Up and Page Down use it.
func (m *menu) jump(i, d int) {
	n := len(m.items)
	i = max(0, min(i, n-1))
	for _, dir := range []int{d, -d} {
		for j := i; j >= 0 && j < n; j += dir {
			if m.enabled(j) {
				m.hoverTo(j)
				return
			}
		}
	}
}

// page moves the hover about one view height in direction d.
func (m *menu) page(d int) {
	_, vh := m.view()
	if m.hover < 0 { // nothing highlighted: Page Down starts at the first item, Page Up at the last, as Down and Up do
		if d > 0 {
			m.jump(0, 1)
		} else {
			m.jump(len(m.items)-1, -1)
		}
		return
	}
	k := max(1, int(vh/m.rowStep())-1)
	m.jump(m.hover+d*k, d)
}

// Event handles hover, clicks and keyboard navigation of the menu, and opens
// submenus.
func (m *menu) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerMove, PointerEnter:
			m.setAuto(m.arrowAt(e.Pos))
			i := m.itemAt(e.Pos)
			if i >= 0 || m.child == nil {
				m.setHover(i)
			}
			if i >= 0 && len(m.items[i].Submenu) > 0 {
				m.openSub(i, false)
			}
		case PointerLeave:
			m.setAuto(0)
			if m.child == nil {
				m.setHover(-1)
			}
		case PointerScroll:
			step := m.rowStep()
			if e.Precise {
				step = 10 // touchpad pixels / 10, as scrollState
			}
			if m.scrollTo(m.scroll + e.Scroll.Y*step) {
				if i := m.itemAt(e.Pos); i >= 0 || m.child == nil {
					m.setHover(i)
				}
			}
		case PointerDown:
			if d := m.arrowAt(e.Pos); d != 0 {
				m.scrollTo(m.scroll + float64(d)*m.rowStep())
			}
			return true
		case PointerUp:
			if contains(m.Bounds(), e.Pos) {
				m.activate(m.itemAt(e.Pos))
			}
			return true
		}
		return true
	case *TextEvent:
		if m.typed == nil {
			return false
		}
		cur := m.hover
		if cur < 0 {
			cur = m.from
		}
		i := m.typed.next(m.Root(), e.Text, len(m.items), cur,
			func(i int) string { return m.items[i].Label },
			func(i int) bool { return !m.enabled(i) })
		if i < 0 {
			return false
		}
		m.hoverTo(i)
		return true
	case *KeyEvent:
		if !e.Pressed {
			return true
		}
		if e.Key == window.KeySpace && m.typed != nil && m.typed.typingAhead(m.Root()) {
			return true // part of the search: its TextEvent follows
		}
		// Right to left, submenus open to the left, so Left opens one
		// and Right goes back, as in the menu bar's mirrored order.
		// The menu uses every key, so no keypad key comes again for it.
		switch m.visualKey(e.NavKey()) {
		case window.KeyDown:
			m.move(1)
		case window.KeyUp:
			m.move(-1)
		case window.KeyHome:
			m.jump(0, 1)
		case window.KeyEnd:
			m.jump(len(m.items)-1, -1)
		case window.KeyPageDown:
			m.page(1)
		case window.KeyPageUp:
			m.page(-1)
		case window.KeyRight:
			if m.hover >= 0 && len(m.items[m.hover].Submenu) > 0 && !m.items[m.hover].Disabled {
				m.openSub(m.hover, true)
			} else {
				m.barStep(1)
			}
		case window.KeyLeft:
			if m.parent != nil {
				p := m.parent
				p.closeChild()
				p.Focus()
			} else {
				m.barStep(-1)
			}
		case window.KeyEnter, window.KeyKPEnter, window.KeySpace:
			m.activate(m.hover)
		case window.KeyF10:
			if e.Mods&^(window.ModCapsLock|window.ModNumLock) == 0 && m.bar() != nil {
				m.onDone()
			}
		case window.KeyEscape:
			if m.parent != nil {
				p := m.parent
				p.closeChild()
				p.Focus()
			} else {
				m.onDone()
			}
		}
		return true
	}
	return false
}

// barStep opens the menu d titles along in the menu bar the menu came
// from, if it came from one, with its first item highlighted.
func (m *menu) barStep(d int) {
	b := m.bar()
	if b == nil {
		return
	}
	// Step over the titles laid out at the last Measure: a menu added
	// since then has no place in the bar yet.
	n := min(len(b.menus), len(b.x)-1)
	if b.open < 0 || n < 2 {
		return
	}
	b.openByKey((b.open + d + n) % n)
}

// bar returns the menu bar the menu, or the menu it is a submenu of, came
// from, or nil.
func (m *menu) bar() *MenuBar {
	for m.parent != nil {
		m = m.parent
	}
	if m.layer == nil {
		return nil
	}
	b, _ := m.layer.Owner.(*MenuBar)
	return b
}

// openByKey opens menu i with its first item highlighted.
func (b *MenuBar) openByKey(i int) {
	b.openMenu(i)
	if r := b.Root(); r != nil {
		if nm, ok := r.Focus().(*menu); ok {
			nm.move(1)
		}
	}
}

// openMenuBar opens the first menu of the first visible, enabled MenuBar
// under w that is drawn in the window, and reports whether there is one.
func openMenuBar(w Widget) bool {
	if w == nil {
		return false
	}
	if b := w.WidgetBase(); b.hidden || b.disabled {
		return false
	}
	if b, ok := w.(*MenuBar); ok && !b.native && len(b.menus) > 0 {
		if len(b.x) < 2 && b.Root() != nil {
			b.Root().Layout() // a key before the first frame
		}
		b.openByKey(0)
		return b.open == 0
	}
	for _, c := range w.WidgetBase().Children() {
		if openMenuBar(c) {
			return true
		}
	}
	return false
}

// Attached takes focus so the keyboard drives the menu. It does so at
// once: keys that arrive before the next frame belong to the menu too.
func (m *menu) Attached() {
	m.SetFocusable(true)
	m.Focus()
}

// PopupMenu shows items as a menu with its top left at pos (window
// coordinates), moved to fit inside the window. It returns a function
// that closes it; it also closes on a click outside, Escape, or when an
// item is chosen. onClose, if set, runs when it closes.
func (r *Root) PopupMenu(items []*MenuItem, pos gfx.Point, onClose func()) (close func()) {
	return r.PopupMenuAt(items, gfx.Rect{X: pos.X, Y: pos.Y}, window.PopupBelow, onClose)
}

// PopupMenuAt shows items as a menu next to anchor (window coordinates)
// on side, such as below the button that opened it. It flips to the
// other side where there is no room. Otherwise it is PopupMenu.
func (r *Root) PopupMenuAt(items []*MenuItem, anchor gfx.Rect, side window.PopupSide, onClose func()) (close func()) {
	return r.popupMenu(nil, items, anchor, side, onClose)
}

// popupMenu is PopupMenuAt for a menu that belongs to owner and takes its
// theme.
func (r *Root) popupMenu(owner Widget, items []*MenuItem, anchor gfx.Rect, side window.PopupSide, onClose func()) (close func()) {
	return r.pushMenu(owner, items, anchor, side, onClose).onDone
}

// menuItems returns items without the nil ones, which a menu leaves out,
// as shortcuts and MenuCommands do.
func menuItems(items []*MenuItem) []*MenuItem {
	if !slices.Contains(items, nil) {
		return items
	}
	return slices.DeleteFunc(slices.Clone(items), func(it *MenuItem) bool { return it == nil })
}

// pushMenu is popupMenu returning the menu it shows.
func (r *Root) pushMenu(owner Widget, items []*MenuItem, anchor gfx.Rect, side window.PopupSide, onClose func()) *menu {
	m := &menu{items: menuItems(items), hover: -1}
	closed := false
	m.onDone = func() {
		if closed {
			return
		}
		closed = true
		m.setAuto(0)
		// Pop puts the focus back where it was when the menu opened,
		// if that widget can still take it and the user has not moved
		// it (issue #23).
		m.closeChild()
		r.Pop(m.layer)
		if onClose != nil {
			onClose()
		}
	}
	m.layer = &Layer{Widget: m, Anchor: anchor, Side: side, Dismiss: m.onDone, Owner: owner}
	r.Push(m.layer)
	return m
}

// menuTookFocus reports whether the keyboard has left w for a menu that
// w opened (its context menu), to come back when that closes. closed
// then runs once the menu is gone and the focus is back, or was put
// elsewhere.
func (r *Root) menuTookFocus(w Widget, closed func()) bool {
	if r == nil {
		return false
	}
	l := r.keyLayer()
	if l == nil || l.Owner != w || l.prevFocus != w {
		return false
	}
	l.popped = closed
	return true
}

// MenuBar is a row of menu titles, each opening a menu. In a
// right-to-left layout (Base.Direction) the titles run from the right
// edge, each menu hangs from the right edge of its title, submenus open
// to the left, and Left and Right move along the titles in that order.
//
// F10 opens the first menu when no widget, Root.OnKey or shortcut used the
// key, and closes the menu again; Left and Right then go along the titles.
//
// On macOS the menus go into the system menu bar instead (the native
// menu bar), after the application menu, while the bar's window is the
// key window, and the bar takes no room in the window and draws nothing.
// The Root keeps the native menus in step with the items: a change to
// Label, Disabled, Checked, Shortcut, Role or the menus' items shows at
// the next frame. Chosen items run their Action on the UI goroutine, as
// in the window; items with a window.MenuRole move to the application
// menu (put Settings… there with window.MenuRoleSettings), and the
// standard items whose keys the app's items use give them up (see
// window.Window.SetMenu). Shortcuts are shown the Mac way (Command-S for
// "Primary+S") and work from the keyboard as in the window: the focused
// widget and Root.OnKey see the keys first, so Command-C in a text field
// copies even when an Edit menu item has "Primary+C". Mark a translated
// Edit, Window or Help menu with AddRoleMenu. Icons are not shown.
// While a modal layer (a dialog) is open the app's native items are
// disabled, as menu bar shortcuts are. Only the first such bar of a Root
// that is shown and is not InWindow goes native; the others stay in the
// window. Elsewhere, and with InWindow, the bar is drawn in the window.
//
// Make one with NewMenuBar; the zero MenuBar is not usable.
type MenuBar struct {
	Base
	// InWindow keeps the bar in the window on macOS too, instead of
	// moving its menus into the system menu bar.
	InWindow bool

	titles []string
	roles  []window.MenuRole // of each menu, for the native menu bar
	menus  [][]*MenuItem
	lays   []*text.Layout
	x      []float64
	open   int
	hover  int
	close  func()
	ptr    gfx.Point // where the pointer was last seen on the bar
	native bool      // the menus are in the system menu bar (Root.syncMenu)
}

// NewMenuBar returns an empty menu bar.
func NewMenuBar() *MenuBar { return &MenuBar{open: -1, hover: -1} }

// AddMenu appends a menu and returns b.
func (b *MenuBar) AddMenu(title string, items ...*MenuItem) *MenuBar {
	return b.AddRoleMenu(window.MenuRoleNone, title, items...)
}

// AddRoleMenu appends a menu with a role and returns b. The role
// (window.MenuRoleEdit, MenuRoleWindow or MenuRoleHelp) tells the macOS
// menu bar which menu is the app's Edit, Window or Help menu whatever
// its title, so a translated "Bearbeiten" menu gets the standard Edit
// items; without one, menus titled "Edit", "Window" and "Help" are
// taken to be those (see window.MenuRole). In the window the role
// changes nothing.
func (b *MenuBar) AddRoleMenu(role window.MenuRole, title string, items ...*MenuItem) *MenuBar {
	b.titles = append(b.titles, title)
	b.roles = append(b.roles, role)
	b.menus = append(b.menus, items)
	b.lays = nil
	b.Relayout()
	return b
}

// ThemeChanged drops the cached title layouts.
func (b *MenuBar) ThemeChanged() { b.lays = nil }

// Attached makes the bar known to its Root, which shows it in the
// system menu bar where there is one (Attacher).
func (b *MenuBar) Attached() {
	if r := b.Root(); r != nil {
		r.addMenuBar(b)
	}
}

// setNative moves the bar into the system menu bar (on) or back into
// the window.
func (b *MenuBar) setNative(on bool) {
	if b.native == on {
		return
	}
	if on && b.open >= 0 {
		b.openMenu(-1)
	}
	b.native = on
	b.hover = -1
	b.Relayout()
}

// Measure returns the size the MenuBar wants within c (Widget): none
// while its menus are in the system menu bar.
func (b *MenuBar) Measure(c Constraints) Size {
	if b.native {
		b.x = b.x[:0]
		return c.Clamp(Size{})
	}
	th := b.Theme()
	if len(b.lays) != len(b.titles) {
		b.lays = b.lays[:0]
		for _, s := range b.titles {
			b.lays = append(b.lays, th.Body().Layout(s, text.Options{}))
		}
	}
	b.x = b.x[:0]
	x := 4.0
	for _, l := range b.lays {
		b.x = append(b.x, x)
		x += l.Width + 2*th.Padding
	}
	b.x = append(b.x, x)
	return c.Clamp(Size{max(c.MinW, x), th.ControlHeight})
}

// Paint draws the MenuBar (Widget).
func (b *MenuBar) Paint(p *Painter) {
	if b.native {
		return
	}
	th := p.Theme
	p.Fill(b.Bounds(), th.Window)
	p.Fill(gfx.Rect{Y: b.rect.H - 1, W: b.rect.W, H: 1}, th.Border)
	for i, l := range b.lays {
		if i+1 >= len(b.x) {
			break
		}
		r := b.titleRect(i)
		r.Y, r.H = 2, b.rect.H-5
		if i == b.open {
			p.FillRound(r, th.Radius, th.ControlPress)
		} else if i == b.hover {
			p.FillRound(r, th.Radius, th.Hover)
		}
		p.DrawLayout(l, r.X+th.Padding, r.Y+(r.H-l.Height)/2, th.Text)
	}
}

// titleRect returns title i's rectangle, full height, in the bar's
// coordinates. Right to left the titles run from the right edge.
func (b *MenuBar) titleRect(i int) gfx.Rect {
	r := gfx.Rect{X: b.x[i], W: b.x[i+1] - b.x[i], H: b.rect.H}
	if b.rtl() {
		r = mirrorX(r, b.rect.W)
	}
	return r
}

func (b *MenuBar) titleAt(p gfx.Point) int {
	for i := 0; i+1 < len(b.x); i++ {
		if r := b.titleRect(i); p.X >= r.X && p.X < r.X+r.W && p.Y >= 0 && p.Y < b.rect.H {
			return i
		}
	}
	return -1
}

func (b *MenuBar) openMenu(i int) {
	if i >= 0 && (i >= len(b.menus) || i+1 >= len(b.x)) {
		return // not laid out yet (added since the last Measure)
	}
	if b.close != nil {
		c := b.close
		b.close = nil
		c()
	}
	b.open = i
	b.Invalidate()
	if i < 0 {
		return
	}
	if b.Root() == nil { // Left or Right in the menu of a removed bar
		b.open = -1
		return
	}
	title := func() gfx.Rect {
		wr := b.WindowRect()
		tr := b.titleRect(i)
		return gfx.Rect{X: wr.X + tr.X, Y: wr.Y, W: tr.W, H: wr.H - 1}
	}
	r := b.Root()
	m := r.pushMenu(b, b.menus[i], title(), window.PopupBelow, func() {
		if b.open == i {
			b.open = -1
			b.close = nil
			b.Invalidate()
		}
	})
	r.reanchor(m.layer, b, title)
	b.close = m.onDone
}

// Event handles an input event for the MenuBar and reports whether it used it (Widget).
func (b *MenuBar) Event(e Event) bool {
	pe, ok := e.(*PointerEvent)
	if !ok || b.native {
		return false
	}
	switch pe.Kind {
	case PointerMove, PointerEnter, PointerLeave:
		i := -1
		if pe.Kind != PointerLeave {
			i = b.titleAt(pe.Pos)
		}
		if i != b.hover {
			b.hover = i
			b.Invalidate()
		}
		// Slide between open menus, but only when the pointer moved: a menu
		// that opens or closes sends a pointer at rest here again, and Left
		// and Right would then never leave the title under it.
		moved := pe.Kind != PointerLeave && pe.Pos != b.ptr
		if moved {
			b.ptr = pe.Pos
		}
		if moved && b.open >= 0 && i >= 0 && i != b.open {
			b.openMenu(i)
		}
	case PointerDown:
		b.ptr = pe.Pos
		if i := b.titleAt(pe.Pos); i >= 0 {
			if i == b.open {
				b.openMenu(-1)
			} else {
				b.openMenu(i)
			}
			return true
		}
	}
	return false
}
