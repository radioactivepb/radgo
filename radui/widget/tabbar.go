package widget

import (
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// TabBar is a row of document tabs, as editors and browsers have: each
// tab has a title, an optional icon and a close button, and shows a dot
// while its document has unsaved changes. Unlike Tabs it holds no
// pages: the application shows what the selected tab stands for, which
// lets many tabs share one editor. Tabs shrink, then scroll, when they
// do not fit. Clicking the close button or middle-clicking a tab calls
// OnClose; the application removes the tab (or asks first).
//
// A full bar scrolls with the wheel and stays where the user left it:
// the selected tab is scrolled into view when the selection or the bar's
// width changes, and kept in view while other changes move it. The left
// and middle buttons are the bar's; a right click goes on to the
// ContextMenu of the bar or of a widget around it, on a tab too.
//
// With Reorderable set, tabs can be dragged to another place (a press
// that moves less than 5 pixels is still a click), scrolling the bar
// near its edges, with Escape cancelling the drag, or moved with
// Ctrl+Shift+Page Up and Ctrl+Shift+Page Down. The bar reorders its
// tabs itself, keeps the selection on the same tab and then calls
// OnReorder so the application can reorder what the tabs stand for.
//
// A Drag (see List.OnDragStart) that rests on a tab selects it, and
// OnDragOver and OnDrop let items be dropped onto a tab.
//
// With OnNew set, a "+" button follows the last tab, and stays at the
// end of a full bar. DocTabs is a TabBar that holds the pages too.
//
// In a right-to-left layout (Base.Direction) the bar is the mirror
// image: the first tab is at the right, each tab's icon and title at
// its right and close button at its left, and Left and Right follow
// that order. Icons are drawn as given, not flipped.
//
// Make one with NewTabBar; the zero TabBar is not usable.
type TabBar struct {
	Base
	// OnSelect is called when the user picks a tab. Select, Add, Insert
	// and Remove do not call it, even when they move the selection.
	OnSelect func(i int)
	// OnClose is called when the user asks to close a tab.
	OnClose func(i int)
	// NoClose hides the close buttons.
	NoClose bool
	// OnNew, if set, shows a "+" button after the last tab and is called
	// when it is clicked; the application adds the tab. Give the command
	// a keyboard shortcut too (Ctrl+T in browsers): the button takes no
	// focus of its own. Set it before the bar is shown, or call Relayout
	// after.
	//
	// Experimental: new in 1.5, may change in a minor release.
	OnNew func()
	// Reorderable lets the user move tabs; see OnReorder. The zero
	// value keeps tabs fixed.
	Reorderable bool
	// OnReorder is called after the user moved tab from to index to
	// (both in [0, Len), different): the tab that was at from is now at
	// to and the tabs between shifted by one, in the bar's logical order
	// (the first tab is at the right in a right-to-left bar). The bar
	// has already reordered its own tabs and kept the selection on the
	// same tab; OnSelect is not called. The application reorders its
	// documents the same way. Unlike List.OnMove, to is the new index,
	// not a gap counted before the move, so MoveRows does not fit:
	//
	//	tabs.OnReorder = func(from, to int) {
	//		d := docs[from] // before Delete shifts the slice
	//		docs = slices.Insert(slices.Delete(docs, from, from+1), to, d)
	//	}
	OnReorder func(from, to int)
	// OnDragOver, if set, lets a Drag drop onto a tab (a file onto a
	// folder's tab, a note onto a notebook): it returns what dropping d
	// onto tab i would do (window.DragMove or DragCopy), or DragNone to
	// refuse; OnDrop does the drop. A drag that hovers over a tab for a
	// moment selects it in any case, so the items can be dropped into
	// what the tab shows.
	OnDragOver func(d *Drag, i int) window.DragAction
	OnDrop     func(d *Drag, i int, action window.DragAction)
	// OnDragOut, if set, lets the user drag a tab out of a Reorderable
	// bar, as docking panels do: when a reordering drag of tab i moves
	// more than one bar height above or below the bar, or that far past
	// one of its ends and out of the window, OnDragOut(i) is called, and
	// a Drag it returns is started with Root.BeginDrag in place of the
	// reorder (OnReorder is not called). Returning nil keeps reordering,
	// and OnDragOut is asked again when the pointer next moves out that
	// far.
	OnDragOut func(i int) *Drag

	tabs       []tabItem
	sel        int
	hover      int
	hoverClose bool
	pressClose int
	hoverNew   bool // the pointer is over the "+" button
	pressNew   bool // and was pressed there
	scroll     float64
	tabX       []float64 // left edges in content coordinates, plus the end

	// What Arrange scrolls to show (see show).
	selL, selR float64 // where the selected tab was last put
	arrangedW  float64 // the width the tabs were last put in
	stale      bool    // the tabs changed since
	revealSel  bool    // show the selected tab at the next Arrange

	// dragging a tab to reorder it
	pressTab int     // tab pressed, or -1
	pressX   float64 // where, in logical content coordinates
	dragging bool
	dragGap  int // the gap the tab would go to, from 0 to Len
	dragPos  gfx.Point
	stopAuto func()

	dnd tabDnd // drag and drop onto tabs (tabbar_dnd.go)

	onSelected func() // DocTabs: the selection may have moved
}

type tabItem struct {
	title    string
	modified bool
	icon     Icon
	lay      *text.Layout
	held     bool // a waiting drop was let go on it (holdDrop)
}

// NewTabBar returns an empty tab bar.
func NewTabBar() *TabBar {
	t := &TabBar{sel: -1, hover: -1, pressClose: -1, pressTab: -1}
	t.dnd.over, t.dnd.spring = -1, -1
	t.SetFocusable(true)
	return t
}

// Len returns the number of tabs.
func (t *TabBar) Len() int { return len(t.tabs) }

// Add appends a tab and returns its index. The first tab added is
// selected.
func (t *TabBar) Add(title string) int {
	t.tabs = append(t.tabs, tabItem{title: title})
	if t.sel < 0 {
		t.sel = 0
	}
	t.changed()
	return len(t.tabs) - 1
}

// Insert puts a tab titled title at index i; an i outside [0, Len] is
// moved to the nearest end. The selected tab stays selected (its index
// moves up when the new tab goes before it); the first tab ever added is
// selected. OnSelect is not called.
func (t *TabBar) Insert(i int, title string) {
	i = clampInt(i, 0, len(t.tabs))
	t.cancelDrag()
	t.tabs = append(t.tabs[:i], append([]tabItem{{title: title}}, t.tabs[i:]...)...)
	if t.sel < 0 {
		t.sel = 0
	} else if i <= t.sel {
		t.sel++
	}
	t.pressClose = -1 // the pressed tab's index moved: the release closes nothing
	t.changed()
}

// Remove deletes tab i. The selection stays on the same tab, or moves
// to its right-hand neighbour (left at the end) when i was selected;
// OnSelect is not called.
func (t *TabBar) Remove(i int) {
	if i < 0 || i >= len(t.tabs) {
		return
	}
	t.cancelDrag()
	t.revealSel = t.revealSel || i == t.sel // its neighbour, shown
	t.tabs = append(t.tabs[:i], t.tabs[i+1:]...)
	switch {
	case len(t.tabs) == 0:
		t.sel = -1
	case i < t.sel || t.sel >= len(t.tabs):
		t.sel--
	}
	t.hover = -1
	t.pressClose = -1 // the pressed tab's index moved or it is gone
	t.changed()
}

// Title returns tab i's title. It panics if i is not in [0, Len).
func (t *TabBar) Title(i int) string { return t.tabs[i].title }

// SetTitle renames tab i. An i outside [0, Len) does nothing.
func (t *TabBar) SetTitle(i int, s string) {
	if i >= 0 && i < len(t.tabs) && t.tabs[i].title != s {
		t.tabs[i].title, t.tabs[i].lay = s, nil
		t.changed()
	}
}

// SetModified shows or hides tab i's unsaved-changes dot.
func (t *TabBar) SetModified(i int, on bool) {
	if i >= 0 && i < len(t.tabs) && t.tabs[i].modified != on {
		t.tabs[i].modified = on
		t.Invalidate()
		t.accessChanged()
	}
}

// Modified reports whether tab i shows the unsaved-changes dot.
func (t *TabBar) Modified(i int) bool { return t.tabs[i].modified }

// SetIcon sets the icon drawn before tab i's title (nil for none).
func (t *TabBar) SetIcon(i int, ic Icon) {
	if i >= 0 && i < len(t.tabs) {
		t.tabs[i].icon = ic
		t.changed()
	}
}

// Selected returns the selected tab, or -1 when there are none.
func (t *TabBar) Selected() int { return t.sel }

// Select selects tab i and scrolls it into view, without calling
// OnSelect.
func (t *TabBar) Select(i int) {
	if i < 0 || i >= len(t.tabs) {
		return
	}
	t.sel = i
	t.show()
	t.Invalidate()
	t.accessChanged()
	if t.onSelected != nil {
		t.onSelected()
	}
}

// show scrolls the selected tab into view, again at the next Arrange if
// the tabs changed since the last one.
func (t *TabBar) show() {
	t.revealSel = t.revealSel || t.stale
	t.reveal(t.sel)
	t.noteSel()
}

// noteSel records where the selected tab is.
func (t *TabBar) noteSel() {
	t.selL, t.selR = 0, 0
	if t.sel >= 0 && t.sel+1 < len(t.tabX) {
		t.selL, t.selR = t.tabX[t.sel], t.tabX[t.sel+1]
	}
}

func (t *TabBar) changed() {
	t.stale = true
	t.Relayout()
	t.Invalidate()
	t.accessChanged()
}

func (t *TabBar) pick(i int) {
	if i >= 0 && i < len(t.tabs) && i != t.sel {
		t.Select(i)
		if t.OnSelect != nil {
			t.OnSelect(i)
		}
	}
}

// ThemeChanged drops the cached title layouts.
func (t *TabBar) ThemeChanged() {
	for i := range t.tabs {
		t.tabs[i].lay = nil
	}
}

func (t *TabBar) layout(i int) *text.Layout {
	if t.tabs[i].lay == nil {
		t.tabs[i].lay = t.Theme().Body().Layout(t.tabs[i].title, text.Options{})
	}
	return t.tabs[i].lay
}

func (t *TabBar) closeW() float64 {
	if t.NoClose {
		return 0
	}
	return 20
}

// natural is tab i's width before shrinking.
func (t *TabBar) natural(i int) float64 {
	th := t.Theme()
	w := t.layout(i).Width + 2*th.Padding + t.closeW()
	if t.tabs[i].icon != nil {
		w += 22
	}
	return clamp(w, 90, 240)
}

// plusW is the width of the "+" button, 0 without one.
func (t *TabBar) plusW() float64 {
	if t.OnNew == nil {
		return 0
	}
	return t.Theme().ControlHeight + 4
}

// viewW is the room for the tabs: the bar less the "+" button.
func (t *TabBar) viewW() float64 { return max(0, t.rect.W-t.plusW()) }

// plusRect is the "+" button's rectangle in local coordinates: after
// the last tab, or at the end of a full bar. Empty without OnNew.
func (t *TabBar) plusRect() gfx.Rect {
	if t.OnNew == nil {
		return gfx.Rect{}
	}
	x := 0.0
	if n := len(t.tabX); n > 0 {
		x = min(max(0, t.tabX[n-1]-t.scroll), t.viewW())
	}
	return t.mirror(gfx.Rect{X: x, W: t.plusW(), H: t.rect.H})
}

// Measure is one control height tall, as wide as the tabs want.
func (t *TabBar) Measure(c Constraints) Size {
	w := 0.0
	for i := range t.tabs {
		w += t.natural(i)
	}
	return c.Clamp(Size{w + t.plusW(), t.Theme().ControlHeight + 6})
}

// Arrange shrinks the tabs to fit, down to a minimum, then scrolls.
func (t *TabBar) Arrange() {
	was, scroll := slices.Clone(t.tabX), t.scroll
	// Not a tab the user has scrolled away from: a layout for anything
	// else in the window arranges the bar too.
	const slack = 0.5 // rounding
	view := t.viewW()
	follow := t.revealSel || view != t.arrangedW ||
		t.selR > t.selL && t.selL >= scroll-slack && t.selR <= scroll+t.arrangedW+slack
	t.tabX = t.tabX[:0]
	total := 0.0
	ws := make([]float64, len(t.tabs))
	for i := range t.tabs {
		ws[i] = t.natural(i)
		total += ws[i]
	}
	if total > view && total > 0 {
		k := max(view/total, 0)
		total = 0
		for i := range ws {
			ws[i] = max(ws[i]*k, 72)
			total += ws[i]
		}
	}
	x := 0.0
	for _, w := range ws {
		t.tabX = append(t.tabX, x)
		x += w
	}
	t.tabX = append(t.tabX, x)
	t.scroll = clamp(t.scroll, 0, max(0, x-view))
	if follow && t.sel >= 0 {
		t.reveal(t.sel)
	}
	t.arrangedW, t.stale, t.revealSel = view, false, false
	t.noteSel()
	if t.scroll != scroll || !slices.Equal(t.tabX, was) {
		t.accessChanged() // the tabs moved in a bar that did not
	}
}

func (t *TabBar) reveal(i int) {
	if i+1 >= len(t.tabX) {
		return
	}
	l, r := t.tabX[i], t.tabX[i+1]
	switch {
	case l < t.scroll:
		t.scroll = l
	case r > t.scroll+t.viewW():
		t.scroll = min(r-t.viewW(), l) // of one wider than the bar, the start
	}
}

// TabRect returns tab i's bounds in the bar's own coordinates, as last
// laid out (scrolled, and mirrored in a right-to-left bar); an empty
// rectangle for i outside [0, Len) or before the bar was laid out.
func (t *TabBar) TabRect(i int) gfx.Rect {
	if i < 0 || i+1 >= len(t.tabX) || i >= len(t.tabs) {
		return gfx.Rect{}
	}
	return t.tabRect(i)
}

// tabRect is tab i's rectangle in local coordinates.
func (t *TabBar) tabRect(i int) gfx.Rect { return t.mirror(t.ltrTabRect(i)) }

// ltrTabRect is tab i's rectangle in a left-to-right bar.
func (t *TabBar) ltrTabRect(i int) gfx.Rect {
	return gfx.Rect{X: t.tabX[i] - t.scroll, W: t.tabX[i+1] - t.tabX[i], H: t.rect.H}
}

// mirror places a rectangle laid out left to right in the bar's
// direction.
func (t *TabBar) mirror(r gfx.Rect) gfx.Rect {
	if t.rtl() {
		return mirrorX(r, t.rect.W)
	}
	return r
}

func (t *TabBar) closeRect(i int) gfx.Rect {
	r := t.ltrTabRect(i)
	s := 18.0
	return t.mirror(gfx.Rect{X: r.X + r.W - s - 6, Y: (r.H - s) / 2, W: s, H: s})
}

func (t *TabBar) tabAt(p gfx.Point) (i int, onClose bool) {
	if contains(t.plusRect(), p) {
		return -1, false // a tab scrolled under the button
	}
	for i := 0; i+1 < len(t.tabX); i++ {
		if contains(t.tabRect(i), p) {
			return i, !t.NoClose && contains(t.closeRect(i), p)
		}
	}
	return -1, false
}

// PaintsHover reports that the TabBar looks different when hovered (HoverPainter).
func (t *TabBar) PaintsHover() bool { return true }

// Paint draws the tabs: the selected one raised in the editor's colour,
// the others on the window's.
func (t *TabBar) Paint(p *Painter) {
	th := p.Theme
	r := t.Bounds()
	p.Save()
	p.Clip(r)
	p.Fill(gfx.Rect{Y: r.H - 1, W: r.W, H: 1}, th.Border)
	if t.OnNew != nil {
		p.Save()
		p.Clip(t.mirror(gfx.Rect{W: t.viewW(), H: r.H})) // tabs end at the button
	}
	for i := range t.tabs {
		if i+1 >= len(t.tabX) {
			break
		}
		lr := t.ltrTabRect(i) // the parts are placed left to right, then mirrored
		tr := t.mirror(lr)
		if tr.X+tr.W < 0 || tr.X > r.W {
			continue
		}
		col := th.TextMuted
		switch {
		case i == t.sel:
			p.Fill(tr, th.Field)
			p.Fill(gfx.Rect{X: tr.X, Y: 0, W: tr.W, H: 2}, th.Accent)
			p.Fill(gfx.Rect{X: tr.X, W: 1, H: tr.H}, th.Border)
			p.Fill(gfx.Rect{X: tr.X + tr.W - 1, W: 1, H: tr.H}, th.Border)
			col = th.Text
		case i == t.hover:
			p.Fill(tr, th.Hover)
			col = th.Text
		default:
			if i+1 != t.sel {
				p.Fill(t.mirror(gfx.Rect{X: lr.X + lr.W - 1, Y: lr.H * 0.25, W: 1, H: lr.H * 0.5}), th.Border)
			}
		}
		x := lr.X + th.Padding
		if ic := t.tabs[i].icon; ic != nil {
			ic(p, t.mirror(gfx.Rect{X: x, Y: (tr.H - 16) / 2, W: 16, H: 16}), col)
			x += 22
		}
		avail := lr.X + lr.W - x - th.Padding*0.5 - t.closeW()
		lay := t.layout(i)
		if lay.Width > avail {
			lay = th.Body().Layout(t.tabs[i].title, text.Options{MaxWidth: max(1, avail), Truncate: true})
		}
		p.DrawLayout(lay, t.mirror(gfx.Rect{X: x, W: lay.Width}).X, (tr.H-lay.Height)/2, col)
		if !t.NoClose {
			cr := t.closeRect(i)
			switch {
			case i == t.hover && t.hoverClose:
				p.FillRound(cr, cr.W/2, th.Hover)
				closeIcon(p, cr.Inset(3), th.Text)
			case t.tabs[i].modified:
				p.FillCircle(cr.X+cr.W/2, cr.Y+cr.H/2, 4, col)
			case i == t.sel || i == t.hover:
				closeIcon(p, cr.Inset(3), col)
			}
		} else if t.tabs[i].modified {
			p.FillCircle(t.mirror(gfx.Rect{X: lr.X + lr.W - 10}).X, tr.H/2, 3.5, col)
		}
		if i == t.sel && t.focused && t.Root().WindowFocused() {
			p.FocusRing(tr.Inset(3), th.Radius)
		}
	}
	if t.dragging {
		x := t.mirror(gfx.Rect{X: t.tabX[min(t.dragGap, len(t.tabX)-1)] - t.scroll}).X
		x = clamp(x, 1, r.W-1)
		p.Fill(gfx.Rect{X: x - 1, Y: 3, W: 2, H: r.H - 6}, th.Accent)
	}
	t.paintDrop(p)
	if t.OnNew != nil {
		p.Restore()
		pr := t.plusRect()
		cx, cy := pr.X+pr.W/2, pr.Y+pr.H/2
		col := th.TextMuted
		switch {
		case t.Disabled():
			col = th.TextDisabled
		case t.hoverNew:
			p.FillRound(gfx.Rect{X: cx - 11, Y: cy - 11, W: 22, H: 22}, 11, th.Hover)
			col = th.Text
		}
		p.Line(cx-5, cy, cx+5, cy, 1.5, col)
		p.Line(cx, cy-5, cx, cy+5, 1.5, col)
	}
	p.Restore()
}

// overflows reports whether the tabs are wider than the bar, which then
// scrolls.
func (t *TabBar) overflows() bool {
	n := len(t.tabX)
	return n > 0 && t.tabX[n-1] > t.viewW()
}

// Event handles an input event for the TabBar and reports whether it used it (Widget).
func (t *TabBar) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerMove, PointerEnter, PointerLeave:
			if t.pressed && t.pressTab >= 0 && e.Kind != PointerLeave {
				t.dragTo(e.Pos)
				return true
			}
			i, onClose := -1, false
			if e.Kind != PointerLeave {
				i, onClose = t.tabAt(e.Pos)
			}
			onNew := e.Kind != PointerLeave && contains(t.plusRect(), e.Pos)
			if i != t.hover || onClose != t.hoverClose || onNew != t.hoverNew {
				t.hover, t.hoverClose, t.hoverNew = i, onClose, onNew
				t.Invalidate()
			}
		case PointerDown:
			if e.Button == window.ButtonLeft && contains(t.plusRect(), e.Pos) {
				t.pressNew = true
				return true
			}
			i, onClose := t.tabAt(e.Pos)
			switch {
			case i < 0:
			case e.Button == window.ButtonLeft && onClose:
				t.pressClose = i
			case e.Button == window.ButtonLeft:
				// Note the press before OnSelect runs: if it adds or
				// removes a tab, cancelDrag drops the press instead of
				// leaving a stale index that would drag another tab.
				if t.Reorderable {
					t.pressTab, t.pressX = i, t.logicalX(e.Pos.X)
				}
				t.pick(i)
			case e.Button == window.ButtonMiddle:
				t.pressClose = i
			}
			// Another button goes on to the ContextMenu, except during
			// a drag.
			return i >= 0 && (e.Button == window.ButtonLeft || e.Button == window.ButtonMiddle) || t.pressTab >= 0
		case PointerCancel:
			t.pressNew = false
			t.finishDrag(false)
			t.pressTab = -1
		case PointerUp:
			if t.pressTab >= 0 && e.Button != window.ButtonLeft {
				// Only the button that started the drag ends it: a
				// right or middle release mid-drag is not a drop.
				return true
			}
			if t.pressNew {
				if e.Button == window.ButtonLeft {
					t.pressNew = false
					if contains(t.plusRect(), e.Pos) && t.OnNew != nil {
						t.OnNew()
					}
				}
				return true
			}
			if t.pressTab >= 0 {
				t.finishDrag(true)
				t.pressTab = -1
				return true
			}
			if t.pressClose >= 0 {
				i, onClose := t.tabAt(e.Pos)
				if i == t.pressClose && (onClose || e.Button == window.ButtonMiddle) && t.OnClose != nil {
					t.OnClose(i)
				}
				t.pressClose = -1
				return true
			}
		case PointerScroll:
			d := e.Scroll.Y
			if e.Scroll.X != 0 {
				d = e.Scroll.X
				if t.rtl() {
					d = -d // sideways scrolling is physical; the offset runs from the right
				}
			}
			if t.overflows() {
				step := 40.0
				if e.Precise {
					step = 10 // the window reports touchpad pixels / 10
				}
				t.scroll = clamp(t.scroll+d*step, 0, t.tabX[len(t.tabX)-1]-t.viewW())
				t.Invalidate()
				return true
			}
		}
	case *KeyEvent:
		if !e.Pressed {
			return false
		}
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		// Without the focus too: the Root offers it to the bar that has
		// the pointer.
		if t.dragging && e.Key == window.KeyEscape {
			t.finishDrag(false)
			t.pressTab = -1 // further motion with the button down must not restart the drag
			return true
		}
		if !t.focused {
			return false
		}
		if t.Reorderable && m == window.ModCtrl|window.ModShift && t.sel >= 0 {
			switch e.Key {
			case window.KeyPageUp:
				t.move(t.sel, t.sel-1)
				return true
			case window.KeyPageDown:
				t.move(t.sel, t.sel+1)
				return true
			}
		}
		switch k := t.visualKey(e.Key); {
		case m == 0 && k == window.KeyRight:
			t.pick(min(t.sel+1, len(t.tabs)-1))
		case m == 0 && k == window.KeyLeft:
			t.pick(max(t.sel-1, 0))
		case m == 0 && e.Key == window.KeyHome:
			t.pick(0)
		case m == 0 && e.Key == window.KeyEnd:
			t.pick(len(t.tabs) - 1)
		case m == 0 && e.Key == window.KeyDelete && !t.NoClose && t.OnClose != nil && t.sel >= 0:
			t.OnClose(t.sel)
		default:
			return false
		}
		return true
	}
	return false
}

