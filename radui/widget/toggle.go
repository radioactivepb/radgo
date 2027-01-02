package widget

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// toggleKind selects the indicator a toggle draws.
type toggleKind uint8

const (
	kindCheck toggleKind = iota
	kindRadio
	kindSwitch
)

// toggle is the shared implementation of Checkbox, Radio and Switch: an
// indicator followed by a label, both clickable.
type toggle struct {
	Base
	kind    toggleKind
	text    string
	checked bool
	mixed   bool // a partly checked Checkbox (SetState); checked is false
	lay     *text.Layout
	onClick func()
}

func (t *toggle) init(kind toggleKind, label string) {
	t.kind, t.text = kind, label
	t.SetFocusable(true)
}

func (t *toggle) layout() *text.Layout {
	if t.lay == nil {
		t.lay = t.Theme().Body().Layout(t.text, text.Options{})
	}
	return t.lay
}

// ThemeChanged drops the cached label layout.
func (t *toggle) ThemeChanged() { t.lay = nil }

func (t *toggle) boxSize() float64 {
	if t.kind == kindSwitch {
		return 18
	}
	return 16
}

func (t *toggle) indicatorW() float64 {
	if t.kind == kindSwitch {
		return 32
	}
	return t.boxSize()
}

// Measure sizes the box or switch plus the label, at least as tall as
// a control height less six pixels.
func (t *toggle) Measure(c Constraints) Size {
	th := t.Theme()
	w := t.indicatorW()
	h := max(t.boxSize(), 20)
	if t.text != "" {
		l := t.layout()
		w += 8 + l.Width
		h = max(h, l.Height)
	}
	return c.Clamp(Size{w, max(h, th.ControlHeight-6)})
}

// Overflows reports true: the focus ring is drawn past the widget's bounds.
func (t *toggle) Overflows() bool { return true }

// boxRect is the box, circle or switch track: at the left, or right to
// left at the right with the label at its left. The check mark drawn in
// it is not flipped.
func (t *toggle) boxRect() gfx.Rect {
	s := t.boxSize()
	box := gfx.Rect{X: 0, Y: (t.rect.H - s) / 2, W: t.indicatorW(), H: s}
	if t.rtl() {
		box = mirrorX(box, t.rect.W)
	}
	return box
}

// Paint draws the checkbox, radio button or switch, its label and the focus
// ring.
func (t *toggle) Paint(p *Painter) {
	th := p.Theme
	s := t.boxSize()
	iw := t.indicatorW()
	box := t.boxRect()
	// Right to left a switch is on with its knob at the left (the end).
	rtl := t.rtl()
	dis := t.Disabled()
	accent := th.Accent
	if dis {
		accent = Mix(th.Accent, th.Window, 0.55)
	}
	border := th.BorderStrong
	if t.hovered && !dis {
		border = th.Accent
	}
	switch t.kind {
	case kindCheck:
		if t.mixed {
			paintCheck(p, box, CheckMixed, dis)
		} else if t.checked {
			p.FillRound(box, 3, accent)
			p.Check(box.Inset(1), 2, th.AccentText)
		} else {
			p.FillRound(box, 3, th.Field)
			p.StrokeRound(box, 3, 1, border)
		}
	case kindRadio:
		cx, cy := box.X+s/2, box.Y+s/2
		if t.checked {
			p.FillCircle(cx, cy, s/2, accent)
			p.FillCircle(cx, cy, s/2-5, th.AccentText)
		} else {
			p.FillCircle(cx, cy, s/2, th.Field)
			p.StrokeCircle(cx, cy, s/2, 1, border)
		}
	case kindSwitch:
		track := th.BorderStrong
		if t.checked {
			track = accent
		} else if dis {
			track = Mix(track, th.Window, 0.5)
		}
		p.FillRound(box, s/2, track)
		kx := box.X + s/2
		if t.checked != rtl {
			kx = box.X + iw - s/2
		}
		p.FillCircle(kx, box.Y+s/2, s/2-2, gfx.RGB(255, 255, 255))
	}
	if t.text != "" {
		l := t.layout()
		col := th.Text
		if dis {
			col = th.TextDisabled
		}
		x := iw + 8
		if rtl {
			x = t.rect.W - x - l.Width
		}
		p.DrawLayout(l, x, (t.rect.H-l.Height)/2, col)
	}
	if t.focused && t.Root().WindowFocused() {
		rad := 3.0
		if t.kind != kindCheck {
			rad = s / 2
		}
		p.FocusRing(box, rad)
	}
}

