package widget

import (
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// MenuButton is a button that opens a menu, such as a "New" button with
// a choice of documents or a toolbar's Sort or View menu. Its face ends
// in a down arrow. A click, or Space, Enter or Down while it is focused,
// opens Items below it, as Root.PopupMenuAt does; the menu closes when
// an item is chosen, on Escape or on a click outside it. Make items as
// for any menu, or from actions with Action.MenuItem: they follow their
// actions while the menu shows.
//
// The embedded Button gives the label, Kind and Icon; its OnClick
// opens the menu, so leave it as it is. Make one with NewMenuButton;
// the zero MenuButton is not focusable and has no arrow.
type MenuButton struct {
	Button
	// Items is the menu. It is read each time the menu opens; with no
	// items nothing opens.
	Items []*MenuItem

	close func() // closes the open menu, or nil
}

// NewMenuButton returns a normal button labelled label that opens a
// menu of items.
func NewMenuButton(label string, items ...*MenuItem) *MenuButton {
	m := &MenuButton{Items: items}
	m.text = label
	m.arrow = true
	m.SetFocusable(true)
	m.OnClick = m.OpenMenu
	return m
}

// OpenMenu opens the menu, as a click does. It does nothing while the
// button is disabled, not in a window, has no items, or its menu is
// already open.
func (m *MenuButton) OpenMenu() {
	m.close = openButtonMenu(&m.Button, m, m.Items, m.close, func() { m.close = nil })
}

// Event handles an input event for the MenuButton and reports whether it used it (Widget).
func (m *MenuButton) Event(e Event) bool {
	if menuKey(e) {
		m.OpenMenu()
		return true
	}
	return m.Button.Event(e)
}

// Access describes the MenuButton to assistive technology (Accessible):
// a button with a popup, expanded while its menu shows, that Click,
// ShowMenu or Expand opens and Collapse closes.
func (m *MenuButton) Access(c *AccessContext) {
	m.Button.Access(c)
	c.Node.States |= a11y.HasPopup | a11y.Expandable
	if m.close != nil {
		c.Node.States |= a11y.Expanded
		c.Node.Actions = append(c.Node.Actions, a11y.ShowMenu, a11y.Collapse)
	} else {
		c.Node.Actions = append(c.Node.Actions, a11y.ShowMenu, a11y.Expand)
	}
}

// AccessRequest carries out an assistive technology request on part key of the MenuButton (AccessActor).
func (m *MenuButton) AccessRequest(key int, r a11y.Request) bool {
	if key == -1 && r.Kind == a11y.DoAction {
		switch r.Action {
		case a11y.ShowMenu, a11y.Expand:
			m.OpenMenu()
			return true
		case a11y.Collapse:
			if m.close != nil {
				m.close()
			}
			return true
		}
	}
	return m.Button.AccessRequest(key, r)
}

// SplitButton is a button of two parts: the main part runs a default
// action, and an arrow part at its end opens a menu of alternatives,
// such as "Commit" with "Commit and Push" in its menu. A click on the
// main part, or Space or Enter while it is focused, runs OnClick; a
// click on the arrow, or Down while it is focused, opens Items below the
// button, as MenuButton does. In a right-to-left layout
// (Base.Direction) the arrow part is at the left.
//
// The embedded Button gives the main part's label, Kind, Icon and
// OnClick. Make one with NewSplitButton, or with Action.SplitButton for a
// main part that shows an action; the zero SplitButton is not
// focusable and has no arrow.
type SplitButton struct {
	Button
	// Items is the menu of alternatives. It is read each time the menu
	// opens; with no items the arrow opens nothing.
	Items []*MenuItem

	close func() // closes the open menu, or nil
}

// NewSplitButton returns a normal split button labelled label whose
// main part calls onClick and whose arrow opens a menu of items.
func NewSplitButton(label string, onClick func(), items ...*MenuItem) *SplitButton {
	s := &SplitButton{Items: items}
	s.text = label
	s.OnClick = onClick
	s.arrow, s.split = true, true
	s.SetFocusable(true)
	return s
}

// SplitButton returns a new split button whose main part shows the
// action, as Action.Button does (label, icon, disabled and checked
// state, and a click runs it), and whose arrow opens a menu of items.
// Items made by Action.MenuItem follow their own actions. While the
// action is disabled the whole button is, the arrow included.
func (a *Action) SplitButton(items ...*MenuItem) *SplitButton {
	s := NewSplitButton("", nil, items...)
	s.act = a
	s.syncAction()
	return s
}

// OpenMenu opens the menu of alternatives, as a click on the arrow
// does. It does nothing while the button is disabled, not in a window,
// has no items, or its menu is already open.
func (s *SplitButton) OpenMenu() {
	s.close = openButtonMenu(&s.Button, s, s.Items, s.close, func() { s.close = nil })
}

// onArrow reports whether p, in the button's coordinates, is on the
// arrow part.
func (s *SplitButton) onArrow(p gfx.Point) bool {
	th := s.Theme()
	if th == nil {
		return false
	}
	aw := s.arrowW(th)
	if s.rtl() {
		return p.X < aw
	}
	return p.X >= s.rect.W-aw
}

// Event handles an input event for the SplitButton and reports whether it used it (Widget).
func (s *SplitButton) Event(e Event) bool {
	if menuKey(e) {
		s.OpenMenu()
		return true
	}
	if pe, ok := e.(*PointerEvent); ok && pe.Button == window.ButtonLeft {
		switch pe.Kind {
		case PointerDown:
			s.endDown = s.onArrow(pe.Pos)
			s.Invalidate()
		case PointerUp:
			if s.endDown {
				s.endDown = false
				s.Invalidate()
				if contains(s.Bounds(), pe.Pos) && s.onArrow(pe.Pos) {
					s.OpenMenu()
				}
				return true
			}
		}
	}
	return s.Button.Event(e)
}

// Access describes the SplitButton to assistive technology
// (Accessible): a button whose Click runs the main part, with a popup
// that ShowMenu or Expand opens.
func (s *SplitButton) Access(c *AccessContext) {
	s.Button.Access(c)
	c.Node.States |= a11y.HasPopup | a11y.Expandable
	if s.close != nil {
		c.Node.States |= a11y.Expanded
		c.Node.Actions = append(c.Node.Actions, a11y.ShowMenu, a11y.Collapse)
	} else {
		c.Node.Actions = append(c.Node.Actions, a11y.ShowMenu, a11y.Expand)
	}
}

// AccessRequest carries out an assistive technology request on part key of the SplitButton (AccessActor).
func (s *SplitButton) AccessRequest(key int, r a11y.Request) bool {
	if key == -1 && r.Kind == a11y.DoAction {
		switch r.Action {
		case a11y.ShowMenu, a11y.Expand:
			s.OpenMenu()
			return true
		case a11y.Collapse:
			if s.close != nil {
				s.close()
			}
			return true
		}
	}
	return s.Button.AccessRequest(key, r)
}

// menuKey reports whether e is a key press that opens a MenuButton's
// or SplitButton's menu: Down, or Alt+Down as for a Dropdown.
func menuKey(e Event) bool {
	k, ok := e.(*KeyEvent)
	if !ok || !k.Pressed || k.Key != window.KeyDown {
		return false
	}
	m := k.Mods &^ (window.ModCapsLock | window.ModNumLock)
	return m == 0 || m == window.ModAlt
}

// openButtonMenu opens items below b, which owner embeds, unless open
// (the close function of its menu) is set or there is nothing to open,
// and returns the close function of the menu that shows. onClosed runs
// when the menu closes.
func openButtonMenu(b *Button, owner Widget, items []*MenuItem, open func(), onClosed func()) func() {
	if open != nil || b.Disabled() || len(items) == 0 || b.Root() == nil {
		return open
	}
	b.endOpen = true
	b.Invalidate()
	r := b.Root()
	m := r.pushMenu(owner, items, b.WindowRect(), window.PopupBelow, func() {
		b.endOpen = false
		b.Invalidate()
		onClosed()
	})
	r.reanchor(m.layer, b.self, b.WindowRect)
	return m.onDone
}