// logicalX converts a local x to the bar's logical content coordinates:
// from the start edge, scroll included, so a right-to-left bar reads the
// same as a left-to-right one.
func (t *TabBar) logicalX(x float64) float64 {
	if t.rtl() {
		x = t.rect.W - x
	}
	return x + t.scroll
}

// gapAt returns the gap (0 before the first tab, Len after the last)
// nearest to the logical content x.
func (t *TabBar) gapAt(x float64) int {
	gap := 0
	for i := 0; i+1 < len(t.tabX); i++ {
		if (t.tabX[i]+t.tabX[i+1])/2 < x {
			gap = i + 1
		}
	}
	return gap
}

// dragTo follows the pointer during a reorder drag.
func (t *TabBar) dragTo(pos gfx.Point) {
	if t.dragOut(pos) {
		return
	}
	if !t.dragging {
		if math.Abs(t.logicalX(pos.X)-t.pressX) < t.Root().slop() {
			return
		}
		t.dragging = true
	}
	t.dragPos = pos
	t.dragGap = t.gapAt(t.logicalX(pos.X))
	t.Invalidate()
	// Scroll when the pointer is near or past either end of the bar.
	const edge = 24.0
	near := func(p gfx.Point) float64 { // distance into an edge zone, signed toward the scroll direction
		x := p.X
		if t.rtl() {
			x = t.rect.W - x
		}
		switch {
		case x < edge:
			return -(edge - x)
		case x > t.viewW()-edge:
			return x - (t.viewW() - edge)
		}
		return 0
	}
	if near(pos) != 0 && t.stopAuto == nil && t.Root() != nil {
		last := time.Time{}
		t.stopAuto = t.Root().Animate(func(now time.Time) bool {
			v := near(t.dragPos)
			if !t.dragging || v == 0 {
				t.stopAuto = nil
				return false
			}
			dt := 0.016
			if !last.IsZero() {
				dt = min(now.Sub(last).Seconds(), 0.1)
			}
			last = now
			if n := len(t.tabX); n > 0 {
				t.scroll = clamp(t.scroll+v*12*dt, 0, max(0, t.tabX[n-1]-t.viewW()))
			}
			t.dragGap = t.gapAt(t.logicalX(t.dragPos.X))
			t.Invalidate()
			return true
		})
	}
}

