package dock

import (
	"fmt"
	"math"
	"slices"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// Floating inside the window (FloatWindowsOrInside). Where the dock's
// host cannot open windows, a floating window of the model is shown as a
// floatFrame: a child of the Dock above the docked areas, with a title
// bar to move it, a close button, its floatBox (the groups and splits)
// and a corner to resize it. The order of model.floats is the order the
// frames are stacked in, the last on top, and Dock.Arrange keeps them
// inside the Dock.

// FloatRect is the place of a panel floating inside the window (see
// FloatWindowsOrInside), in logical pixels: X from the Dock's start
// side (its left, or its right in a right-to-left layout) and Y from its
// top. A Width or Height of zero means not placed yet. A Dock smaller
// than the place needs shows the panel inside itself, keeping the place
// for when there is room again. Experimental.
type FloatRect struct {
	X      float64 `toml:"x" json:"x"`
	Y      float64 `toml:"y" json:"y"`
	Width  float64 `toml:"width" json:"width"`
	Height float64 `toml:"height" json:"height"`
}

const (
	// insideW and insideH are the size of a floating panel inside the
	// window that nothing else gives one.
	insideW, insideH = 320, 240
	// insideMinW and insideMinH are the smallest the user can make it,
	// while the Dock has that much room.
	insideMinW, insideMinH = 160, 96
	// insideStep is how far an arrow key moves or resizes it, and
	// insideBigStep with Shift; insideSizeStep is a menu command's.
	insideStep, insideBigStep, insideSizeStep = 10, 50, 40
	// insideCorner is the side of the square that resizes it.
	insideCorner = 16
	// insideCascade is how far each new one is put from the one before,
	// when it has no place of its own.
	insideCascade = 24
)

// cleanRect returns a place from a Layout with what is out of range
// dropped.
func cleanRect(r FloatRect) FloatRect {
	ok := func(v float64) bool { return v >= 0 && v <= maxSize } // false for NaN
	if !ok(r.Width) || !ok(r.Height) || r.Width == 0 || r.Height == 0 {
		return FloatRect{} // not placed
	}
	if !ok(r.X) || !ok(r.Y) {
		r.X, r.Y = 0, 0
	}
	return r
}

// clampRect returns r moved and sized to lie inside an area of w by h.
func clampRect(r FloatRect, w, h float64) FloatRect {
	r.Width = max(min(r.Width, w), min(insideMinW, w))
	r.Height = max(min(r.Height, h), min(insideMinH, h))
	r.X = max(0, min(r.X, w-r.Width))
	r.Y = max(0, min(r.Y, h-r.Height))
	return r
}

// frameArea returns the room of the floating panels, which is the dock
// without its auto-hide strips, in the coordinates of a FloatRect.
func (d *Dock) frameArea() FloatRect {
	b, c := d.Bounds(), d.contentRect()
	if d.Direction() == widget.DirRTL {
		c.X = b.W - c.X - c.W
	}
	return FloatRect{X: c.X, Y: c.Y, Width: c.W, Height: c.H}
}

// clampFrame returns r moved and sized to lie inside frameArea.
func (d *Dock) clampFrame(r FloatRect) FloatRect {
	a := d.frameArea()
	r.X, r.Y = r.X-a.X, r.Y-a.Y
	r = clampRect(r, a.Width, a.Height)
	r.X, r.Y = r.X+a.X, r.Y+a.Y
	return r
}

// insideHost reports whether floating panels are shown inside the window
// of the Dock's Root r.
func (d *Dock) insideHost(r *widget.Root) bool {
	return d.opt.Floating == FloatWindowsOrInside && r != nil && r.Window() == nil
}

// openInside shows each floating window of the model as a frame in the
// Dock.
func (d *Dock) openInside() {
	d.retry = 0
	for i, f := range d.m.floats {
		fv := d.floats[f]
		if fv == nil {
			continue
		}
		if fv.root != nil { // it was a window on another host
			fv.close()
		}
		if f.inside.Width == 0 {
			f.inside = d.defaultInside(f, i)
		}
		if fv.frame == nil {
			fv.frame = newFloatFrame(d, fv)
		}
	}
	d.setChildren()
}

// defaultInside returns the place of floating window f, the i-th, when
// nothing gave it one: its window's size where a Layout from another host
// has one, stepped in from the start corner.
func (d *Dock) defaultInside(f *floatWin, i int) FloatRect {
	at := float64(insideCascade * (i%8 + 1))
	r := FloatRect{X: at, Y: at, Width: insideW, Height: insideH}
	if f.win.Width > 0 && f.win.Height > 0 {
		z := 1.0 // a window's size includes the UI scale, a place does not
		if root := d.Root(); root != nil {
			z = root.UIScale()
		}
		r.Width, r.Height = float64(f.win.Width)/z, float64(f.win.Height)/z
	}
	return r
}

// newInside returns the place of a new floating panel inside the window
// for panels ids, now in group g: where one panel floated last, else
// over g's place, stepped in from it.
func (d *Dock) newInside(ids []string, g *node) FloatRect {
	if len(ids) == 1 {
		if r, ok := d.lastInside[ids[0]]; ok {
			return r
		}
	}
	gv := d.shownView(ids, g)
	if gv == nil || gv.WidgetBase().Root() == nil || gv.WidgetBase().Root() != d.Root() {
		return FloatRect{}
	}
	b, r := d.Bounds(), rectIn(gv, d)
	if r.Empty() || b.Empty() {
		return FloatRect{}
	}
	x := r.X
	if d.Direction() == widget.DirRTL {
		x = b.W - r.X - r.W
	}
	return d.clampFrame(FloatRect{
		X: x + floatOffset, Y: r.Y + floatOffset,
		Width: min(r.W, b.W*0.6), Height: min(r.H, b.H*0.6),
	})
}

// shownInside returns where floating window f is shown: its place, inside
// the Dock and clear of the auto-hide strips.
func (d *Dock) shownInside(f *floatWin) FloatRect {
	if d.Bounds().Empty() {
		return f.inside
	}
	return d.clampFrame(f.inside)
}

// frameRect returns the frame's rectangle in the Dock.
func (d *Dock) frameRect(f *floatWin) gfx.Rect {
	p := d.shownInside(f)
	x := p.X
	if d.Direction() == widget.DirRTL {
		x = d.Bounds().W - p.X - p.Width
	}
	return gfx.Rect{X: x, Y: p.Y, W: p.Width, H: p.Height}
}

// frameAt returns the topmost floating frame at pos (the Dock's
// coordinates), or nil.
func (d *Dock) frameAt(pos gfx.Point) *floatFrame {
	for _, k := range slices.Backward(d.Children()) {
		if fr, ok := k.(*floatFrame); ok && contains(rectIn(fr, d), pos) {
			return fr
		}
	}
	return nil
}

// frameOf returns the floating frame that holds w, or nil.
func (d *Dock) frameOf(w widget.Widget) *floatFrame {
	for ; w != nil; w = w.WidgetBase().Parent() {
		if fr, ok := w.(*floatFrame); ok && fr.d == d {
			return fr
		}
	}
	return nil
}

// covered reports whether a frame stacked above floating window f
// overlaps it.
func (d *Dock) covered(f *floatWin) bool {
	i := slices.Index(d.m.floats, f)
	if i < 0 {
		return false
	}
	a := d.frameRect(f)
	for _, above := range d.m.floats[i+1:] {
		if !a.Intersect(d.frameRect(above)).Empty() {
			return true
		}
	}
	return false
}

// raise puts floating window f on top of the others.
func (d *Dock) raise(f *floatWin) {
	i := slices.Index(d.m.floats, f)
	if i < 0 || i == len(d.m.floats)-1 || d.floats[f] == nil || d.floats[f].frame == nil {
		return
	}
	d.m.floats = append(slices.Delete(d.m.floats, i, i+1), f)
	d.setChildren()
	d.Invalidate()
}

// watchFocus raises a covered floating panel that the keyboard focus
// moved into. It is called as the Dock paints, which it does after every
// focus change within it.
func (d *Dock) watchFocus() {
	r := d.Root()
	if r == nil || r.Focus() == d.seenFocus {
		return
	}
	d.seenFocus = r.Focus()
	if fr := d.frameOf(d.seenFocus); fr != nil && d.covered(fr.fv.f) {
		f := fr.fv.f
		r.Post(func() { d.raise(f) })
	}
}

// tabFocus moves the focus as Tab does (or Shift+Tab, with back), but
// through the floating frames in the order they were made. The tree has
// them in stacking order, which changes when the focus raises one: going
// back from the lowest frame would then find the one just left before it,
// and never reach the docked panels. It leaves Tab to the Root where
// fewer than two frames are shown.
func (d *Dock) tabFocus(back bool) bool {
	r := d.Root()
	if r == nil || len(d.roots()) < 3 { // the docked tree and two frames
		return false
	}
	order := r.FocusOrder()
	var at []int // the places in order of the widgets in frames
	var in []widget.Widget
	seq := map[widget.Widget]int{}
	for i, w := range order {
		if fr := d.frameOf(w); fr != nil {
			at, in, seq[w] = append(at, i), append(in, w), fr.fv.f.seq
		}
	}
	slices.SortStableFunc(in, func(a, b widget.Widget) int { return seq[a] - seq[b] })
	for k, i := range at {
		order[i] = in[k]
	}
	i := slices.Index(order, r.Focus())
	if i < 0 {
		return false
	}
	if back {
		i += len(order) - 1
	} else {
		i++
	}
	r.SetFocus(order[i%len(order)])
	return true
}

// place moves and resizes floating window f, keeping it inside the Dock,
// and reports whether what is shown changed.
func (d *Dock) place(f *floatWin, p FloatRect) bool {
	if d.Bounds().Empty() {
		return false
	}
	p = d.clampFrame(p)
	if p == d.shownInside(f) {
		return false
	}
	f.inside = p
	d.Relayout()
	return true
}

// userPlace moves or resizes floating window f as a menu command asks,
// telling the app and announcing msg.
func (d *Dock) userPlace(f *floatWin, p FloatRect, msg string) {
	if !d.place(f, p) {
		return
	}
	d.changed()
	if r := d.Root(); r != nil {
		r.Announce(msg, a11y.Polite)
	}
}

// frameItems returns the menu commands that move and resize floating
// window f inside the window.
func (d *Dock) frameItems(f *floatWin) []*widget.MenuItem {
	fv := d.floats[f]
	if fv == nil || fv.frame == nil {
		return nil
	}
	name := ""
	if p := d.panels[f.title()]; p != nil {
		name = p.Title
	}
	rtl := d.Direction() == widget.DirRTL
	move := func(label, said string, left, top, centre bool) *widget.MenuItem {
		return &widget.MenuItem{Label: d.str(label), Action: func() {
			a, p := d.frameArea(), d.shownInside(f)
			if centre {
				p.X, p.Y = a.X+(a.Width-p.Width)/2, a.Y+(a.Height-p.Height)/2
			} else {
				p.X, p.Y = a.X, a.Y
				if left == rtl { // the end side
					p.X = a.X + a.Width - p.Width
				}
				if !top {
					p.Y = a.Y + a.Height - p.Height
				}
			}
			d.userPlace(f, p, fmt.Sprintf(d.str("%s moved to %s"), name, d.str(said)))
		}}
	}
	size := func(label string, dw, dh float64) *widget.MenuItem {
		return &widget.MenuItem{Label: d.str(label), Action: func() {
			p := d.shownInside(f)
			p.Width, p.Height = p.Width+dw, p.Height+dh
			d.userPlace(f, p, fmt.Sprintf(d.str("%s resized"), name))
		}}
	}
	return []*widget.MenuItem{
		{Label: d.str("Move Window"), Submenu: []*widget.MenuItem{
			move("Top Left", "the top left", true, true, false),
			move("Top Right", "the top right", false, true, false),
			move("Bottom Left", "the bottom left", true, false, false),
			move("Bottom Right", "the bottom right", false, false, false),
			move("Center", "the center", false, false, true),
		}},
		{Label: d.str("Resize Window"), Submenu: []*widget.MenuItem{
			size("Wider", insideSizeStep, 0),
			size("Narrower", -insideSizeStep, 0),
			size("Taller", 0, insideSizeStep),
			size("Shorter", 0, -insideSizeStep),
		}},
	}
}

// openFrameMenu shows the title bar's menu of floating window f.
func (d *Dock) openFrameMenu(f *floatWin, at gfx.Rect) {
	r := d.Root()
	if r == nil {
		return
	}
	r.PopupMenuAt(d.titleItems(f), at, window.PopupBelow, nil)
}

// titleItems returns the title bar's menu: dock all of the window's
// panels, move it, resize it, and close it.
func (d *Dock) titleItems(f *floatWin) []*widget.MenuItem {
	fv := d.floats[f]
	if fv == nil {
		return nil
	}
	items := []*widget.MenuItem{{Label: d.str("Dock"), Action: func() { d.dockAll(f) }}}
	items = append(items, d.frameItems(f)...)
	return append(items, widget.Sep(), &widget.MenuItem{Label: d.str("Close"), Action: func() { d.closeFloat(fv) }})
}

// dockAll docks every panel of floating window f.
func (d *Dock) dockAll(f *floatWin) {
	title := ""
	if p := d.panels[f.title()]; p != nil {
		title = p.Title
	}
	d.userMove(func() bool {
		done := false
		for _, id := range panelsIn(f.root) {
			done = d.redock(id) || done
		}
		return done
	}, fmt.Sprintf(d.str("%s docked"), title))
}

// floatFrame is a floating panel drawn inside the window.
type floatFrame struct {
	widget.Base
	d    *Dock
	fv   *floatView
	bar  *floatBar
	shut *widget.Button
	grip *floatSizer
}

func newFloatFrame(d *Dock, fv *floatView) *floatFrame {
	fr := &floatFrame{d: d, fv: fv}
	fr.bar = newFloatBar(fr)
	fr.shut = widget.NewButton("×", func() { d.closeFloat(fv) })
	fr.shut.Kind = widget.ButtonFlat
	fr.shut.SetLabel(d.str("Close window"))
	fr.grip = &floatSizer{fr: fr}
	fr.grip.SetFocusable(true)
	fr.SetClip(true)
	fr.setBox(fv.box)
	return fr
}

// setBox shows box, the window's content.
func (fr *floatFrame) setBox(box *floatBox) {
	fr.SetChildren(fr.bar, fr.shut, box, fr.grip)
}

// title returns the title of the panel that names the window.
func (fr *floatFrame) title() string {
	if p := fr.d.panels[fr.fv.f.title()]; p != nil {
		return p.Title
	}
	return ""
}

// retitle shows the window's title as it is now.
func (fr *floatFrame) retitle() {
	fr.bar.label.SetText(fr.title())
	fr.Invalidate()
	fr.grip.Invalidate() // its name has the title
}

// barHeight is the height of the title bar.
func (fr *floatFrame) barHeight() float64 {
	h := fr.shut.Measure(widget.Constraints{MaxW: math.Inf(1), MaxH: math.Inf(1)}).H
	return max(h, 28)
}

// Measure is the frame's place (widget.Widget).
func (fr *floatFrame) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: fr.fv.f.inside.Width, H: fr.fv.f.inside.Height})
}