// Event activates the toggle on a left click or on Space.
func (t *toggle) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerDown:
			return e.Button == window.ButtonLeft
		case PointerUp:
			if e.Button == window.ButtonLeft && contains(t.Bounds(), e.Pos) {
				t.onClick()
			}
			return true
		}
	case *KeyEvent:
		if e.Key == window.KeySpace {
			if e.Pressed && !e.Repeat {
				t.onClick()
			}
			return true
		}
	}
	return false
}

// Checkbox is a box that toggles between checked and unchecked. The
// app can also show it partly checked (SetState), as the box over a
// list of which only some are chosen. Make one with NewCheckbox; the
// zero Checkbox is not usable.
type Checkbox struct {
	toggle
	// OnChange, if set, is called when the user toggles the box (click,
	// Space, assistive technology). SetChecked does not call it.
	OnChange func(checked bool)

	bound bindSlot[bool] // BindChecked
}

// NewCheckbox returns an unchecked checkbox with a label.
func NewCheckbox(label string, onChange func(bool)) *Checkbox {
	c := &Checkbox{OnChange: onChange}
	c.init(kindCheck, label)
	c.onClick = func() { c.SetChecked(!c.checked); c.notify() }
	return c
}

func (c *Checkbox) notify() {
	c.bound.report(c.checked, c.Checked, func(on bool) {
		if c.OnChange != nil {
			c.OnChange(on)
		}
	})
}

// Checked reports whether the box is checked. A partly checked box
// is not (see State).
func (c *Checkbox) Checked() bool { return c.checked }

// SetChecked checks or unchecks the box without calling OnChange.
func (c *Checkbox) SetChecked(v bool) {
	if v != c.checked || c.mixed {
		c.checked, c.mixed = v, false
		c.Invalidate()
	}
}

// State returns CheckOff, CheckOn or, for a partly checked box,
// CheckMixed.
//
// Experimental: new in 1.5, may change in a minor release.
func (c *Checkbox) State() CheckState {
	switch {
	case c.mixed:
		return CheckMixed
	case c.checked:
		return CheckOn
	}
	return CheckOff
}

// SetState sets the box to CheckOff, CheckOn or CheckMixed without
// calling OnChange; another value is ignored. Only the app makes a box
// partly checked: the user's click on one checks it, as in a checkable
// Tree, and OnChange hears true. A Value bound with BindChecked holds
// only checked or not, so SetState leaves it as it is, and its next
// change replaces the state.
//
// Experimental: new in 1.5, may change in a minor release.
func (c *Checkbox) SetState(s CheckState) {
	switch s {
	case CheckOff, CheckOn:
		c.SetChecked(s == CheckOn)
	case CheckMixed:
		if !c.mixed {
			c.checked, c.mixed = false, true
			c.Invalidate()
		}
	}
}

// BindChecked keeps the box's state and v in step until unbind: the box
// shows v's value now and whenever it changes, and the user's toggles
// set v before OnChange is called. Binding again (or BindChecked(nil))
// ends the previous binding. See Bind.
func (c *Checkbox) BindChecked(v *Value[bool]) (unbind func()) {
	return c.bound.bind(v, c.SetChecked)
}

// Switch is an on/off toggle drawn as a sliding switch. Make one with
// NewSwitch; the zero Switch is not usable.
type Switch struct {
	toggle
	// OnChange, if set, is called when the user toggles the switch
	// (click, Space, assistive technology). SetOn does not call it.
	OnChange func(on bool)

	bound bindSlot[bool] // BindOn
}

// NewSwitch returns a switch that is off.
func NewSwitch(label string, onChange func(bool)) *Switch {
	s := &Switch{OnChange: onChange}
	s.init(kindSwitch, label)
	s.onClick = func() {
		s.SetOn(!s.checked)
		s.bound.report(s.checked, s.On, func(on bool) {
			if s.OnChange != nil {
				s.OnChange(on)
			}
		})
	}
	return s
}

// On reports the state.
func (s *Switch) On() bool { return s.checked }