// dragOut hands a reorder drag that left the bar by more than its
// height to OnDragOut's Drag, and reports whether it did. Starting the
// Drag cancels the bar's press (Root.BeginDrag), which ends the
// reorder without moving the tab.
func (t *TabBar) dragOut(pos gfx.Point) bool {
	r := t.Root()
	if t.OnDragOut == nil || t.pressTab < 0 || !t.farOut(pos) {
		return false
	}
	d := t.OnDragOut(t.pressTab)
	if d == nil || r == nil {
		return false
	}
	if !r.BeginDrag(d) {
		return false
	}
	t.finishDrag(false) // in case the bar did not hold the capture
	t.pressTab = -1
	return true
}

// farOut reports whether pos is more than the bar's height above or
// below it, or that far past an end and outside the window. Past an end
// inside the window the drag stays a reorder: it is how a tab is moved
// to the first or last place, and it scrolls the bar (see dragTo).
func (t *TabBar) farOut(pos gfx.Point) bool {
	h := t.rect.H
	if pos.Y < -h || pos.Y > 2*h {
		return true
	}
	r := t.Root()
	if r == nil || pos.X >= -h && pos.X <= t.rect.W+h {
		return false
	}
	wr := t.WindowRect()
	return !r.windowRect().Contains(gfx.Point{X: wr.X + pos.X, Y: wr.Y + pos.Y})
}