// Arrange lays out the title bar, the content and the resizing corner,
// mirrored in a right-to-left layout (widget.Widget).
func (fr *floatFrame) Arrange() {
	b := fr.Bounds()
	h := fr.barHeight()
	sw := fr.shut.Measure(widget.Constraints{MaxW: b.W, MaxH: h}).W
	bar := gfx.Rect{X: 1, Y: 1, W: max(0, b.W-2-sw), H: h}
	shut := gfx.Rect{X: 1 + bar.W, Y: 1, W: sw, H: h}
	grip := gfx.Rect{X: b.W - insideCorner - 1, Y: b.H - insideCorner - 1, W: insideCorner, H: insideCorner}
	if fr.Direction() == widget.DirRTL {
		bar.X, shut.X, grip.X = 1+sw, 1, 1
	}
	fr.bar.SetRect(bar)
	fr.shut.SetRect(shut)
	fr.grip.SetRect(grip)
	fr.fv.box.SetRect(gfx.Rect{X: 1, Y: 1 + h, W: max(0, b.W-2), H: max(0, b.H-2-h)})
}

// Overflows: the frame draws a shadow around itself (widget.Overflower).
func (fr *floatFrame) Overflows() bool { return true }

// Paint draws the frame: a shadow, its background and its border
// (widget.Widget).
func (fr *floatFrame) Paint(p *widget.Painter) {
	t := p.Theme
	r := fr.Bounds()
	p.Save()
	p.Shadow(r, t.Radius, 14, t.Shadow)
	p.Fill(r, t.Surface)
	p.Restore()
}

