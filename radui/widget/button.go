package widget

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// ButtonKind selects a button's look.
type ButtonKind uint8

const (
	ButtonNormal  ButtonKind = iota // bordered, neutral
	ButtonPrimary                   // filled with the accent color: the default action
	ButtonFlat                      // no border until hovered: toolbars
	ButtonDanger                    // destructive actions
	// ButtonWarning is filled with the theme's Warning colour (amber):
	// an action that needs attention, such as saving unsaved changes.
	// The label is dark or light, whichever reads better on it.
	ButtonWarning
)

// Button runs OnClick when clicked, or activated with Space or Enter
// while focused (on the key's release). A disabled button does nothing.
// Make one with NewButton, NewPrimaryButton or NewIconButton: a Button
// literal is not focusable.
type Button struct {
	Base
	text    string
	Kind    ButtonKind // the look
	OnClick func()     // runs on activation, if set
	// Icon, if set, is drawn before the text in a square of the text
	// height, in the text color. With no text the button is square:
	// see NewIconButton.
	Icon Icon

	keyDown bool
	lay     *text.Layout
	act     *Action // the action the button shows (Action.Button), or nil
	actTool bool    // made by Action.ToolButton

	// A menu arrow at the end of the face (MenuButton, SplitButton).
	arrow   bool // the face ends in a menu arrow
	split   bool // the end is a part of its own, after a divider (SplitButton)
	endDown bool // a pointer press began on the end part (SplitButton)
	endOpen bool // its menu shows: the end, or the whole face, is drawn pressed
}

// NewButton returns a normal button.
func NewButton(label string, onClick func()) *Button {
	b := &Button{text: label, OnClick: onClick}
	b.SetFocusable(true)
	return b
}

// NewPrimaryButton returns an accent-colored button.
func NewPrimaryButton(label string, onClick func()) *Button {
	b := NewButton(label, onClick)
	b.Kind = ButtonPrimary
	return b
}

// Text returns the label.
func (b *Button) Text() string { return b.text }

// SetText changes the label.
func (b *Button) SetText(s string) {
	if s != b.text {
		b.text = s
		b.lay = nil
		b.Relayout()
		b.Invalidate()
	}
}

func (b *Button) layout() *text.Layout {
	if b.lay == nil {
		b.lay = b.Theme().Body().Layout(b.text, text.Options{})
	}
	return b.lay
}

// ThemeChanged drops the cached label layout.
func (b *Button) ThemeChanged() { b.lay = nil }

// Measure returns the label size plus padding, at least the theme's
// control height tall.
func (b *Button) Measure(c Constraints) Size {
	t := b.Theme()
	l := b.layout()
	w := l.Width + 2*t.Padding + 6
	if b.Icon != nil {
		w += l.Height + 6
		if b.text == "" {
			w = t.ControlHeight
		}
	}
	w = max(w, t.ControlHeight)
	if b.arrow {
		w += b.arrowW(t)
	}
	return c.Clamp(Size{w, max(t.ControlHeight, l.Height+8)})
}

// Overflows is true: the focus ring is drawn outside.
func (b *Button) Overflows() bool { return true }

// Paint draws the face, border, label and focus ring.
func (b *Button) Paint(p *Painter) { b.paintIn(p, b.Bounds()) }