// finishDrag ends a reorder drag, moving the tab if apply is set.
func (t *TabBar) finishDrag(apply bool) {
	if !t.dragging {
		return
	}
	t.dragging = false
	if t.stopAuto != nil {
		t.stopAuto()
		t.stopAuto = nil
	}
	t.Invalidate()
	if apply && t.pressTab >= 0 {
		to := t.dragGap
		if to > t.pressTab {
			to-- // the gap is counted before the tab leaves
		}
		t.move(t.pressTab, to)
	}
}

// cancelDrag drops a press or drag on a tab, as Insert and Remove shift
// the indices it holds: the release must not move another tab.
func (t *TabBar) cancelDrag() {
	t.finishDrag(false)
	t.pressTab = -1
}

// move moves tab from to index to, keeps the selection on the same tab
// and reports it to OnReorder. Indices outside [0, Len) or equal do
// nothing.
func (t *TabBar) move(from, to int) {
	n := len(t.tabs)
	if from < 0 || from >= n || to < 0 || to >= n || from == to {
		return
	}
	it := t.tabs[from]
	if from < to {
		copy(t.tabs[from:], t.tabs[from+1:to+1])
	} else {
		copy(t.tabs[to+1:], t.tabs[to:from])
	}
	t.tabs[to] = it
	t.revealSel = t.revealSel || t.sel == from // the moved tab is in view
	switch {
	case t.sel == from:
		t.sel = to
	case from < t.sel && t.sel <= to:
		t.sel--
	case to <= t.sel && t.sel < from:
		t.sel++
	}
	t.hover = -1
	t.changed()
	if t.OnReorder != nil {
		t.OnReorder(from, to)
	}
}