// PaintOver draws the border over the content (widget.OverPainter).
func (fr *floatFrame) PaintOver(p *widget.Painter) {
	p.StrokeRound(fr.Bounds(), 0, 1, p.Theme.BorderStrong)
}

// Event raises the frame on a press that nothing in it used. The other
// buttons' presses go on, so that context menus open (widget.Widget).
func (fr *floatFrame) Event(e widget.Event) bool {
	if pe, ok := e.(*widget.PointerEvent); ok && pe.Kind == widget.PointerDown {
		fr.d.raise(fr.fv.f)
		return pe.Button == window.ButtonLeft
	}
	return false
}

// Access describes the frame as a group named after its panel
// (widget.Accessible).
func (fr *floatFrame) Access(c *widget.AccessContext) {
	c.Node.Role = a11y.RoleGroup
	c.Node.Name = fmt.Sprintf(fr.d.str("%s (floating)"), fr.title())
}

// floatBar is a floating panel's title bar: dragged, or given arrow keys,
// it moves the panel.
type floatBar struct {
	widget.Base
	fr    *floatFrame
	label *widget.Label
	down  bool
	moved bool
	press gfx.Point // the pointer at the press, in window coordinates
	from  FloatRect // the place then
}

func newFloatBar(fr *floatFrame) *floatBar {
	b := &floatBar{fr: fr, label: widget.NewLabel(fr.title())}
	b.SetFocusable(true)
	b.SetClip(true)
	b.Add(b.label)
	return b
}

