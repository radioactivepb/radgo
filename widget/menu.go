package widget

import (
	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/text"
	"git.radon.win/radon/radui-go/window"
)

// MenuItem is an entry of a menu. Make items as literals (Sep makes a
// separator).
type MenuItem struct {
	// Label is the item's text. Action, if set, runs when the item is
	// chosen; Disabled items are drawn muted and cannot be chosen.
	Label string
	// Shortcut is shown at the right, e.g. "Primary+S". In a MenuBar it
	// also binds the key: a press no widget or Root.OnKey used runs
	// Action (see MenuBar.Shortcut). Context menus only show it.
	//
	// It is read with window.ParseShortcut: write "Primary+S" for the
	// platform's usual shortcut (Command-S on macOS, Control-S elsewhere);
	// "Ctrl+" means the Control key on every platform. A label that parses
	// is shown, and read out to screen readers, in the platform's form
	// (window.Shortcut.String: "⌘S" or "Ctrl+S"); any other text is shown
	// as written and binds nothing.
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
	// Submenu opens to the side.
	Submenu []*MenuItem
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
	onDone func() // closes the whole menu tree
	rowY   []float64
	lays   []*text.Layout
	keys   []*text.Layout
}

const menuPad = 4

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
		var l, k *text.Layout
		if !it.Separator {
			l = f.Layout(it.Label, text.Options{})
			lw := l.Width + 28 + 2*th.Padding
			if it.Shortcut != "" {
				k = f.Layout(shortcutText(it.Shortcut), text.Options{})
				lw += k.Width + 24
			}
			if it.Submenu != nil {
				lw += 20
			}
			w = max(w, lw)
		}
		m.lays, m.keys = append(m.lays, l), append(m.keys, k)
		h += m.itemH(it)
	}
	return c.Clamp(Size{w, h})
}

// Arrange computes the vertical position of each row.
func (m *menu) Arrange() {
	m.rowY = m.rowY[:0]
	y := float64(menuPad)
	for _, it := range m.items {
		m.rowY = append(m.rowY, y)
		y += m.itemH(it)
	}
	m.rowY = append(m.rowY, y)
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
	for i, it := range m.items {
		if i+1 >= len(m.rowY) || i >= len(m.lays) {
			break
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
			p.FillRound(row, th.Radius, th.Accent)
			col = th.AccentText
		}
		if it.Checked != nil && *it.Checked {
			p.Check(gfx.Rect{X: row.X + 6, Y: row.Y + (row.H-14)/2, W: 14, H: 14}, 1.8, col)
		} else if it.Icon != nil {
			it.Icon(p, gfx.Rect{X: row.X + 5, Y: row.Y + (row.H-16)/2, W: 16, H: 16}, col)
		}
		l := m.lays[i]
		p.DrawLayout(l, row.X+28, row.Y+(row.H-l.Height)/2, col)
		if k := m.keys[i]; k != nil {
			kc := th.TextMuted
			if i == m.hover && !it.Disabled {
				kc = col
			}
			p.DrawLayout(k, row.X+row.W-k.Width-th.Padding, row.Y+(row.H-k.Height)/2, kc)
		}
		if it.Submenu != nil {
			p.Chevron(row.X+row.W-10, row.Y+row.H/2, 8, 0, 1.5, col)
		}
	}
}

func (m *menu) itemAt(p gfx.Point) int {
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
	m.hover = i
	m.Invalidate()
	if m.child != nil && (i < 0 || m.items[i].Submenu == nil || m.child.items[0] != m.items[i].Submenu[0]) {
		m.closeChild()
	}
}

func (m *menu) closeChild() {
	if c := m.child; c != nil {
		c.closeChild()
		m.Root().Pop(c.layer)
		m.child = nil
	}
}

