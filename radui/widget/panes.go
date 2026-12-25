package widget

import (
	"math"
	"slices"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Pane is one pane of a Panes: its widget and how it is sized. See
// NewPanes.
type Pane struct {
	// Widget is the pane's content.
	Widget Widget
	// Size is the pane's starting size along the axis, in logical
	// pixels. For a Fill pane it is instead its share of the room the
	// other panes leave, relative to the other Fill panes; 0 counts
	// as 1.
	Size float64
	// Min is the smallest size the pane may be given while it is
	// expanded, in logical pixels.
	Min float64
	// Fill makes the pane share the room the other panes leave, so it
	// grows and shrinks with the Panes. When no pane has Fill, every
	// pane does, and Size is each one's share.
	Fill bool
	// Collapsible lets the user collapse the pane by dragging its
	// divider below half its Min, and expand it again by dragging the
	// divider back out. The app can collapse any pane with
	// SetCollapsed.
	Collapsible bool
	// Collapsed starts the pane collapsed.
	Collapsed bool
}

// Panes shows any number of widgets side by side (Horizontal) or one
// above the other (Vertical), with a divider between each two that can
// be dragged, or moved with the arrow keys once focused (Shift for big
// steps, Home and End to the ends). Double-clicking a divider, or Enter
// on a focused one, puts the panes on either side of it back to the
// size they were given and expands them.
//
// Panes that are not Fill keep their size in pixels as the Panes
// grows and shrinks, as side panels do; the Fill panes share the rest.
// While the Panes is too small for every pane's Min, the Fill panes
// are at their Min and the other panes shrink, the last first.
//
// A collapsed pane takes no room and its widget is hidden; its divider
// stays, so it can be dragged open again. Collapsing keeps the pane's
// size, so expanding brings it back as it was: a sidebar toggle is a
// button that calls ToggleCollapsed. A StateKeeper can keep the sizes
// and collapsed panes between launches (StateKeeper.Panes).
//
// In a right-to-left layout (Base.Direction) a Horizontal Panes is the
// mirror image: the first pane is at the right.
//
// Make one with NewPanes; the zero Panes has no panes.
type Panes struct {
	Base
	// Axis is Horizontal for panes side by side, Vertical for one
	// above the other.
	Axis Axis
	// OnChange, if set, is called when the user resizes, collapses or
	// expands a pane; read the new layout with Sizes and Collapsed.
	// SetSizes and SetCollapsed do not call it.
	OnChange func()

	panes   []*paneState
	handles []*paneHandle

	// The drag in progress, if any: the divider's index (-1 for none),
	// the pointer's position along the axis at the press, and the
	// panes' state then.
	drag        int
	dragFrom    float64
	dragLaid    []float64
	dragWant    []float64
	dragFolded  []bool
	dragChanged bool
}

type paneState struct {
	spec   Pane
	box    *paneBox
	want   float64 // pixels, or a share for a Fill pane
	folded bool    // collapsed
	laid   float64 // the size given at the last layout
}

// paneBox holds a pane's widget, so that collapsing hides the box and
// not the app's widget.
type paneBox struct {
	Base
	w Widget
}

// Measure returns the pane widget's size (Widget).
func (b *paneBox) Measure(c Constraints) Size { return MeasureChild(b.w, c) }

// Arrange gives the pane widget the whole box (Widget).
func (b *paneBox) Arrange() {
	b.w.WidgetBase().SetRect(gfx.Rect{W: b.rect.W, H: b.rect.H})
}

// paneHandle is the divider after pane i.
type paneHandle struct {
	Base
	p     *Panes
	i     int
	hot   bool
	value float64 // the position at the last layout
}

// NewPanes returns a Panes of the given panes along axis. A Size or
// Min that is negative or not a number counts as 0.
func NewPanes(axis Axis, panes ...Pane) *Panes {
	p := &Panes{Axis: axis, drag: -1}
	for i, spec := range panes {
		spec.Size, spec.Min = paneLen(spec.Size), paneLen(spec.Min)
		box := &paneBox{w: spec.Widget}
		box.Add(spec.Widget)
		st := &paneState{spec: spec, box: box, folded: spec.Collapsed}
		box.SetHidden(st.folded)
		p.panes = append(p.panes, st)
		p.Add(box)
		if i > 0 {
			h := &paneHandle{p: p, i: i - 1}
			h.SetFocusable(true)
			p.handles = append(p.handles, h)
		}
	}
	for _, st := range p.panes {
		st.want = p.givenSize(st) // once every pane's Fill is known
	}
	for _, h := range p.handles {
		p.Add(h)
	}
	return p
}

// paneLen returns v, or 0 for a negative number or NaN.
func paneLen(v float64) float64 {
	if !(v >= 0) {
		return 0
	}
	return v
}

// givenSize is the size NewPanes gave the pane: Size, at least Min for
// a fixed pane, and 1 for a Fill pane with no Size.
func (p *Panes) givenSize(st *paneState) float64 {
	if p.fill(st) {
		if st.spec.Size == 0 {
			return 1
		}
		return st.spec.Size
	}
	return max(st.spec.Size, st.spec.Min)
}

// fill reports whether st shares the free room.
func (p *Panes) fill(st *paneState) bool {
	if st.spec.Fill {
		return true
	}
	for _, o := range p.panes {
		if o.spec.Fill {
			return false
		}
	}
	return true
}

// Len returns the number of panes.
func (p *Panes) Len() int { return len(p.panes) }

// Sizes returns each pane's size: in logical pixels, and for a Fill
// pane its share of the free room. A collapsed pane's is the size it
// will expand to. Pass the result to SetSizes to restore the layout.
func (p *Panes) Sizes() []float64 {
	out := make([]float64, len(p.panes))
	for i, st := range p.panes {
		out[i] = st.want
	}
	return out
}

// SetSizes sets each pane's size, as Sizes returns them, without
// calling OnChange. It does nothing unless len(sizes) is Len(); a size
// that is negative, infinite or not a number leaves its pane as it is.
func (p *Panes) SetSizes(sizes []float64) {
	if len(sizes) != len(p.panes) {
		return
	}
	for i, v := range sizes {
		if v >= 0 && !math.IsInf(v, 1) {
			p.panes[i].want = v
		}
	}
	p.Relayout()
}

// Collapsed reports whether pane i is collapsed; false for an i out of
// range.
func (p *Panes) Collapsed(i int) bool {
	return i >= 0 && i < len(p.panes) && p.panes[i].folded
}

// SetCollapsed collapses or expands pane i, keeping its size for when
// it expands, without calling OnChange. It ignores an i out of range.
func (p *Panes) SetCollapsed(i int, collapsed bool) {
	if i < 0 || i >= len(p.panes) || p.panes[i].folded == collapsed {
		return
	}
	p.panes[i].folded = collapsed
	p.panes[i].box.SetHidden(collapsed) // relayouts
}

// ToggleCollapsed collapses pane i if it is expanded and expands it if
// it is collapsed, without calling OnChange.
func (p *Panes) ToggleCollapsed(i int) { p.SetCollapsed(i, !p.Collapsed(i)) }

func (p *Panes) length() float64 {
	if p.Axis == Horizontal {
		return p.rect.W
	}
	return p.rect.H
}

// room is the length left for the panes once the dividers are placed.
func (p *Panes) room() float64 {
	return max(0, p.length()-float64(len(p.handles))*splitBar)
}

// layout works out each pane's size in room.
func (p *Panes) layout(room float64) {
	n := len(p.panes)
	if n == 0 {
		return
	}
	// Panes that share the free room: the Fill ones expanded, or the
	// last expanded pane when none is.
	share := make([]bool, n)
	some := false
	for i, st := range p.panes {
		share[i] = !st.folded && p.fill(st)
		some = some || share[i]
	}
	if !some {
		for i := n - 1; i >= 0; i-- {
			if !p.panes[i].folded {
				share[i] = true
				break
			}
		}
	}
	free := room
	for i, st := range p.panes {
		switch {
		case st.folded:
			st.laid = 0
		case !share[i]:
			st.laid = max(st.want, st.spec.Min)
			free -= st.laid
		}
	}
	// Give the free room out by share; a pane whose part is below its
	// Min gets its Min and the rest is given out again.
	for {
		var total float64
		count := 0
		for i, st := range p.panes {
			if share[i] {
				total += st.want
				count++
			}
		}
		if count == 0 {
			break
		}
		low := false
		for i, st := range p.panes {
			if !share[i] {
				continue
			}
			part := free / float64(count)
			if total > 0 {
				part = free * st.want / total
			}
			if part < st.spec.Min {
				st.laid = st.spec.Min
				free -= st.laid
				share[i] = false
				low = true
				break
			}
		}
		if low {
			continue
		}
		for i, st := range p.panes {
			if share[i] {
				st.laid = free / float64(count)
				if total > 0 {
					st.laid = free * st.want / total
				}
			}
		}
		break
	}
	// Too little room for every Min: shrink the fixed panes, the last
	// first, to their Min, then everything alike.
	var used float64
	for _, st := range p.panes {
		used += st.laid
	}
	for i := n - 1; i >= 0 && used > room; i-- {
		st := p.panes[i]
		if st.folded || p.fill(st) {
			continue
		}
		cut := min(used-room, max(0, st.laid-st.spec.Min))
		st.laid -= cut
		used -= cut
	}
	if used > room && used > 0 {
		k := room / used
		for _, st := range p.panes {
			st.laid *= k
		}
	}
}

// start returns where pane i starts along the axis, from the first
// pane's side.
func (p *Panes) start(i int) float64 {
	var at float64
	for j := range i {
		at += p.panes[j].laid + splitBar
	}
	return at
}

// span places the part from..from+size along the axis.
func (p *Panes) span(from, size float64) gfx.Rect {
	if p.Axis == Horizontal {
		r := gfx.Rect{X: from, W: max(0, size), H: p.rect.H}
		if p.rtl() {
			return mirrorX(r, p.rect.W)
		}
		return r
	}
	return gfx.Rect{Y: from, W: p.rect.W, H: max(0, size)}
}

// Measure returns the size the Panes wants within c (Widget): the
// expanded panes at their natural size or Min, a pane that is not Fill
// at its size, and the dividers.
func (p *Panes) Measure(c Constraints) Size {
	var along, across float64
	for _, st := range p.panes {
		if st.folded {
			continue
		}
		s := MeasureChild(st.box, c.Loosen())
		a, b := s.W, s.H
		if p.Axis == Vertical {
			a, b = b, a
		}
		if !p.fill(st) {
			a = st.want
		}
		along += max(a, st.spec.Min)
		across = max(across, b)
	}
	along += float64(len(p.handles)) * splitBar
	if p.Axis == Horizontal {
		return c.Clamp(Size{along, across})
	}
	return c.Clamp(Size{across, along})
}

// Arrange places the panes and dividers in the Panes' bounds (Widget).
func (p *Panes) Arrange() {
	p.layout(p.room())
	at := 0.0
	for i, st := range p.panes {
		st.box.SetRect(p.span(at, st.laid))
		at += st.laid
		if i < len(p.handles) {
			p.handles[i].SetRect(p.span(at, splitBar))
			at += splitBar
		}
	}
	for _, h := range p.handles {
		// A divider's value can change while it stays where it is, when
		// the one beside it moves.
		if v := h.position(); v != h.value {
			h.value = v
			h.accessChanged()
		}
	}
}

// along returns pt's position along the axis from the first pane's side.
func (p *Panes) along(pt gfx.Point) float64 {
	if p.Axis == Horizontal {
		if p.rtl() {
			return p.rect.W - pt.X
		}
		return pt.X
	}
	return pt.Y
}

// snapshot lays the panes out and records their state before a change
// by a divider. Laying out first keeps a second key press or access
// request that comes before the next layout from being lost.
func (p *Panes) snapshot() {
	p.layout(p.room())
	p.dragLaid = p.dragLaid[:0]
	p.dragWant = p.dragWant[:0]
	p.dragFolded = p.dragFolded[:0]
	for _, st := range p.panes {
		p.dragLaid = append(p.dragLaid, st.laid)
		p.dragWant = append(p.dragWant, st.want)
		p.dragFolded = append(p.dragFolded, st.folded)
	}
}

// moveDivider moves divider i by d from where it was at the last
// snapshot, trading room between the panes on either side of it, and
// reports whether anything changed. Moving a pane below half its Min
// collapses it when it is Collapsible. With open, a collapsed pane the
// divider moves away from opens at once at its Min, as for a key press.
func (p *Panes) moveDivider(i int, d float64, open bool) bool {
	if i < 0 || i+1 >= len(p.panes) || math.IsNaN(d) || len(p.dragLaid) != len(p.panes) {
		return false
	}
	before := p.Sizes()
	wasFolded := make([]bool, len(p.panes))
	for j, st := range p.panes {
		wasFolded[j] = st.folded
		st.want, st.folded = p.dragWant[j], p.dragFolded[j]
	}
	a, b := p.panes[i], p.panes[i+1]
	total := p.dragLaid[i] + p.dragLaid[i+1]
	x := clamp(p.dragLaid[i]+d, 0, total)
	if open && a.folded && d > 0 {
		x = max(x, min(a.spec.Min, total))
	}
	if open && b.folded && d < 0 {
		x = min(x, max(total-b.spec.Min, 0))
	}
	foldA, foldB := false, false
	switch {
	case x < a.spec.Min:
		if a.spec.Collapsible && x < a.spec.Min/2 || a.folded && x == 0 {
			x, foldA = 0, true
		} else {
			x = min(a.spec.Min, total)
		}
	case total-x < b.spec.Min:
		if b.spec.Collapsible && total-x < b.spec.Min/2 || b.folded && x == total {
			x, foldB = total, true
		} else {
			x = max(total-b.spec.Min, 0)
		}
	}
	// Fill panes' shares become their pixel sizes, so the ones this
	// divider does not touch keep theirs. A collapsed Fill pane's share
	// is scaled alike, so it expands to the size it would have had.
	var laid, want float64
	for j, st := range p.panes {
		if p.fill(st) && !st.folded {
			laid += p.dragLaid[j]
			want += p.dragWant[j]
		}
	}
	for j, st := range p.panes {
		switch {
		case !p.fill(st):
		case !st.folded:
			st.want = p.dragLaid[j]
		case laid > 0 && want > 0:
			st.want = p.dragWant[j] * laid / want
		}
	}
	if !foldA {
		a.want = x
	}
	if !foldB {
		b.want = total - x
	}
	a.folded, b.folded = foldA, foldB
	changed := !slices.Equal(before, p.Sizes())
	for j, st := range p.panes {
		if st.folded != wasFolded[j] {
			st.box.SetHidden(st.folded)
			changed = true
		}
	}
	if changed {
		p.Relayout()
	}
	return changed
}

// resetDivider puts the panes on either side of divider i back to the
// size they were given and expands them; when both share the free
// room, every Fill pane gets its given share back.
func (p *Panes) resetDivider(i int) bool {
	if i < 0 || i+1 >= len(p.panes) {
		return false
	}
	before := p.Sizes()
	changed := false
	a, b := p.panes[i], p.panes[i+1]
	if p.fill(a) && p.fill(b) {
		for _, st := range p.panes {
			if p.fill(st) {
				st.want = p.givenSize(st)
			}
		}
	}
	for _, st := range []*paneState{a, b} {
		if !p.fill(st) {
			st.want = p.givenSize(st)
		}
		if st.folded {
			st.folded = false
			st.box.SetHidden(false)
			changed = true
		}
	}
	changed = changed || !slices.Equal(before, p.Sizes())
	if changed {
		p.Relayout()
	}
	return changed
}

func (p *Panes) changed() {
	if p.OnChange != nil {
		p.OnChange()
	}
}

// Paint draws the divider, highlighted while hovered or dragged.
func (h *paneHandle) Paint(pt *Painter) {
	focused := h.focused && h.Root().WindowFocused()
	paintDivider(pt, h.Bounds(), h.p.Axis, h.hot || h.p.drag == h.i, focused)
}

// Cursor shows the resize arrows over the divider.
func (h *paneHandle) Cursor() window.Cursor {
	if h.p.Axis == Horizontal {
		return window.CursorResizeEW
	}
	return window.CursorResizeNS
}

// Event drags the divider with the pointer, resets it on a double
// click and moves it with the keys.
func (h *paneHandle) Event(e Event) bool {
	p := h.p
	switch e := e.(type) {
	case *PointerEvent:
		// In the Panes' coordinates.
		pos := p.along(gfx.Point{X: e.Pos.X + h.rect.X, Y: e.Pos.Y + h.rect.Y})
		switch e.Kind {
		case PointerMove, PointerEnter:
			if p.drag == h.i {
				if p.moveDivider(h.i, pos-p.dragFrom, false) {
					p.dragChanged = true
					p.changed()
				}
			} else if !h.hot {
				h.hot = true
				h.Invalidate()
			}
			return true
		case PointerLeave:
			if h.hot {
				h.hot = false
				h.Invalidate()
			}
		case PointerDown:
			if e.Button != window.ButtonLeft {
				return false
			}
			if e.Clicks == 2 {
				if p.resetDivider(h.i) {
					p.changed()
				}
				return true
			}
			p.snapshot()
			p.drag, p.dragFrom, p.dragChanged = h.i, pos, false
			h.Invalidate()
			return true
		case PointerUp, PointerCancel:
			if p.drag == h.i {
				p.drag = -1
				h.Invalidate()
				return true
			}
		}
	case *KeyEvent:
		if !e.Pressed || commandMods(e) {
			return false
		}
		step := 10.0
		if e.Mods.Has(window.ModShift) {
			step = 50
		}
		back, fwd := window.KeyLeft, window.KeyRight
		if p.Axis == Vertical {
			back, fwd = window.KeyUp, window.KeyDown
		}
		k := e.Key
		if p.Axis == Horizontal {
			k = h.visualKey(k) // Left moves the divider left on screen
		}
		var d float64
		switch k {
		case back:
			d = -step
		case fwd:
			d = step
		case window.KeyHome:
			d = math.Inf(-1)
		case window.KeyEnd:
			d = math.Inf(1)
		case window.KeyEnter, window.KeyKPEnter:
			if p.resetDivider(h.i) {
				p.changed()
			}
			return true
		default:
			return false
		}
		p.snapshot()
		if p.moveDivider(h.i, d, true) {
			p.changed()
		}
		return true
	case *FocusEvent:
		h.Invalidate()
	}
	return false
}

// Access describes the divider as a split pane whose value is its
// position, from 0 at the start of the panes on either side of it to 1
// at their end (Accessible).
func (h *paneHandle) Access(c *AccessContext) {
	p := h.p
	c.Node.Role = a11y.RoleSplitPane
	if p.Axis == Horizontal {
		c.Node.States |= a11y.Vertical // the divider line runs vertically
	} else {
		c.Node.States |= a11y.Horizontal
	}
	c.Node.Value = &a11y.Value{Min: 0, Max: 1, Step: 0.05, Now: h.position()}
	c.Node.Actions = []a11y.Action{a11y.Increment, a11y.Decrement}
}

// position is where the divider is between the start of the pane before
// it and the end of the one after it, from 0 to 1.
func (h *paneHandle) position() float64 {
	if t := h.span(); t > 0 {
		return h.p.panes[h.i].laid / t
	}
	return 0
}

// span is the room the panes on either side of the divider share.
func (h *paneHandle) span() float64 {
	return h.p.panes[h.i].laid + h.p.panes[h.i+1].laid
}

// AccessRequest moves the divider on a value or increment/decrement
// request (AccessActor). A value that is not a number is refused.
func (h *paneHandle) AccessRequest(key int, r a11y.Request) bool {
	p := h.p
	if key != -1 || h.Disabled() {
		return false
	}
	p.snapshot()
	t := h.span()
	var d float64
	switch {
	case r.Kind == a11y.SetValue && math.IsNaN(r.Number):
		return false
	case r.Kind == a11y.SetValue:
		d = clamp(r.Number, 0, 1)*t - p.panes[h.i].laid
	case r.Kind == a11y.DoAction && r.Action == a11y.Increment:
		d = t * 0.05
	case r.Kind == a11y.DoAction && r.Action == a11y.Decrement:
		d = -t * 0.05
	default:
		return false
	}
	if p.moveDivider(h.i, d, true) {
		p.changed()
	}
	return true
}