// Measure is as wide as it is given (widget.Widget).
func (b *floatBar) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: c.MaxW, H: b.fr.barHeight()})
}

// Arrange centers the title in the bar's height (widget.Widget).
func (b *floatBar) Arrange() {
	r := b.Bounds()
	const pad = 8
	s := b.label.Measure(widget.Constraints{MaxW: max(0, r.W-2*pad), MaxH: r.H})
	w := min(s.W, max(0, r.W-2*pad))
	x := float64(pad)
	if b.Direction() == widget.DirRTL {
		x = r.W - pad - w
	}
	b.label.SetRect(gfx.Rect{X: x, Y: max(0, (r.H-s.H)/2), W: w, H: s.H})
}

// Paint draws the bar's background, a line under it and the focus ring
// (widget.Widget).
func (b *floatBar) Paint(p *widget.Painter) {
	t := p.Theme
	r := b.Bounds()
	p.Fill(r, t.Control)
	p.Fill(gfx.Rect{Y: r.H - 1, W: r.W, H: 1}, t.Border)
	if b.Focused() && b.Root().WindowFocused() {
		p.FocusRing(r.Inset(2), t.Radius)
	}
}

// Cursor shows that the bar moves the panel (widget.Cursorer).
func (b *floatBar) Cursor() window.Cursor { return window.CursorMove }