func (m *menu) openSub(i int, focusFirst bool) {
	it := m.items[i]
	if it.Submenu == nil || it.Disabled {
		return
	}
	if m.child == nil {
		if len(m.rowY) <= i+1 && m.Root() != nil {
			m.Root().Layout() // opened by a key before the menu's first frame
		}
		if len(m.rowY) <= i+1 {
			return
		}
		wr := m.WindowRect()
		c := &menu{items: it.Submenu, hover: -1, parent: m, onDone: m.onDone}
		// Beside the item, overlapping the menu by its padding so the
		// first item lines up with this one.
		row := gfx.Rect{X: wr.X, Y: wr.Y + m.rowY[i] - menuPad, W: wr.W - 4, H: m.rowY[i+1] - m.rowY[i] + 2*menuPad}
		c.layer = &Layer{Widget: c, Anchor: row, Side: window.PopupRight, Dismiss: m.onDone, Owner: m}
		m.child = c
		m.Root().Push(c.layer)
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
	if it.Submenu != nil {
		m.openSub(i, true)
		return
	}
	m.onDone()
	if it.Action != nil {
		it.Action()
	}
}

// move moves the hover to the next enabled item in direction d.
func (m *menu) move(d int) {
	n := len(m.items)
	i := m.hover
	for k := 0; k < n; k++ {
		i = (i + d + n) % n
		if it := m.items[i]; !it.Separator && !it.Disabled {
			m.setHover(i)
			return
		}
	}
}

// Event handles hover, clicks and keyboard navigation of the menu, and opens
// submenus.
func (m *menu) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerMove, PointerEnter:
			i := m.itemAt(e.Pos)
			if i >= 0 || m.child == nil {
				m.setHover(i)
			}
			if i >= 0 && m.items[i].Submenu != nil {
				m.openSub(i, false)
			}
		case PointerLeave:
			if m.child == nil {
				m.setHover(-1)
			}
		case PointerDown:
			return true
		case PointerUp:
			if contains(m.Bounds(), e.Pos) {
				m.activate(m.itemAt(e.Pos))
			}
			return true
		}
		return true
	case *KeyEvent:
		if !e.Pressed {
			return true
		}
		switch e.Key {
		case window.KeyDown:
			m.move(1)
		case window.KeyUp:
			m.move(-1)
		case window.KeyRight:
			if m.hover >= 0 && m.items[m.hover].Submenu != nil && !m.items[m.hover].Disabled {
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
	top := m
	for top.parent != nil {
		top = top.parent
	}
	if top.layer == nil {
		return
	}
	b, ok := top.layer.Owner.(*MenuBar)
	if !ok || b.open < 0 || len(b.menus) < 2 {
		return
	}
	n := len(b.menus)
	b.openMenu((b.open + d + n) % n)
	if r := b.Root(); r != nil {
		if nm, ok := r.Focus().(*menu); ok {
			nm.move(1)
		}
	}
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
	m := &menu{items: items, hover: -1}
	closed := false
	m.onDone = func() {
		if closed {
			return
		}
		closed = true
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
	return m.onDone
}

// MenuBar is a row of menu titles, each opening a menu.
//
// Make one with NewMenuBar; the zero MenuBar is not usable.
type MenuBar struct {
	Base
	titles []string
	menus  [][]*MenuItem
	lays   []*text.Layout
	x      []float64
	open   int
	hover  int
	close  func()
}

// NewMenuBar returns an empty menu bar.
func NewMenuBar() *MenuBar { return &MenuBar{open: -1, hover: -1} }

// AddMenu appends a menu and returns b.
func (b *MenuBar) AddMenu(title string, items ...*MenuItem) *MenuBar {
	b.titles = append(b.titles, title)
	b.menus = append(b.menus, items)
	b.lays = nil
	b.Relayout()
	return b
}

// ThemeChanged drops the cached title layouts.
func (b *MenuBar) ThemeChanged() { b.lays = nil }

// Measure returns the size the MenuBar wants within c (Widget).
func (b *MenuBar) Measure(c Constraints) Size {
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
	th := p.Theme
	p.Fill(b.Bounds(), th.Window)
	p.Fill(gfx.Rect{Y: b.rect.H - 1, W: b.rect.W, H: 1}, th.Border)
	for i, l := range b.lays {
		if i+1 >= len(b.x) {
			break
		}
		r := gfx.Rect{X: b.x[i], Y: 2, W: b.x[i+1] - b.x[i], H: b.rect.H - 5}
		if i == b.open {
			p.FillRound(r, th.Radius, th.ControlPress)
		} else if i == b.hover {
			p.FillRound(r, th.Radius, th.Hover)
		}
		p.DrawLayout(l, r.X+th.Padding, r.Y+(r.H-l.Height)/2, th.Text)
	}
}

func (b *MenuBar) titleAt(p gfx.Point) int {
	for i := 0; i+1 < len(b.x); i++ {
		if p.X >= b.x[i] && p.X < b.x[i+1] && p.Y >= 0 && p.Y < b.rect.H {
			return i
		}
	}
	return -1
}

func (b *MenuBar) openMenu(i int) {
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
	wr := b.WindowRect()
	title := gfx.Rect{X: wr.X + b.x[i], Y: wr.Y, W: b.x[i+1] - b.x[i], H: wr.H - 1}
	b.close = b.Root().popupMenu(b, b.menus[i], title, window.PopupBelow, func() {
		if b.open == i {
			b.open = -1
			b.close = nil
			b.Invalidate()
		}
	})
}

// Event handles an input event for the MenuBar and reports whether it used it (Widget).
func (b *MenuBar) Event(e Event) bool {
	pe, ok := e.(*PointerEvent)
	if !ok {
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
		if b.open >= 0 && i >= 0 && i != b.open {
			b.openMenu(i) // slide between open menus
		}
	case PointerDown:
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