// SetOn sets the state without calling OnChange.
func (s *Switch) SetOn(v bool) {
	if v != s.checked {
		s.checked = v
		s.Invalidate()
	}
}

// BindOn keeps the switch's state and v in step until unbind: the
// switch shows v's value now and whenever it changes, and the user's
// toggles set v before OnChange is called. Binding again (or
// BindOn(nil)) ends the previous binding. See Bind.
func (s *Switch) BindOn(v *Value[bool]) (unbind func()) {
	return s.bound.bind(v, s.SetOn)
}

// RadioGroup ties Radios together so that one at a time is selected.
//
// For the keyboard the group is one Tab stop: Tab lands on the radio
// that already has the focus, else the checked one, else the group's
// first. The arrow keys (Down and Right forward, Up and Left back, with
// wrap-around) move the focus to the next radio that can take it,
// skipping hidden, disabled and zero-size ones, and select it, calling
// OnChange. A zero RadioGroup selects the first radio added to it;
// NewRadioGroup starts with none selected.
//
// Make one with NewRadioGroup and its radios with NewRadio.
type RadioGroup struct {
	radios   []*Radio
	selected int
	// OnChange, if set, is called with the index the user selects
	// (click, arrow keys, assistive technology). Select does not call
	// it.
	OnChange func(index int)

	bound bindSlot[int] // BindSelected
}

// NewRadioGroup returns a group with nothing selected.
func NewRadioGroup(onChange func(int)) *RadioGroup {
	return &RadioGroup{selected: -1, OnChange: onChange}
}

// Selected returns the selected index, or -1.
func (g *RadioGroup) Selected() int { return g.selected }

// Select selects radio i without calling OnChange (-1 clears).
func (g *RadioGroup) Select(i int) {
	if i < -1 {
		return
	}
	g.selected = i
	for k, r := range g.radios {
		if r.checked != (k == i) {
			r.checked = k == i
			r.Invalidate()
		}
	}
}

// BindSelected keeps the group's selected index and v in step until
// unbind: the group selects v's value now and whenever it changes (-1
// for none, as Select), and the user's choices set v before OnChange is
// called. Binding again (or BindSelected(nil)) ends the previous
// binding. See Bind.
func (g *RadioGroup) BindSelected(v *Value[int]) (unbind func()) {
	return g.bound.bind(v, g.Select)
}

// Radio is one option of a RadioGroup, made by RadioGroup.NewRadio.
// Down and Right move to the next radio, Up and Left to the previous,
// wrapping at the ends.
type Radio struct {
	toggle
	group *RadioGroup
	index int
}

// NewRadio returns a radio button added to g.
func (g *RadioGroup) NewRadio(label string) *Radio {
	r := &Radio{group: g, index: len(g.radios)}
	r.init(kindRadio, label)
	r.onClick = func() {
		if g.selected != r.index {
			g.Select(r.index)
			g.bound.report(r.index, g.Selected, func(i int) {
				if g.OnChange != nil {
					g.OnChange(i)
				}
			})
		}
	}
	r.checked = r.index == g.selected
	g.radios = append(g.radios, r)
	return r
}

// Checked reports whether this radio is the selected one.
func (r *Radio) Checked() bool { return r.checked }

// Event adds arrow keys, which move the selection within the group:
// Down and Right to the next radio, Up and Left to the previous. In a
// right-to-left subtree Left and Right swap, following the mirrored row.
func (r *Radio) Event(e Event) bool {
	if k, ok := e.(*KeyEvent); ok && k.Pressed && !commandMods(k) {
		d := 0
		switch r.visualKey(k.Key) {
		case window.KeyDown, window.KeyRight:
			d = 1
		case window.KeyUp, window.KeyLeft:
			d = -1
		}
		if d != 0 {
			g := r.group
			n := len(g.radios)
			for i, k := (r.index+d+n)%n, 0; k < n; i, k = (i+d+n)%n, k+1 {
				if o := g.radios[i]; canFocus(o, r.Root()) && !o.rect.Empty() {
					o.Focus()
					o.onClick()
					break
				}
			}
			return true
		}
	}
	return r.toggle.Event(e)
}

// PaintsHover reports that the widget paints its hover state.
func (t *toggle) PaintsHover() bool { return true }