// Event moves the panel (widget.Widget).
func (b *floatBar) Event(e widget.Event) bool {
	d, f := b.fr.d, b.fr.fv.f
	switch e := e.(type) {
	case *widget.PointerEvent:
		at := b.WindowRect()
		pos := gfx.Point{X: at.X + e.Pos.X, Y: at.Y + e.Pos.Y}
		switch e.Kind {
		case widget.PointerDown:
			d.raise(f)
			switch e.Button {
			case window.ButtonLeft:
				b.down, b.moved, b.press, b.from = true, false, pos, d.shownInside(f)
			case window.ButtonRight:
				d.openFrameMenu(f, gfx.Rect{X: pos.X, Y: pos.Y})
			}
			return true
		case widget.PointerMove:
			if !b.down {
				return false
			}
			p := b.from
			dx := pos.X - b.press.X
			if d.Direction() == widget.DirRTL {
				dx = -dx
			}
			p.X, p.Y = p.X+dx, p.Y+pos.Y-b.press.Y
			if d.place(f, p) {
				b.moved = true
			}
			return true
		case widget.PointerUp, widget.PointerCancel:
			if b.down && b.moved {
				d.changed()
			}
			b.down = false
			return true
		}
	case *widget.KeyEvent:
		if !e.Pressed {
			return false
		}
		mods := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		if (e.Key == window.KeyEnter || e.Key == window.KeySpace || e.Key == window.KeyMenu) && mods == 0 ||
			e.Key == window.KeyF10 && mods == window.ModShift {
			d.openFrameMenu(f, b.WindowRect())
			return true
		}
		dx, dy, ok := arrowStep(e.Key, mods)
		if !ok {
			return false
		}
		if d.Direction() == widget.DirRTL {
			dx = -dx
		}
		p := d.shownInside(f)
		p.X, p.Y = p.X+dx, p.Y+dy
		if d.place(f, p) {
			d.changed()
		}
		return true
	case *widget.FocusEvent:
		b.Invalidate()
	}
	return false
}

// Access describes the bar as a button that opens the window's menu
// (widget.Accessible).
func (b *floatBar) Access(c *widget.AccessContext) {
	c.Node.Role = a11y.RoleButton
	c.Node.Name = fmt.Sprintf(b.fr.d.str("Move %s"), b.fr.title())
	c.Node.Actions = []a11y.Action{a11y.Click}
}

