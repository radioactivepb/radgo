package widget

import (
	"runtime"
	"slices"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// TitleBar is a title bar the app draws itself, for a window opened
// with window.Options.CustomTitleBar (AppOptions.Window or
// Run's options): a row that holds the app's own items (a title Label,
// tabs, a search field, account buttons) and the window's minimize,
// maximize and close buttons, in the platform's order and on its side.
// Put it at the top of the window's content:
//
//	bar := widget.NewTitleBar(widget.NewLabel("Notes"), widget.NewSpacer(), search)
//	root.SetContent(widget.Column(bar, body))
//
// Dragging the bar's empty space and its labels moves the window, a
// double click maximizes or restores it, and a right click opens the
// window menu where the platform has one; the bar's other items are
// ordinary controls. After each layout the bar gives the window these
// areas (window.Window.SetTitleBarAreas): the whole bar as
// window.TitleBarDrag, then every item that is not a Label, Spacer or
// Separator as window.TitleBarClient, and the maximize button as
// window.TitleBarMaximize (Snap Layouts on Windows 11). A bar that is
// hidden (itself or through an ancestor) or taken out of the Root takes
// its areas back at the next layout, and the window has none: an app
// that wants the window to stay movable without the bar (in
// fullscreen, say) sets its own after that layout.
//
// On macOS the window keeps its own close, minimize and zoom buttons at
// the top left: the bar leaves room for them
// (window.Window.SystemButtons) and draws none of its own. The room is on
// the side of the window where the system has its buttons, also in a
// right-to-left bar, whose items are otherwise mirrored; in fullscreen,
// where macOS hides its buttons, the bar leaves no room. Elsewhere it
// draws minimize, maximize (restore while maximized) and close, at the end
// of the bar also without a Spacer, unless the bar sets Justify or Wrap. On
// KDE and GNOME it has the buttons that the user chose for the desktop's own
// title bars, on the side they chose (window.App.TitleButtons): GNOME, left
// as it comes, has a close button only. One line changes that, on every
// desktop but macOS:
//
//	bar.ButtonSide = widget.ButtonsAtEnd   // always minimize, maximize, close at the right
//	bar.ButtonSide = widget.ButtonsAtStart // always close, minimize, maximize at the left
//	bar.Buttons = []window.TitleButton{window.TitleButtonMinimize, window.TitleButtonClose} // only these, on the desktop's side
//
// With both ButtonSide and Buttons the bar looks the same on every desktop,
// and SetWindowButtons takes buttons of the app's own. In a window without a custom title bar, or a Root with no
// window, the bar is an ordinary row without window buttons. It turns into
// one, and back, when window.Options.PreferSystemTitleBar or
// window.Window.SetDecorated change who draws the title bar.
//
// It is a Flex: Gap, Padding, Background and Justify work, and
// SetChildren and Add keep the window buttons at their end. The close
// button calls Root.Close, so OnClose is asked first. SetWindowButtons
// changes the buttons' order or puts the app's own in their place.
type TitleBar struct {
	Flex
	// Divider draws a line along the bottom edge. NewTitleBar turns it
	// on.
	Divider bool
	// ButtonSide is the end of the bar that the window buttons are at, where
	// the bar draws them: the desktop's by default. Set it before the bar is
	// shown, or call Relayout after.
	//
	// Experimental: new in 1.3.
	ButtonSide ButtonSide
	// Buttons are the window buttons that the bar draws, in any order: they
	// stand as is usual at their end of the bar, side by side. Nil has those
	// of ButtonSide, and an empty slice none. SetWindowButtons overrides it.
	// Set it before the bar is shown, or call Relayout after.
	//
	// Experimental: new in 1.3.
	Buttons []window.TitleButton

	lead, trail          *Spacer // room for macOS's buttons at the start or end
	minimize, max, close *Button
	// startButtons and buttons hold the window buttons at each end, side by
	// side; both are hidden unless the bar draws them. placeButtons fills
	// them.
	startButtons, buttons *Flex
	own                   []Widget // SetWindowButtons' buttons, if ownButtons
	ownButtons            bool
	// maximize is the one of buttons that maximizes, for Snap Layouts: max
	// unless SetWindowButtons said otherwise.
	maximize  Widget
	maximized bool // the window's state that maximize was last drawn for
	items     []Widget
	// areas are the bar's own title bar areas from the last Arrange,
	// window units; publishAreas adds the layers over the bar.
	areas []window.TitleBarArea
}

// ButtonSide says at which end of a TitleBar the window buttons are. In a
// right-to-left bar the start is at the right.
//
// Experimental: new in 1.3.
type ButtonSide uint8

// ButtonSide values.
//
// Experimental: new in 1.3.
const (
	// ButtonsAsDesktop has the buttons where the desktop's own title bars
	// have them (window.App.TitleButtons). Those of TitleBar.Buttons and
	// SetWindowButtons stay together, at the end where the desktop has its close button.
	ButtonsAsDesktop ButtonSide = iota
	// ButtonsAtStart has close, minimize and maximize at the start of the
	// bar, whichever of them the desktop has.
	ButtonsAtStart
	// ButtonsAtEnd has minimize, maximize and close at the end of the bar,
	// whichever of them the desktop has.
	ButtonsAtEnd
)

// titleBarHeight is the bar's least height, logical pixels.
const titleBarHeight = 38

// titleBarPad is the room before the first item. Window buttons go without:
// they reach to the edge.
const titleBarPad = 8

// NewTitleBar returns a title bar holding items.
func NewTitleBar(items ...Widget) *TitleBar {
	t := &TitleBar{Divider: true, lead: &Spacer{}, trail: &Spacer{}}
	t.trail.hidden = true // no gap for it
	t.Axis, t.Gap, t.Align = Horizontal, 4, AlignCenter
	t.Padding = Insets{Left: titleBarPad}
	t.MinH = titleBarHeight
	t.minimize = t.windowButton(titleMinimizeIcon, func(w *window.Window) { w.Minimize() })
	t.max = t.windowButton(t.maximizeIcon, func(w *window.Window) { w.SetMaximized(!w.State().Maximized) })
	t.close = t.windowButton(closeIcon, nil)
	t.close.OnClick = func() {
		if r := t.Root(); r != nil {
			r.Close()
		}
	}
	t.startButtons, t.buttons, t.maximize = Row(), Row(t.minimize, t.max, t.close), t.max
	t.startButtons.Gap, t.buttons.Gap = 0, 0
	t.startButtons.hidden, t.buttons.hidden = true, true // until a layout finds a window with a custom title bar
	t.SetChildren(items...)
	return t
}

func (t *TitleBar) windowButton(ic Icon, act func(w *window.Window)) *Button {
	b := NewIconButton(ic, "", nil)
	b.MinW, b.MinH = 46, titleBarHeight
	b.SetFocusable(false) // as the system's window buttons: the keyboard has Alt+F4, Super+Up and the like
	if act != nil {
		b.OnClick = func() {
			if w := t.window(); w != nil {
				act(w)
			}
		}
	}
	return b
}

// window returns the bar's window when it has a custom title bar.
func (t *TitleBar) window() *window.Window {
	r := t.Root()
	if r == nil {
		return nil
	}
	if w := r.Window(); w != nil && w.CustomTitleBar() {
		return w
	}
	return nil
}

// SetChildren replaces the bar's items, keeping the window buttons.
func (t *TitleBar) SetChildren(items ...Widget) {
	t.items = append(t.items[:0:0], items...)
	t.rebuild()
}

// SetWindowButtons replaces the bar's window buttons with buttons, side by
// side in that order: the app's own widgets, those of WindowButtons, or some
// of each. With none, the bar draws no window buttons. maximize is the one
// of them that maximizes the window, or nil: resting the pointer on it shows
// Snap Layouts on Windows 11. The bar repaints it when the window has been
// maximized or restored, so that its icon can follow State().Maximized.
//
// The app's own buttons act through the window's Minimize and SetMaximized
// and the Root's Close:
//
//	min := widget.NewIconButton(minIcon, "Minimize", func() { root.Window().Minimize() })
//	quit := widget.NewIconButton(quitIcon, "Close", func() { root.Close() })
//	_, max, _ := bar.WindowButtons()
//	bar.SetWindowButtons(max, quit, min, max)
//
// They show where the bar's own would, but not on macOS, whose close, minimize
// and zoom buttons stay, and not in a window without a custom title bar. The
// bar keeps their order, also at its start; an app that wants the desktop's
// asks window.App.TitleButtons. ButtonSide holds for them too.
//
// Experimental: new in 1.3.
func (t *TitleBar) SetWindowButtons(maximize Widget, buttons ...Widget) {
	t.maximize = maximize
	t.own, t.ownButtons = append(t.own[:0:0], buttons...), true
	t.placeButtons(t.window())
	t.Relayout()
}

// WindowButtons returns the bar's own window buttons, to change their look
// (Icon, Kind, MinW) or to give them to SetWindowButtons. The bar sets their
// Label and Tooltip from the Root's Strings.
//
// Experimental: new in 1.3.
func (t *TitleBar) WindowButtons() (minimize, maximize, closeButton *Button) {
	return t.minimize, t.max, t.close
}

// Add appends items before the window buttons.
func (t *TitleBar) Add(items ...Widget) {
	t.items = append(t.items, items...)
	t.rebuild()
}

// Items returns the bar's items, without the window buttons.
func (t *TitleBar) Items() []Widget { return append([]Widget(nil), t.items...) }

// placeButtons puts the window buttons at the ends they belong at in window
// w, or nil.
func (t *TitleBar) placeButtons(w *window.Window) {
	desk := window.TitleButtonLayout{Right: []window.TitleButton{window.TitleButtonMinimize, window.TitleButtonMaximize, window.TitleButtonClose}}
	if w != nil {
		desk = w.App().TitleButtons()
	}
	atStart := t.ButtonSide == ButtonsAtStart || t.ButtonSide == ButtonsAsDesktop && slices.Contains(desk.Left, window.TitleButtonClose)
	var start, end []Widget
	switch {
	case !t.ownButtons && t.Buttons == nil && t.ButtonSide == ButtonsAsDesktop:
		start, end = t.standard(desk.Left), t.standard(desk.Right)
	case t.ownButtons && atStart:
		start = t.own
	case t.ownButtons:
		end = t.own
	case atStart:
		start = t.chosen(window.TitleButtonClose, window.TitleButtonMinimize, window.TitleButtonMaximize)
	default:
		end = t.chosen(window.TitleButtonMinimize, window.TitleButtonMaximize, window.TitleButtonClose)
	}
	if !slices.Equal(t.startButtons.Children(), start) || !slices.Equal(t.buttons.Children(), end) {
		t.startButtons.SetChildren(start...)
		t.buttons.SetChildren(end...)
	}
}

// chosen returns the bar's own buttons for those of order that Buttons names,
// or for all of them.
func (t *TitleBar) chosen(order ...window.TitleButton) []Widget {
	if t.Buttons != nil {
		order = slices.DeleteFunc(order, func(b window.TitleButton) bool { return !slices.Contains(t.Buttons, b) })
	}
	return t.standard(order)
}

// standard returns the bar's own buttons for those of the desktop.
func (t *TitleBar) standard(bs []window.TitleButton) (out []Widget) {
	for _, b := range bs {
		switch b {
		case window.TitleButtonMinimize:
			out = append(out, t.minimize)
		case window.TitleButtonMaximize:
			out = append(out, t.max)
		case window.TitleButtonClose:
			out = append(out, t.close)
		}
	}
	return out
}

// rebuild sets the Flex's children: the macOS gap, the window buttons at the
// start, the items, the gap for the other end and the window buttons there.
func (t *TitleBar) rebuild() {
	kids := append([]Widget{t.lead, t.startButtons}, t.items...)
	t.Flex.SetChildren(append(kids, t.trail, t.buttons)...)
}

// syncWindow shows or hides the window buttons and sizes the macOS gap
// for the bar's window. It runs at the start of each layout, so it sets
// the fields itself rather than asking for another layout.
func (t *TitleBar) syncWindow() {
	w := t.window()
	sys := gfx.Rect{}
	if w != nil {
		sys = w.SystemButtons()
	}
	t.placeButtons(w)
	none := w == nil || sys.W > 0 || runtime.GOOS == "darwin"
	t.startButtons.hidden = none || len(t.startButtons.Children()) == 0
	t.buttons.hidden = none || len(t.buttons.Children()) == 0
	t.lead.hidden = !t.startButtons.hidden // no gap before them
	t.startButtons.Margin = Insets{Left: -min(t.Padding.Left, titleBarPad), Right: titleBarPad - t.gap()}
	t.setRoom(sys)
	t.syncMaximize()
}

// setRoom leaves empty the part sys of the window that the system's
// window buttons cover, in window units. sys is on a physical side of the
// window: lead takes it if the bar starts there, else trail.
func (t *TitleBar) setRoom(sys gfx.Rect) {
	lead, trail := 0.0, 0.0
	if sys.W > 0 {
		r := t.Root()
		z, width := r.zoom(), r.windowRect().W
		room := (sys.X + sys.W) / z
		right := (sys.X+sys.W/2)/z > width/2
		if right {
			room = width - sys.X/z
		}
		if right == t.rtl() {
			lead = room
		} else {
			trail = room
		}
	}
	t.lead.MinW, t.trail.MinW = lead, trail
	t.lead.mcOK, t.trail.mcOK = false, false // measured again this layout
	t.trail.hidden = trail == 0
}

// syncMaximize names the maximize button Restore while the window is
// maximized, and Maximize otherwise, and repaints an app's own one when
// that changes. It runs on each layout, and the
// Root lays out again on a window.StateEvent.
func (t *TitleBar) syncMaximize() {
	if t.Root() == nil {
		return
	}
	s := stringsOf(t)
	label := s.Maximize
	w := t.window()
	maximized := w != nil && w.State().Maximized
	if maximized {
		label = s.Restore
	}
	if maximized != t.maximized {
		t.maximized = maximized
		if t.maximize != nil {
			t.maximize.WidgetBase().Invalidate()
		}
	}
	if t.max.Label != label || t.max.Tooltip != label {
		t.max.Label, t.max.Tooltip = label, label
		t.max.Invalidate() // the icon changes too
	}
}

// Measure returns the size the bar wants (Widget), after checking which
// window buttons it needs.
func (t *TitleBar) Measure(c Constraints) Size {
	t.syncWindow()
	return t.Flex.Measure(c)
}

// Arrange places the items and buttons (Widget) and gives the window
// the bar's title bar areas.
func (t *TitleBar) Arrange() {
	t.syncWindow()
	t.Flex.Arrange()
	t.buttonsToEnd()
	w := t.window()
	if w == nil {
		return
	}
	z := t.Root().zoom()
	win := func(r gfx.Rect) gfx.Rect { return gfx.Rect{X: r.X * z, Y: r.Y * z, W: r.W * z, H: r.H * z} }
	areas := []window.TitleBarArea{{Rect: win(t.WindowRect()), Part: window.TitleBarDrag}}
	items := append([]Widget(nil), t.items...)
	for _, bs := range []*Flex{t.startButtons, t.buttons} {
		if !bs.hidden {
			bs.Arrange() // place the buttons now, to read their rectangles
			items = append(items, bs.Children()...)
		}
	}
	for _, it := range items {
		switch it.(type) {
		case *Label, *Spacer, *Separator:
			continue
		}
		if it.WidgetBase().Hidden() {
			continue
		}
		part := window.TitleBarClient
		if it == t.maximize {
			part = window.TitleBarMaximize
		}
		areas = append(areas, window.TitleBarArea{Rect: win(it.WidgetBase().WindowRect()), Part: part})
	}
	t.areas = areas
	t.Root().titleBar = t
	t.publishAreas()
}

// buttonsToEnd moves the window buttons from beside the last item to the
// end of the bar, in a bar where nothing takes up the free room: no
// visible item grows, and Justify and Wrap are not set.
func (t *TitleBar) buttonsToEnd() {
	if t.buttons.hidden || t.Justify != JustifyStart || t.Wrap {
		return
	}
	for _, it := range t.items {
		if b := it.WidgetBase(); !b.hidden && b.Grow > 0 {
			return
		}
	}
	inner := t.Padding.Shrink(t.Bounds())
	was := t.buttons.rect
	r := was
	r.X = inner.X + inner.W - r.W
	if t.rtl() {
		r = mirrorX(r, t.rect.W)
		r.X = min(r.X, was.X) // a bar too narrow for its items stays as it is
	} else {
		r.X = max(r.X, was.X)
	}
	t.buttons.SetRect(r)
}

// publishAreas gives the window the bar's areas, then, as
// TitleBarClient, each layer drawn inside the window that covers part
// of the bar (a toast, an in-window dialog, menu or popup), so that a
// press on the layer reaches it rather than moving the window. A
// layer in a popup window of its own, and a tooltip, which takes no
// input, are left out. The Root calls it after placing its layers and
// after popping one.
func (t *TitleBar) publishAreas() {
	w, r := t.window(), t.Root()
	if w == nil || r == nil || t.areas == nil {
		return
	}
	z := r.zoom()
	bar := t.WindowRect()
	areas := append([]window.TitleBarArea(nil), t.areas...)
	for _, l := range r.layers {
		if l.passive || l.win != nil {
			continue
		}
		lr := l.Widget.WidgetBase().WindowRect()
		if lr.X >= bar.X+bar.W || bar.X >= lr.X+lr.W || lr.Y >= bar.Y+bar.H || bar.Y >= lr.Y+lr.H {
			continue // not over the bar
		}
		areas = append(areas, window.TitleBarArea{
			Rect: gfx.Rect{X: lr.X * z, Y: lr.Y * z, W: lr.W * z, H: lr.H * z},
			Part: window.TitleBarClient,
		})
	}
	w.SetTitleBarAreas(areas...)
}

// stringsChanged names the window buttons from the Root's Strings.
func (t *TitleBar) stringsChanged() {
	s := stringsOf(t)
	t.minimize.Label, t.minimize.Tooltip = s.Minimize, s.Minimize
	t.close.Label, t.close.Tooltip = s.Close, s.Close
	t.syncMaximize()
}

// Paint fills the background and draws the divider.
func (t *TitleBar) Paint(p *Painter) {
	t.Flex.Paint(p)
	if t.Divider {
		r := t.Bounds()
		p.Fill(gfx.Rect{Y: r.H - 1, W: r.W, H: 1}, p.Theme.Border)
	}
}

// Access describes the bar to assistive technology as a toolbar.
func (t *TitleBar) Access(c *AccessContext) { c.Node.Role = a11y.RoleToolBar }

// maximizeIcon draws a square, or two overlapping ones while the window
// is maximized (the restore button).
func (t *TitleBar) maximizeIcon(p *Painter, r gfx.Rect, c gfx.Color) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	var path gfx.Path
	if w := t.window(); w != nil && w.State().Maximized {
		path.Rect(gfx.Rect{X: cx - 5, Y: cy - 3, W: 8, H: 8})
		path.MoveTo(cx-3, cy-3).LineTo(cx-3, cy-5).LineTo(cx+5, cy-5).LineTo(cx+5, cy+3).LineTo(cx+3, cy+3)
	} else {
		path.Rect(gfx.Rect{X: cx - 5, Y: cy - 5, W: 10, H: 10})
	}
	p.Canvas.Stroke(&path, gfx.StrokeStyle{Width: 1}, c)
}

// titleMinimizeIcon draws a short line.
func titleMinimizeIcon(p *Painter, r gfx.Rect, c gfx.Color) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	p.Canvas.FillRect(gfx.Rect{X: cx - 5, Y: cy, W: 10, H: 1}, c)
}