// paintIn is Paint in r, part of the button's bounds (a Dropdown keeps
// room under it for a message).
func (b *Button) paintIn(p *Painter, r gfx.Rect) {
	t := p.Theme
	down := (b.pressed && b.hovered && !b.endDown) || b.keyDown || b.actionOn() || (b.endOpen && !b.split)
	face, fg, border := t.Control, t.Text, t.BorderStrong
	switch b.Kind {
	case ButtonPrimary, ButtonDanger, ButtonWarning:
		face, fg = t.Accent, t.AccentText
		switch b.Kind {
		case ButtonDanger:
			face = t.Danger
		case ButtonWarning:
			face = t.Warning
			fg = textOn(face)
		}
		border = gfx.Color{}
		if down {
			face = Mix(face, gfx.RGB(0, 0, 0), 0.18)
		} else if b.hovered {
			face = Mix(face, gfx.RGB(255, 255, 255), 0.1)
		}
	case ButtonFlat:
		face, border = gfx.Color{}, gfx.Color{}
		if down {
			face = t.ControlPress
		} else if b.hovered {
			face = t.ControlHover
		}
	default:
		if down {
			face = t.ControlPress
		} else if b.hovered {
			face = t.ControlHover
		}
	}
	if b.Disabled() {
		fg = t.TextDisabled
		if b.Kind == ButtonPrimary || b.Kind == ButtonDanger || b.Kind == ButtonWarning {
			on := t.AccentText
			if b.Kind == ButtonWarning {
				on = textOn(t.Warning)
			}
			face = Mix(face, t.Window, 0.55)
			fg = Mix(on, face, 0.3)
		}
	}
	if b.Kind != ButtonFlat && !down && !b.Disabled() {
		p.FillRound(gfx.Rect{X: r.X, Y: r.Y + 1, W: r.W, H: r.H}, t.Radius, t.Shadow.WithAlpha(t.Shadow.A/4))
	}
	p.FillRound(r, t.Radius, face)
	// The label is centred in the face less the arrow's room at the end.
	cw, cx := r.W, 0.0
	if b.arrow {
		aw := min(b.arrowW(t), r.W)
		end := gfx.Rect{X: r.X + r.W - aw, Y: r.Y, W: aw, H: r.H}
		cw -= aw
		if b.rtl() {
			end.X, cx = r.X, aw
		}
		if b.split {
			if (b.endDown && b.pressed && b.hovered) || b.endOpen {
				p.Save()
				p.Clip(end)
				p.FillRound(r, t.Radius, b.pressFace(t))
				p.Restore()
			}
			dx := end.X
			if b.rtl() {
				dx = end.X + end.W
			}
			p.Line(dx, r.Y+4, dx, r.Y+r.H-4, 1, Mix(fg, face, 0.6))
		}
		p.Chevron(end.X+end.W/2, r.Y+r.H/2, 8, 1, 1.5, fg)
	}
	if border.A > 0 {
		p.StrokeRound(r, t.Radius, t.BorderWidth, border)
	}
	l := b.layout()
	x := cx + (cw-l.Width)/2
	if b.Icon != nil {
		is := l.Height
		total := is
		if b.text != "" {
			total += 6 + l.Width
		}
		ix := cx + (cw-total)/2
		x = ix + is + 6
		if b.rtl() {
			// The icon goes at the start, the right; it is not flipped.
			x, ix = ix, ix+total-is
		}
		b.Icon(p, gfx.Rect{X: ix, Y: (r.H - is) / 2, W: is, H: is}, fg)
	}
	if b.text != "" {
		p.DrawLayout(l, x, (r.H-l.Height)/2, fg)
	}
	if b.focused && b.Root().WindowFocused() {
		p.FocusRing(r, t.Radius)
	}
}

// arrowW is the width of the menu arrow's part at the end of a
// MenuButton or SplitButton.
func (b *Button) arrowW(t *Theme) float64 {
	if b.split {
		return t.ControlHeight - 4
	}
	return 18
}

// pressFace is the face colour of the pressed button, for the pressed
// arrow part of a SplitButton.
func (b *Button) pressFace(t *Theme) gfx.Color {
	switch b.Kind {
	case ButtonPrimary:
		return Mix(t.Accent, gfx.RGB(0, 0, 0), 0.18)
	case ButtonDanger:
		return Mix(t.Danger, gfx.RGB(0, 0, 0), 0.18)
	case ButtonWarning:
		return Mix(t.Warning, gfx.RGB(0, 0, 0), 0.18)
	}
	return t.ControlPress
}

// Event handles clicks and Space/Enter.
func (b *Button) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerDown:
			if e.Button == window.ButtonLeft {
				return true
			}
		case PointerUp:
			if e.Button == window.ButtonLeft && contains(b.Bounds(), e.Pos) {
				b.click()
			}
			return true
		case PointerMove:
			if b.pressed {
				b.Invalidate() // pressed look follows the pointer in and out
			}
		}
	case *KeyEvent:
		if e.Key == window.KeySpace || e.Key == window.KeyEnter || e.Key == window.KeyKPEnter {
			if e.Pressed && !e.Repeat {
				b.keyDown = true
				b.Invalidate()
			} else if !e.Pressed && b.keyDown {
				b.keyDown = false
				b.Invalidate()
				b.click()
			}
			return true
		}
	case *FocusEvent:
		if !e.Focused {
			b.keyDown = false
		}
	}
	return false
}

func (b *Button) click() {
	if b.OnClick != nil && !b.Disabled() {
		b.OnClick()
	}
}

// Click runs OnClick as if the button were clicked. It does nothing
// when OnClick is nil or the button is disabled.
func (b *Button) Click() { b.click() }

// PaintsHover reports that the widget paints its hover state.
func (b *Button) PaintsHover() bool { return true }

// textOn returns near-black or white, whichever has the higher WCAG
// contrast on c.
func textOn(c gfx.Color) gfx.Color {
	lin := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	l := 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
	const dark = 0.007 // relative luminance of RGB(20, 20, 20)
	if (l+0.05)/(dark+0.05) > 1.05/(l+0.05) {
		return gfx.RGB(20, 20, 20)
	}
	return gfx.RGB(255, 255, 255)
}
