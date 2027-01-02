package widget

import (
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Widget is a node of the tree. Embed Base to get the tree links and
// default methods, and override the ones the widget needs.
type Widget interface {
	// WidgetBase returns the embedded Base.
	WidgetBase() *Base
	// Measure returns the size the widget wants within c. It must not
	// change the widget's rectangle; containers measure children and
	// keep the answers for Arrange.
	Measure(c Constraints) Size
	// Arrange positions the children inside the widget's size (set by
	// the parent just before) with SetRect. The tree then arranges each
	// child in turn.
	Arrange()
	// Paint draws the widget in its own coordinates. Children are
	// painted after it, on top.
	Paint(p *Painter)
	// Event handles input and reports whether it was consumed. Pointer
	// and key events not consumed go to the parent.
	Event(e Event) bool
}

// Align positions a child along an axis.
type Align uint8

const (
	AlignAuto    Align = iota // the container's default (Stretch for Flex cross axes)
	AlignStart                // top, or left (right in a right-to-left subtree)
	AlignCenter               // centered
	AlignEnd                  // bottom, or right (left in a right-to-left subtree)
	AlignStretch              // fill the available space
)

// Base is embedded by every widget. Its exported fields are layout hints
// read by containers; set them before the widget is shown, or call
// Relayout after changing them.
type Base struct {
	// Grow is the share of a Flex container's free space this widget
	// takes along the main axis; 0 keeps its measured size.
	Grow float64
	// Shrink lets a Flex container make the widget smaller than its
	// measured size when space runs out (by Shrink share; 0 never).
	Shrink float64
	// AlignSelf overrides the container's cross-axis alignment.
	AlignSelf Align
	// MinW, MinH, MaxW and MaxH bound the measured size. Zero Max
	// values mean unbounded.
	MinW, MinH, MaxW, MaxH float64
	// Margin is space kept around the widget by its container. In a
	// right-to-left container (Flex, Grid, Stack, Padding or Base's
	// default Arrange) Left is the start side, so it is kept on the
	// right; see SetDirection.
	Margin Insets
	// Tooltip is shown after the pointer rests over the widget.
	Tooltip string
	// Label names the widget for accessibility when its content does
	// not (an icon button, say).
	Label string
	// ContextMenu, if set, returns the items of a menu shown on a right
	// click that the widget (or a descendant) did not handle, and on the
	// Menu key or Shift+F10 while it (or a descendant) has the focus and
	// no widget took the key.
	ContextMenu func() []*MenuItem

	self   Widget
	parent Widget
	owner  Widget // a layer's opener, whose theme it inherits
	root   *Root

	// theme override: themeFn derives the widget's theme from the one it
	// would inherit; themeIn and themeOut cache the last derivation.
	themeFn           func(*Theme) *Theme
	themeIn, themeOut *Theme
	// textZoom, if not 0, is how many times as large the text of the
	// theme is, after themeFn: a DocView's zoom.
	textZoom float64
	children []Widget
	rect     gfx.Rect // in the parent's coordinates

	hidden, disabled bool
	focusable        bool
	clip             bool
	hovered, pressed bool
	focused          bool

	dir Direction // DirInherit: the parent's

	// fade and shift are a transition's (anim.go): the widget and its
	// subtree are painted at opacity 1-fade (nothing at 1), moved by
	// shift. Hit testing does not see them.
	fade  float64
	shift gfx.Point

	aid uint32 // accessibility id, from the root
	// accItem is the DocView list item whose node may speak for this
	// widget, its marker or its first paragraph (docItem.merged).
	accItem *docItem
	// formLabel is the text Form put beside the widget, which names it
	// when Label does not.
	formLabel string
	// formDesc is the text a SettingsRow put under the widget's label,
	// which describes it when nothing else does, or a Form's Help under
	// it (formHelp), which describes it whatever else does.
	formDesc string
	formHelp bool
	// acc is what the last accessibility build made for the widget;
	// accDirty says the widget or a descendant changed since.
	acc      *accCache
	accDirty bool
	// accBusy and accInvalid are the a11y.Busy and a11y.Invalid states
	// set by SetAccessBusy and SetAccessInvalid.
	accBusy, accInvalid bool

	// release, if set, is called as releaseFonts is, for a widget of
	// another package (fonthook).
	release func()

	// parked, onPark and moving are package treehook's (treehook.go):
	// where a widget out of the tree is held, what to tell of that, and
	// whether it is being moved within the tree.
	parked *parkState
	onPark func()
	moving bool
	// outlives keeps a popover showing this widget open when the widget
	// it belongs to is gone (treehook.Outlive).
	outlives bool
	// hidByLeave says that the widget was hidden as the pointer or the
	// focus moved, such as a button that shows while its row is hovered:
	// its menu stays open (Root.closeOrphans).
	hidByLeave bool

	// measure cache
	mcOK bool
	mcC  Constraints
	mcS  Size
}

// WidgetBase returns b; embedding types inherit it to satisfy Widget.
func (b *Base) WidgetBase() *Base { return b }

// Self returns the widget that embeds b, once it is in a tree.
func (b *Base) Self() Widget { return b.self }

// Parent returns the parent widget, or nil.
func (b *Base) Parent() Widget { return b.parent }

// SetLabel sets Label, the widget's accessible name. It reaches the
// field on widgets that have a field of the same name of their own.
func (b *Base) SetLabel(s string) {
	if s != b.Label {
		b.Label = s
		b.accessChanged()
	}
}

// Root returns the Root the widget is attached to, or nil.
func (b *Base) Root() *Root { return b.root }

// keyLost reports whether the key release the widget is handling is not
// the user's: the window lost the keyboard with the key down. It ends the
// press, but is no click.
func (b *Base) keyLost() bool { return b.root != nil && b.root.keyLost }

// Theme returns the theme the widget paints with: its own (SetTheme,
// SetThemeFunc), else its parent's, else the Root's. A layer opened for
// a widget (a menu, a popover) inherits that widget's theme. It is nil
// while the widget is detached.
func (b *Base) Theme() *Theme {
	if b.root == nil {
		return nil
	}
	in := b.inheritedTheme()
	if b.themeFn == nil && b.textZoom == 0 || in == nil {
		return in
	}
	if in != b.themeIn || b.themeOut == nil {
		out := in
		if b.themeFn != nil {
			if t := b.themeFn(in); t != nil {
				out = t
			}
		}
		if b.textZoom != 0 {
			out = out.zoomed(b.textZoom)
		}
		b.themeIn, b.themeOut = in, out
	}
	return b.themeOut
}

// inheritedTheme is the theme the widget would have without one of its
// own. The widget is attached.
func (b *Base) inheritedTheme() *Theme {
	switch {
	case b.parent != nil:
		return b.parent.WidgetBase().Theme()
	case b.owner != nil && b.owner.WidgetBase().root == b.root:
		return b.owner.WidgetBase().Theme()
	}
	return b.root.theme
}

// SetTheme gives the widget and its descendants their own theme, such as
// a copy of the Root's with other colours or fonts. nil goes back to the
// inherited theme. A fixed theme does not follow the Root's theme
// changes (light and dark, accent); use SetThemeFunc for a theme derived
// from the inherited one.
func (b *Base) SetTheme(t *Theme) {
	if t == nil {
		b.SetThemeFunc(nil)
		return
	}
	b.SetThemeFunc(func(*Theme) *Theme { return t })
}

// SetThemeFunc makes the widget's theme a function of the theme it
// inherits, so that an override follows the Root's light and dark
// switches:
//
//	danger.SetThemeFunc(func(t *widget.Theme) *widget.Theme {
//		return t.WithAccent(t.Danger)
//	})
//
// f runs again only when the inherited theme changes, or once the widget
// has left its tree and joined one again; it must not modify its
// argument. nil removes the override.
func (b *Base) SetThemeFunc(f func(inherited *Theme) *Theme) {
	b.themeFn = f
	b.retheme()
}

// retheme derives the widget's own theme again.
func (b *Base) retheme() {
	b.themeIn, b.themeOut = nil, nil
	if b.self != nil {
		themeChanged(b.self)
	}
	b.Relayout()
}

// ThemeChanger is implemented by widgets that cache things derived from
// their theme or locale, such as text layouts. ThemeChanged is called
// when the theme the widget sees may have changed: when it is attached
// to a Root, on Root.SetTheme, Root.SetLocale and Root.SetDirection, on
// SetTheme, SetThemeFunc or SetDirection on it or an ancestor, and on
// SetDirection on the Owner of its layer (or an ancestor of the Owner).
// The widget's measured size is discarded at the same time.
type ThemeChanger interface {
	// ThemeChanged drops what the widget cached. It must not assume that
	// anything did change.
	ThemeChanged()
}

// themeChanged tells w's subtree that its theme may have changed.
func themeChanged(w Widget) {
	Walk(w, func(w Widget) bool {
		b := w.WidgetBase()
		b.mcOK = false
		b.accDirty = true
		// A derived theme holds the fonts of the one it was made from,
		// and this widget may not ask for its theme again for a while
		// (releaseFonts).
		if b.themeIn != nil && b.root != nil && b.themeIn != b.inheritedTheme() {
			b.themeIn, b.themeOut = nil, nil
		}
		releaseFonts(w)
		if t, ok := w.(ThemeChanger); ok {
			t.ThemeChanged()
		}
		return true
	})
}

// Children returns the children in paint order (last on top). Do not
// modify the slice; use SetChildren, Add or Remove.
func (b *Base) Children() []Widget { return b.children }

// Rect returns the widget's rectangle in its parent's coordinates.
func (b *Base) Rect() gfx.Rect { return b.rect }

// Size returns the widget's size in logical pixels.
func (b *Base) Size() Size { return Size{b.rect.W, b.rect.H} }

// Bounds returns the widget's rectangle in its own coordinates.
func (b *Base) Bounds() gfx.Rect { return gfx.Rect{W: b.rect.W, H: b.rect.H} }

// SetRect places the widget. Containers call it from Arrange.
func (b *Base) SetRect(r gfx.Rect) {
	if r != b.rect {
		b.invalidateTree() // the old area
		b.rect = r
		b.invalidateTree() // the new one
	}
}

// SetChildren replaces the children with ws, in that order. Children
// that are in ws already stay attached and keep their state; the others
// are detached from the tree. A widget in ws that has another parent is
// removed from it first, so a widget never has two parents. It
// relayouts.
func (b *Base) SetChildren(ws ...Widget) {
	r := b.root
	r.hold()
	defer r.release()
	defer releaseRoots(holdOtherRoots(r, ws))
	var keep map[Widget]bool
	if len(ws) > 16 && len(b.children) > 16 {
		keep = make(map[Widget]bool, len(ws))
		for _, w := range ws {
			keep[w] = true
		}
	}
	for _, c := range b.children {
		if keep != nil && !keep[c] || keep == nil && !containsWidget(ws, c) {
			b.detachChild(c)
		}
	}
	b.children = append(b.children[:0:0], ws...)
	for _, c := range ws {
		b.attachChild(c)
	}
	b.Relayout()
}

// holdOtherRoots holds the Roots other than r that widgets of ws are in
// now. A widget moved from another window's tree leaves it when it is
// attached here; if its field was composing, the commit (and OnChange)
// is queued on its old Root and would be delivered when the old
// parent's Remove returns, in the middle of this Add, with the widget
// in our children but without a parent or Root. Holding the old Root
// until the Add, Insert or SetChildren has finished delivers it after
// (#62 review 6157 N1). releaseRoots releases them.
func holdOtherRoots(r *Root, ws []Widget) []*Root {
	var held []*Root
	// A panic below (a nil widget) must not leak the holds taken so far.
	ok := false
	defer func() {
		if !ok {
			releaseRoots(held)
		}
	}()
	for _, c := range ws {
		if o := c.WidgetBase().root; o != nil && o != r && !slices.Contains(held, o) {
			o.hold()
			held = append(held, o)
		}
	}
	ok = true
	return held
}

// releaseRoots releases each Root of rs, in reverse order, even if the
// delivery of an earlier one panics.
func releaseRoots(rs []*Root) {
	for _, o := range rs {
		defer o.release()
	}
}

func containsWidget(ws []Widget, w Widget) bool {
	for _, x := range ws {
		if x == w {
			return true
		}
	}
	return false
}

// Add appends ws as the last children and relayouts. A widget that has
// another parent is removed from it first.
func (b *Base) Add(ws ...Widget) {
	r := b.root
	r.hold()
	defer r.release()
	defer releaseRoots(holdOtherRoots(r, ws))
	for _, c := range ws {
		b.children = append(b.children, c)
		b.attachChild(c)
	}
	b.Relayout()
}

// Insert puts w among the children at index i; an i outside
// [0, len(Children())] is moved to the nearest end. A widget that has
// another parent is removed from it first.
func (b *Base) Insert(i int, w Widget) {
	r := b.root
	r.hold()
	defer r.release()
	defer releaseRoots(holdOtherRoots(r, []Widget{w}))
	i = max(0, min(i, len(b.children)))
	b.children = append(b.children, nil)
	copy(b.children[i+1:], b.children[i:])
	b.children[i] = w
	b.attachChild(w)
	b.Relayout()
}

// Remove detaches w if it is a child, then relayouts. It does nothing
// otherwise.
func (b *Base) Remove(w Widget) {
	for i, c := range b.children {
		if c == w {
			r := b.root
			r.hold()
			defer r.release()
			b.Invalidate()
			b.children = append(b.children[:i], b.children[i+1:]...)
			b.detachChild(c)
			b.Relayout()
			return
		}
	}
}

func (b *Base) attachChild(c Widget) {
	cb := c.WidgetBase()
	if cb.parent != nil && cb.parent == b.self && cb.root == b.root && cb.self == c {
		return // kept by SetChildren: already in place
	}
	if cb.parent != nil && cb.parent != b.self {
		cb.parent.WidgetBase().Remove(c)
	}
	cb.self = c
	if b.self != nil {
		cb.parent = b.self
	}
	cb.parked = nil // it is part of this widget now
	if b.root != nil {
		attach(c, b.root)
	} else if workRoot(b) != nil {
		tellParked(c)
	}
}

func (b *Base) detachChild(c Widget) {
	cb := c.WidgetBase()
	parked := b.root == nil && workRoot(b) != nil
	if b.root != nil {
		cb.invalidateTree() // it may have drawn outside b
		if !cb.moving {
			detach(c, b.root)
		}
	}
	cb.parent = nil
	if parked {
		tellParked(c)
	}
}

// Attacher is implemented by widgets that act when they join a Root's
// tree: start an animation, take the focus. Attached runs after the
// widget's descendants are attached, so Root and Theme work in it. Drop
// theme-derived caches in ThemeChanged instead.
type Attacher interface {
	// Attached is called each time the widget has joined a Root's tree.
	Attached()
}

// attach links w's subtree to r, fixing self and parent pointers made
// before the tree had a root.
func attach(w Widget, r *Root) {
	b := w.WidgetBase()
	b.parked = nil
	if b.moving && b.root != nil {
		if b.root == r {
			return // moved within the tree: it never left
		}
		dropMoved(w, b.root)
	}
	b.self = w
	b.root = r
	b.mcOK = false
	if t, ok := w.(ThemeChanger); ok {
		t.ThemeChanged()
	}
	for _, c := range b.children {
		c.WidgetBase().parent = w
		attach(c, r)
	}
	if a, ok := w.(Attacher); ok {
		a.Attached()
	}
	if h, ok := w.(attachHooker); ok {
		h.attachHook()
	}
	if c, ok := w.(stringsChanger); ok {
		c.stringsChanged()
	}
}

// attachHooker is Attacher for exported widgets that act on joining a
// tree only when the package set them up so (RichText in a DocView),
// without an exported Attached method.
type attachHooker interface {
	attachHook()
}

func detach(w Widget, r *Root) {
	b := w.WidgetBase()
	for _, c := range b.children {
		detach(c, r)
	}
	r.forget(w)
	r.accessDetach(w)
	b.root = nil
	b.hovered, b.pressed, b.focused = false, false, false
	// A theme change does not reach a widget out of the tree, so it lets
	// go of the theme's fonts now, but for a long text's (keepText).
	b.themeIn, b.themeOut = nil, nil
	if !r.keepText(w) {
		releaseFonts(w)
	}
	if h, ok := w.(detachHooker); ok {
		h.detachHook()
	}
	if d, ok := w.(Detacher); ok {
		d.Detached()
	}
}

// Detacher is implemented by widgets that act when they leave a Root's
// tree: close windows they opened for it, stop work. Detached runs
// after the widget's descendants are detached; Root is nil in it. A
// widget moved within its tree leaves it and joins it again, so
// Detached is followed by Attacher's Attached.
type Detacher interface {
	// Detached is called each time the widget has left a Root's tree.
	Detached()
}

// detachHooker is implemented by widgets that act when they leave a
// Root's tree (AsyncImage cancels its load). detachHook runs after the
// widget's descendants are detached.
type detachHooker interface {
	detachHook()
}

// Hidden reports whether the widget is hidden.
func (b *Base) Hidden() bool { return b.hidden }

// SetHidden hides or shows the widget. Hidden widgets take no space in
// containers and get no input. Hiding the focused widget, or one around
// it, moves the focus to the nearest ancestor that can take it, or
// clears it; a pointer press held on it is cancelled (PointerCancel).
func (b *Base) SetHidden(h bool) {
	if h && b.hidden && b.hidByLeave && !b.root.isLeaving() {
		b.hidByLeave = false // now for good
		b.Relayout()
	}
	if b.hidden != h {
		b.hidden = h
		b.hidByLeave = h && b.root.isLeaving()
		b.invalidateTree()
		b.Relayout()
		if h && b.root != nil {
			b.root.hiddenChanged(b.self)
		}
	}
}

// Disabled reports whether the widget or an ancestor is disabled.
func (b *Base) Disabled() bool {
	for w := b; w != nil; {
		if w.disabled {
			return true
		}
		if w.parent == nil {
			break
		}
		w = w.parent.WidgetBase()
	}
	return false
}

// SetDisabled enables or disables the widget and its subtree. Disabled
// widgets draw muted and take no input. Disabling the focused widget,
// or one around it, moves the focus to the nearest enabled, visible,
// focusable ancestor, or clears it; a pointer press held on it is
// cancelled (PointerCancel), as with SetHidden. Enabling a widget again
// does not give it the focus back.
func (b *Base) SetDisabled(d bool) {
	if b.disabled != d {
		b.disabled = d
		b.Invalidate()
		if d && b.root != nil {
			b.root.hiddenChanged(b.self)
		}
	}
}

// SetFocusable makes the widget take keyboard focus on click and Tab.
func (b *Base) SetFocusable(f bool) { b.focusable = f }

// Focusable reports whether the widget can take focus now.
func (b *Base) Focusable() bool { return b.focusable && !b.hidden && !b.Disabled() }

// Focused reports whether the widget has keyboard focus.
func (b *Base) Focused() bool { return b.focused }

// Hovered reports whether the pointer is over the widget (or one of its
// children). A widget that paints differently when hovered implements
// HoverPainter, or calls Invalidate on PointerEnter and PointerLeave.
func (b *Base) Hovered() bool { return b.hovered }

// HoverPainter is implemented by widgets whose appearance depends on
// Hovered. The root repaints them when the pointer enters or leaves
// them; other widgets keep their pixels, so a container under the
// pointer does not cost a full repaint.
type HoverPainter interface {
	// PaintsHover reports whether hovering changes the widget's look now.
	PaintsHover() bool
}

// Pressed reports whether a pointer button went down on the widget and
// is still held.
func (b *Base) Pressed() bool { return b.pressed }

// Focus asks the root to give the widget keyboard focus.
func (b *Base) Focus() {
	if b.root != nil && b.self != nil {
		b.root.SetFocus(b.self)
	}
}

// SetClip makes the widget clip its children to its bounds.
func (b *Base) SetClip(c bool) {
	if c == b.clip {
		return
	}
	b.clip = c
	b.Invalidate()
	if b.root != nil {
		b.root.Invalidate() // the children may reach far out
	}
}

// Invalidate asks for the widget to be repainted. It also marks the
// widget's accessibility description as changed: a widget whose
// accessible name or state changes without a visible change (Label or
// Tooltip set after it is shown) calls it too.
func (b *Base) Invalidate() { b.invalidate(b.Bounds(), inkReach) }

// invalidatePart is Invalidate for the part r of the widget, in its own
// coordinates: the widget promises that the rest would be painted as it
// was.
func (b *Base) invalidatePart(r gfx.Rect) { b.invalidate(r, nil) }

// invalidateTree is Invalidate for a widget that moves, comes or goes with
// all in it: a focus ring or shadow of a widget in it may lie outside b's
// rectangle, where Invalidate does not reach.
func (b *Base) invalidateTree() { b.invalidate(b.Bounds(), treeInkReach) }

// inkReach is how far outside its rectangle w itself may draw.
func inkReach(w Widget) float64 {
	// Letters can reach a little past their advance, and so past a label
	// measured by it, more so where strokes are widened (macOS), and
	// further in a synthetic italic.
	reach := 1.0
	if l, ok := w.(leaner); ok {
		reach += l.inkReach()
	}
	if overflows(w) {
		reach = max(reach, overflowMargin)
	}
	return reach
}

// treeInkReach is how far outside w's rectangle w or a widget shown in it
// may draw.
func treeInkReach(w Widget) float64 {
	reach := inkReach(w)
	b := w.WidgetBase()
	if b.clip {
		return reach // it cuts its children off
	}
	for _, c := range b.children {
		if reach >= overflowMargin {
			break // paintTree culls beyond it
		}
		if !c.WidgetBase().hidden {
			reach = max(reach, treeInkReach(c))
		}
	}
	return reach
}

// invalidate is Invalidate; reach says how far the widget may draw outside
// its rectangle. If it is nil, only part changed.
func (b *Base) invalidate(part gfx.Rect, reach func(Widget) float64) {
	b.accessChanged()
	if b.root == nil || b.self == nil || b.rect.Empty() {
		return
	}
	top := b.self
	for t := b.parent; t != nil; t = t.WidgetBase().parent {
		top = t
	}
	if l := b.root.nativeLayer(top); l != nil {
		l.pdirty = true // popups repaint whole
		return
	}
	r := b.WindowRect()
	if reach == nil && b.shift == (gfx.Point{}) {
		r = gfx.Rect{X: r.X + part.X, Y: r.Y + part.Y, W: part.W, H: part.H}
	}
	r.X, r.Y = r.X+b.shift.X, r.Y+b.shift.Y // where a transition paints it
	if reach != nil {                       // else part says exactly what changed
		r = r.Inset(-reach(b.self))
	}
	if len(b.root.shifts) == 0 { // see Root.shows
		if r = b.clipped(r); r.Empty() {
			b.root.unseen++
			return
		}
	}
	b.root.damageFrom(top, r)
}

// clipped returns the part of r, in window coordinates, that the widgets
// around b let it draw on (SetClip), such as the ScrollView it is in.
func (b *Base) clipped(r gfx.Rect) gfx.Rect {
	for b.parent != nil && b.shift == (gfx.Point{}) {
		b = b.parent.WidgetBase()
		if b.clip && b.shift == (gfx.Point{}) {
			r = r.Intersect(b.WindowRect())
		}
	}
	return r
}

// Relayout asks for the tree to be measured and arranged again before
// the next paint, because the widget's size or its children changed. It
// also repaints the widget; widgets that move are repainted by SetRect.
func (b *Base) Relayout() {
	b.Invalidate()
	for w := b; w != nil; {
		w.mcOK = false
		if w.parent == nil {
			break
		}
		w = w.parent.WidgetBase()
	}
	if b.root != nil {
		b.root.needLayout = true
	}
}

// WindowRect returns the widget's rectangle in window coordinates.
func (b *Base) WindowRect() gfx.Rect {
	r := b.rect
	for p := b.parent; p != nil; {
		pb := p.WidgetBase()
		off := childOffset(p)
		r.X += pb.rect.X + off.X
		r.Y += pb.rect.Y + off.Y
		p = pb.parent
	}
	return r
}

// ToLocal converts a point in window coordinates to the widget's own.
func (b *Base) ToLocal(p gfx.Point) gfx.Point {
	r := b.WindowRect()
	return gfx.Point{X: p.X - r.X, Y: p.Y - r.Y}
}

// MeasureChild measures a child, using the cached answer when the child
// and its constraints have not changed, and applying its size limits.
func MeasureChild(w Widget, c Constraints) Size {
	b := w.WidgetBase()
	if b.hidden {
		return Size{}
	}
	if b.mcOK && b.mcC == c {
		return b.mcS
	}
	lim := c
	if b.MaxW > 0 {
		lim.MaxW = min(lim.MaxW, max(b.MaxW, lim.MinW))
	}
	if b.MaxH > 0 {
		lim.MaxH = min(lim.MaxH, max(b.MaxH, lim.MinH))
	}
	lim.MinW = min(max(lim.MinW, b.MinW), lim.MaxW)
	lim.MinH = min(max(lim.MinH, b.MinH), lim.MaxH)
	s := lim.Clamp(w.Measure(lim))
	b.mcOK, b.mcC, b.mcS = true, c, s
	return s
}

// The default methods: a Base on its own stacks its children on top of
// each other, each filling it.

// Measure returns the largest child size.
func (b *Base) Measure(c Constraints) Size {
	var s Size
	for _, ch := range b.children {
		cs := MeasureChild(ch, c.Loosen())
		s.W, s.H = max(s.W, cs.W), max(s.H, cs.H)
	}
	return c.Clamp(s)
}

// Arrange makes every child fill the widget, less its margin (mirrored
// in a right-to-left subtree, so Margin.Left is kept on the right).
func (b *Base) Arrange() {
	rtl := len(b.children) > 0 && b.rtl()
	for _, ch := range b.children {
		cb := ch.WidgetBase()
		r := cb.Margin.Shrink(b.Bounds())
		if rtl {
			r = mirrorX(r, b.rect.W)
		}
		cb.SetRect(r)
	}
}

// Paint draws nothing.
func (b *Base) Paint(*Painter) {}

// Event consumes nothing.
func (b *Base) Event(Event) bool { return false }

// Optional capabilities. The root checks for these with a type
// assertion, so any widget, built in or not, can implement them.
type (
	// ChildOffsetter is implemented by containers that move their
	// children's content, such as scroll views: ChildOffset is how far,
	// in logical pixels. Hit testing and painting apply it.
	ChildOffsetter interface {
		// ChildOffset returns how far the children's content is moved.
		ChildOffset() gfx.Point
	}
	// Overflower is implemented by widgets that draw outside their
	// rectangle (focus rings, shadows), up to 32 logical pixels, so the
	// root does not cut them off or miss their damage.
	Overflower interface {
		// Overflows reports whether the widget may draw outside its
		// rectangle now.
		Overflows() bool
	}
	// OverPainter is implemented by containers that draw over their
	// children after them (scroll bars, drop indicators). A view that
	// scrolls inside such a container is repainted whole on every
	// scroll instead of having its pixels copied, as only the
	// container knows where it draws (a ScrollView's bars are known).
	OverPainter interface {
		// PaintOver draws what goes over the children, once they are
		// painted, in the coordinates of Paint.
		PaintOver(*Painter)
	}
	// HitTester is implemented by widgets that are not solid rectangles:
	// HitTest reports whether p, relative to the widget's top left, is
	// on it; presses elsewhere go to what is behind.
	HitTester interface {
		// HitTest reports whether p is on the widget.
		HitTest(p gfx.Point) bool
	}
	// Interceptor is implemented by containers that take some presses
	// themselves instead of passing them to the child under the pointer
	// (a split view's divider, a list's drag handle); p is relative to
	// the container's top left.
	Interceptor interface {
		// Intercepts reports whether the container takes a press at p.
		Intercepts(p gfx.Point) bool
	}
	// Cursorer is implemented by widgets that show their own pointer
	// shape (a text cursor over text, a resize arrow over a divider).
	Cursorer interface {
		// Cursor returns the pointer's shape over the widget now.
		Cursor() window.Cursor
	}
)

// childOffset is how far a widget moves its children's content, for
// scrolling containers.
func childOffset(w Widget) gfx.Point {
	if s, ok := w.(ChildOffsetter); ok {
		return s.ChildOffset()
	}
	return gfx.Point{}
}

// Walk calls fn for w and its descendants in paint order, skipping the
// subtree of any widget for which fn returns false.
func Walk(w Widget, fn func(Widget) bool) {
	if !fn(w) {
		return
	}
	for _, c := range w.WidgetBase().children {
		Walk(c, fn)
	}
}

// Grow sets the flex grow factor of w and returns it, for building
// trees inline: Row(NewLabel("Name"), Grow(NewTextField(), 1)).
func Grow[W Widget](w W, f float64) W {
	w.WidgetBase().Grow = f
	return w
}

// WithMargin sets w's margin and returns it.
func WithMargin[W Widget](w W, m Insets) W {
	w.WidgetBase().Margin = m
	return w
}

// WithTooltip sets w's tooltip and returns it.
func WithTooltip[W Widget](w W, tip string) W {
	w.WidgetBase().Tooltip = tip
	return w
}

// WithSize fixes w's measured width and height where they are positive.
func WithSize[W Widget](w W, width, height float64) W {
	b := w.WidgetBase()
	if width > 0 {
		b.MinW, b.MaxW = width, width
	}
	if height > 0 {
		b.MinH, b.MaxH = height, height
	}
	return w
}

// accessChanged marks the widget and its ancestors for the next
// accessibility build.
func (b *Base) accessChanged() {
	// All the way up: a widget that was not walked (hidden) stays
	// marked while its ancestors are cleared.
	for w := b; w != nil; {
		w.accDirty = true
		if w.parent == nil {
			break
		}
		w = w.parent.WidgetBase()
	}
}