// AccessRequest opens the window's menu (widget.AccessActor).
func (b *floatBar) AccessRequest(key int, r a11y.Request) bool {
	if key != -1 || r.Kind != a11y.DoAction || r.Action != a11y.Click {
		return false
	}
	b.fr.d.openFrameMenu(b.fr.fv.f, b.WindowRect())
	return true
}

// arrowStep returns how far an arrow key with mods goes, on screen.
func arrowStep(k window.Key, mods window.Mods) (dx, dy float64, ok bool) {
	step := float64(insideStep)
	switch mods {
	case 0:
	case window.ModShift:
		step = insideBigStep
	default:
		return 0, 0, false
	}
	switch k {
	case window.KeyLeft:
		return -step, 0, true
	case window.KeyRight:
		return step, 0, true
	case window.KeyUp:
		return 0, -step, true
	case window.KeyDown:
		return 0, step, true
	}
	return 0, 0, false
}

// floatSizer is the corner that resizes a floating panel.
type floatSizer struct {
	widget.Base
	fr    *floatFrame
	down  bool
	moved bool
	press gfx.Point
	from  FloatRect
}

// Measure is the corner's size (widget.Widget).
func (s *floatSizer) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: insideCorner, H: insideCorner})
}

// Arrange has nothing to place (widget.Widget).
func (s *floatSizer) Arrange() {}

// Paint draws three dots along the corner, and the focus ring
// (widget.Widget).
func (s *floatSizer) Paint(p *widget.Painter) {
	t := p.Theme
	b := s.Bounds()
	rtl := s.Direction() == widget.DirRTL
	for _, at := range [...][2]float64{{4, 12}, {8, 8}, {12, 4}, {8, 12}, {12, 8}, {12, 12}} {
		x := at[0]
		if rtl {
			x = b.W - x
		}
		p.FillCircle(x, at[1], 1.2, t.TextMuted)
	}
	if s.Focused() && s.Root().WindowFocused() {
		p.FocusRing(b, t.Radius)
	}
}

// Cursor shows the resize arrows (widget.Cursorer).
func (s *floatSizer) Cursor() window.Cursor {
	if s.Direction() == widget.DirRTL {
		return window.CursorResizeNESW
	}
	return window.CursorResizeNWSE
}

// resize makes the panel dw wider and dh taller than from, towards the
// end side and the bottom, and reports whether it changed.
func (s *floatSizer) resize(from FloatRect, dw, dh float64) bool {
	d := s.fr.d
	a := d.frameArea()
	from.Width = max(insideMinW, min(from.Width+dw, a.X+a.Width-from.X))
	from.Height = max(insideMinH, min(from.Height+dh, a.Y+a.Height-from.Y))
	return d.place(s.fr.fv.f, from)
}

// Event resizes the panel (widget.Widget).
func (s *floatSizer) Event(e widget.Event) bool {
	d, f := s.fr.d, s.fr.fv.f
	sign := 1.0
	if d.Direction() == widget.DirRTL {
		sign = -1
	}
	switch e := e.(type) {
	case *widget.PointerEvent:
		at := s.WindowRect()
		pos := gfx.Point{X: at.X + e.Pos.X, Y: at.Y + e.Pos.Y}
		switch e.Kind {
		case widget.PointerDown:
			d.raise(f)
			if e.Button == window.ButtonLeft {
				s.down, s.moved, s.press, s.from = true, false, pos, d.shownInside(f)
			}
			return true
		case widget.PointerMove:
			if !s.down {
				return false
			}
			if s.resize(s.from, sign*(pos.X-s.press.X), pos.Y-s.press.Y) {
				s.moved = true
			}
			return true
		case widget.PointerUp, widget.PointerCancel:
			if s.down && s.moved {
				d.changed()
			}
			s.down = false
			return true
		}
	case *widget.KeyEvent:
		if !e.Pressed {
			return false
		}
		dx, dy, ok := arrowStep(e.Key, e.Mods&^(window.ModCapsLock|window.ModNumLock))
		if !ok {
			return false
		}
		if s.resize(d.shownInside(f), sign*dx, dy) {
			d.changed()
		}
		return true
	case *widget.FocusEvent:
		s.Invalidate()
	}
	return false
}

// Access describes the corner as a button that resizes the panel with
// the arrow keys (widget.Accessible).
func (s *floatSizer) Access(c *widget.AccessContext) {
	c.Node.Role = a11y.RoleButton
	c.Node.Name = fmt.Sprintf(s.fr.d.str("Resize %s"), s.fr.title())
}