// Access describes the bar as a tab list with a tab per document.
func (t *TabBar) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleTabList
	for i := range t.tabs {
		if i+1 >= len(t.tabX) {
			break
		}
		n := c.Virtual(i, t.tabRect(i))
		n.Role = a11y.RoleTab
		n.Name = t.tabs[i].title
		if t.tabs[i].modified {
			n.Description = stringsOf(t).Modified
		}
		n.States |= a11y.Selectable
		if i == t.sel {
			n.States |= a11y.Selected
		}
		n.Actions = []a11y.Action{a11y.Click}
	}
	if t.OnNew != nil {
		n := c.Virtual(newTabKey, t.plusRect())
		n.Role = a11y.RoleButton
		n.Name = stringsOf(t).NewTab
		n.Actions = []a11y.Action{a11y.Click}
	}
	if t.sel >= 0 {
		c.FocusVirtual(t.sel)
	}
}

// newTabKey is the accessibility key of the "+" button, past any tab's.
const newTabKey = 1 << 30

// AccessRequest carries out an assistive technology request on part key of the TabBar (AccessActor).
func (t *TabBar) AccessRequest(key int, r a11y.Request) bool {
	if key == newTabKey && t.OnNew != nil && r.Kind == a11y.DoAction && r.Action == a11y.Click && !t.Disabled() {
		t.OnNew()
		return true
	}
	if key >= 0 && key < len(t.tabs) && r.Kind == a11y.DoAction && (r.Action == a11y.Click || r.Action == a11y.Focus) {
		t.pick(key)
		return true
	}
	return false
}
