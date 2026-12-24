package dock

import (
	"math"
	"slices"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// A strip is the narrow bar along one side of the dock that holds the
// tabs of the auto-hidden panels. On the start and end sides the tabs
// run from the top and their titles are turned a quarter turn: reading
// upwards on the left, downwards on the right.

const (
	stripPad    = 10  // before and after a strip tab's title
	stripGap    = 2   // between tabs
	stripSpace  = 10  // between the tabs of two groups
	stripMaxTab = 220 // the longest a tab gets before its title is cut
	stripIconSz = 16
	stripIconGp = 6
	stripDot    = 7 // the unsaved-changes dot after a title, with stripIconGp before
)

type strip struct {
	widget.Base
	d    *Dock
	side Side
	tabs []*stripTab
	gaps []bool // tabs[i] starts another group than tabs[i-1]
}

// buildStrips makes the strips of the model's unpinned panels.
func (d *Dock) buildStrips() {
	for i, side := range stripSides {
		groups := d.m.onStrip(side)
		if len(groups) == 0 {
			d.strips[i] = nil
			continue
		}
		s := &strip{d: d, side: side}
		var kids []widget.Widget
		for _, ids := range groups {
			for k, id := range ids {
				t := &stripTab{s: s, id: id}
				t.SetFocusable(true)
				t.ContextMenu = func() []*widget.MenuItem { return d.stripItems(t.id) }
				s.tabs = append(s.tabs, t)
				s.gaps = append(s.gaps, k == 0 && len(s.tabs) > 1)
				kids = append(kids, t)
			}
		}
		s.SetChildren(kids...)
		d.strips[i] = s
	}
}

// stripTab returns panel id's strip tab, or nil.
func (d *Dock) stripTab(id string) *stripTab {
	for _, s := range d.strips {
		if s == nil {
			continue
		}
		for _, t := range s.tabs {
			if t.id == id {
				return t
			}
		}
	}
	return nil
}

// focusStripTab moves the focus of window r to panel id's strip tab, and
// reports whether there is one.
func (d *Dock) focusStripTab(r *widget.Root, id string) bool {
	t := d.stripTab(id)
	if t == nil || r == nil || t.Root() != r {
		return false
	}
	r.SetFocus(t)
	return true
}

// left reports whether side's strip is at the left.
func (d *Dock) left(side Side) bool { return (side == Start) != (d.Direction() == widget.DirRTL) }

// stripSize returns a strip's thickness; 0 with no strip.
func (d *Dock) stripSize() float64 {
	t := d.Theme()
	if t == nil || d.strips == [3]*strip{} {
		return 0
	}
	return math.Ceil(max(t.ControlHeight, t.Body().Layout("Ag", text.Options{}).Height+10))
}

// vertical reports whether s runs down a side.
func (s *strip) vertical() bool { return s.side != Bottom }

// Measure takes the room it is given (widget.Widget).
func (s *strip) Measure(c widget.Constraints) widget.Size {
	th := s.d.stripSize()
	if s.vertical() {
		return c.Clamp(widget.Size{W: th, H: c.MaxH})
	}
	return c.Clamp(widget.Size{W: c.MaxW, H: th})
}

// Arrange lays the tabs out along the strip. When they do not fit, the
// longest are cut to the same length (widget.Widget).
func (s *strip) Arrange() {
	b := s.Bounds()
	room, th := b.H, b.W
	if !s.vertical() {
		room, th = b.W, b.H
	}
	want := make([]float64, len(s.tabs))
	spaces := 2 * float64(stripGap)
	for i, t := range s.tabs {
		want[i] = t.natural()
		if i > 0 {
			spaces += stripGap
		}
		if s.gaps[i] {
			spaces += stripSpace
		}
	}
	limit := fitLimit(want, room-spaces)
	at := float64(stripGap)
	for i, t := range s.tabs {
		if s.gaps[i] {
			at += stripSpace
		}
		n := min(want[i], limit)
		t.cut = n < t.full()
		if p := s.d.panels[t.id]; p != nil && t.cut {
			t.Tooltip = p.Title
		} else {
			t.Tooltip = ""
		}
		switch {
		case s.vertical():
			t.SetRect(gfx.Rect{X: 2, Y: at, W: th - 4, H: n})
		case s.Direction() == widget.DirRTL:
			t.SetRect(gfx.Rect{X: b.W - at - n, Y: 2, W: n, H: th - 4})
		default:
			t.SetRect(gfx.Rect{X: at, Y: 2, W: n, H: th - 4})
		}
		at += n + stripGap
	}
}

// fitLimit returns the longest a tab of the wanted lengths may be for
// all to fit in room.
func fitLimit(want []float64, room float64) float64 {
	sorted := slices.Clone(want)
	slices.Sort(sorted)
	for i, w := range sorted {
		if share := room / float64(len(sorted)-i); w > share {
			return max(0, math.Floor(share))
		}
		room -= w
	}
	return math.Inf(1)
}

// Paint draws the strip's background and the line on its inner side
// (widget.Widget).
func (s *strip) Paint(p *widget.Painter) {
	t := p.Theme
	b := s.Bounds()
	p.Fill(b, t.Surface)
	switch {
	case !s.vertical():
		p.Fill(gfx.Rect{W: b.W, H: 1}, t.Border)
	case s.d.left(s.side):
		p.Fill(gfx.Rect{X: b.W - 1, W: 1, H: b.H}, t.Border)
	default:
		p.Fill(gfx.Rect{W: 1, H: b.H}, t.Border)
	}
}

// Event moves the focus along the strip with the arrow keys, Home and
// End (widget.Widget).
func (s *strip) Event(e widget.Event) bool {
	k, ok := e.(*widget.KeyEvent)
	r := s.Root()
	if !ok || !k.Pressed || r == nil || k.Mods&^(window.ModCapsLock|window.ModNumLock) != 0 {
		return false
	}
	i := -1
	for j, t := range s.tabs {
		if r.Focus() == widget.Widget(t) {
			i = j
		}
	}
	if i < 0 {
		return false
	}
	prev, next := window.KeyUp, window.KeyDown
	if !s.vertical() {
		prev, next = window.KeyLeft, window.KeyRight
		if s.Direction() == widget.DirRTL {
			prev, next = next, prev
		}
	}
	switch k.Key {
	case prev:
		i = max(0, i-1)
	case next:
		i = min(len(s.tabs)-1, i+1)
	case window.KeyHome:
		i = 0
	case window.KeyEnd:
		i = len(s.tabs) - 1
	default:
		return false
	}
	r.SetFocus(s.tabs[i])
	return true
}

// Access describes the strip as a toolbar (widget.Accessible).
func (s *strip) Access(c *widget.AccessContext) {
	c.Node.Role = a11y.RoleToolBar
	switch {
	case !s.vertical():
		c.Node.Name = s.d.str("Auto-hidden panels at the bottom")
	case s.d.left(s.side):
		c.Node.Name = s.d.str("Auto-hidden panels on the left")
	default:
		c.Node.Name = s.d.str("Auto-hidden panels on the right")
	}
}

// stripTab is one auto-hidden panel's tab on a strip: a button that
// slides the panel out, and back.
type stripTab struct {
	widget.Base
	s       *strip
	id      string
	cut     bool // its title does not fit
	wasOpen bool // its panel was out when the press began
	keyDown bool
}

// open reports whether the tab's panel is slid out.
func (t *stripTab) open() bool { return t.s.d.fly != nil && t.s.d.fly.id == t.id }

func (t *stripTab) title() string {
	if p := t.s.d.panels[t.id]; p != nil {
		return p.Title
	}
	return ""
}

func (t *stripTab) layout(maxW float64) *text.Layout {
	o := text.Options{}
	if maxW > 0 {
		o = text.Options{MaxWidth: maxW, Truncate: true}
	}
	return t.Theme().Body().Layout(t.title(), o)
}

func (t *stripTab) iconRoom() float64 {
	if p := t.s.d.panels[t.id]; p != nil && p.Icon != nil {
		return stripIconSz + stripIconGp
	}
	return 0
}

// modified reports whether the tab shows the unsaved-changes dot.
func (t *stripTab) modified() bool {
	p := t.s.d.panels[t.id]
	return p != nil && p.Modified
}

func (t *stripTab) dotRoom() float64 {
	if t.modified() {
		return stripIconGp + stripDot
	}
	return 0
}

// full is the tab's length along the strip with its whole title, and
// natural that length capped at stripMaxTab.
func (t *stripTab) full() float64 {
	return math.Ceil(t.layout(0).Width + 2*stripPad + t.iconRoom() + t.dotRoom())
}

func (t *stripTab) natural() float64 { return min(t.full(), stripMaxTab) }

// Measure is the tab's natural size (widget.Widget).
func (t *stripTab) Measure(c widget.Constraints) widget.Size {
	n, th := t.natural(), t.s.d.stripSize()-4
	if t.s.vertical() {
		return c.Clamp(widget.Size{W: th, H: n})
	}
	return c.Clamp(widget.Size{W: n, H: th})
}

// Arrange has nothing to place (widget.Widget).
func (t *stripTab) Arrange() {}

// Overflows is true: the focus ring is drawn outside.
func (t *stripTab) Overflows() bool { return true }

// PaintsHover reports that the tab paints its hover state.
func (t *stripTab) PaintsHover() bool { return true }

// Paint draws the tab: its icon and its title, turned on a side strip,
// with a bar along the dock's edge while its panel is out
// (widget.Widget).
func (t *stripTab) Paint(p *widget.Painter) {
	th := p.Theme
	b := t.Bounds()
	open := t.open()
	switch {
	case open:
		p.FillRound(b, th.Radius, th.ControlPress)
	case t.Hovered():
		p.FillRound(b, th.Radius, th.ControlHover)
	}
	const bar = 3
	vertical := t.s.vertical()
	left := vertical && t.s.d.left(t.s.side)
	if open {
		switch {
		case !vertical:
			p.Fill(gfx.Rect{Y: b.H - bar, W: b.W, H: bar}, th.Accent)
		case left:
			p.Fill(gfx.Rect{W: bar, H: b.H}, th.Accent)
		default:
			p.Fill(gfx.Rect{X: b.W - bar, W: bar, H: b.H}, th.Accent)
		}
	}
	length := b.W
	if vertical {
		length = b.H
	}
	icon, dot := t.iconRoom(), t.dotRoom()
	maxW := 0.0
	if t.cut {
		maxW = max(1, length-2*stripPad-icon-dot)
	}
	l := t.layout(maxW)
	// The content runs along +x from the tab's start, centred on the
	// strip's middle: turned a quarter turn on a side strip.
	run := l.Width + icon + dot
	start := (length - run) / 2
	p.Save()
	defer p.Restore()
	p.Clip(b)
	rtl := t.Direction() == widget.DirRTL
	across := b.H
	switch {
	case left: // upwards
		p.Translate(0, b.H)
		p.Canvas.Rotate(-math.Pi / 2)
		across = b.W
	case vertical: // downwards
		p.Translate(b.W, 0)
		p.Canvas.Rotate(math.Pi / 2)
		across = b.W
	}
	textX, iconX, dotX := start+icon, start, start+run-stripDot
	if rtl && !vertical {
		textX, iconX, dotX = start+dot, start+run-stripIconSz, start
	}
	if dot > 0 {
		p.FillCircle(dotX+stripDot/2., across/2, stripDot/2., th.Text)
	}
	if pn := t.s.d.panels[t.id]; pn != nil && pn.Icon != nil {
		r := gfx.Rect{X: iconX, Y: (across - stripIconSz) / 2, W: stripIconSz, H: stripIconSz}
		if vertical { // the icon stays upright
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			p.Save()
			p.Translate(cx, cy)
			if left {
				p.Canvas.Rotate(math.Pi / 2)
			} else {
				p.Canvas.Rotate(-math.Pi / 2)
			}
			pn.Icon(p, gfx.Rect{X: -r.W / 2, Y: -r.H / 2, W: r.W, H: r.H}, th.Text)
			p.Restore()
		} else {
			pn.Icon(p, r, th.Text)
		}
	}
	p.DrawLayout(l, textX, (across-l.Height)/2, th.Text)
}

// PaintOver draws the focus ring, over the clip of the title.
func (t *stripTab) PaintOver(p *widget.Painter) {
	if t.Focused() && t.Root().WindowFocused() {
		p.StrokeRound(t.Bounds(), p.Theme.Radius, p.Theme.FocusWidth, p.Theme.Accent)
	}
}

// activate slides the panel out, or back when it is out.
func (t *stripTab) activate(out bool) {
	if out {
		t.s.d.conceal(true)
		return
	}
	t.s.d.reveal(t.id)
}

// Event slides the panel out, or back, on a click and on Space or Enter
// (widget.Widget).
func (t *stripTab) Event(e widget.Event) bool {
	switch e := e.(type) {
	case *widget.PointerEvent:
		if e.Button != window.ButtonLeft {
			// The tab's context menu takes the focus at once, so
			// another panel that is out would not see it go.
			if e.Kind == widget.PointerDown && !t.open() {
				t.s.d.conceal(false)
			}
			break
		}
		switch e.Kind {
		case widget.PointerDown:
			// The press takes the focus, which closes the flyout before
			// the release.
			t.wasOpen = t.open()
			return true
		case widget.PointerUp:
			b := t.Bounds()
			if e.Pos.X >= 0 && e.Pos.Y >= 0 && e.Pos.X < b.W && e.Pos.Y < b.H {
				t.activate(t.wasOpen)
			}
			t.wasOpen = false
			return true
		}
	case *widget.KeyEvent:
		if e.Key == window.KeySpace || e.Key == window.KeyEnter || e.Key == window.KeyKPEnter {
			if e.Pressed && !e.Repeat {
				t.keyDown = true
				return true
			}
			if !e.Pressed && t.keyDown {
				t.keyDown = false
				t.activate(t.open())
			}
			return true
		}
	case *widget.FocusEvent:
		if !e.Focused {
			t.keyDown = false
		}
	}
	return false
}

// Access describes the tab as a button that expands its panel
// (widget.Accessible).
func (t *stripTab) Access(c *widget.AccessContext) {
	c.Node.Role = a11y.RoleButton
	c.Node.Name = t.title()
	if t.modified() {
		c.Node.Description = t.Root().Strings().Modified
	}
	c.Node.States |= a11y.Expandable
	if t.open() {
		c.Node.States |= a11y.Expanded
	}
	c.Node.Actions = []a11y.Action{a11y.Click}
}

// AccessRequest carries out a click (widget.AccessActor).
func (t *stripTab) AccessRequest(key int, r a11y.Request) bool {
	if key != -1 || r.Kind != a11y.DoAction || r.Action != a11y.Click {
		return false
	}
	t.activate(t.open())
	return true
}
