package widget

import (
	"math"

	"git.radon.win/radon/radgo/radlib/image/colorspace"
	"git.radon.win/radon/radgo/radlib/intl/message"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// ColorPicker edits a colour: a saturation and brightness square, hue
// and opacity sliders, a text field that takes any CSS colour (#hex,
// rgb(), hsl(), oklch(), names) and an optional row of swatches. Each
// part takes the keyboard focus in turn (Tab), and the square and
// sliders move with the arrow keys.
//
// The colour is kept as HSV, so the hue survives dragging to grey or
// black and back.
//
// Make one with NewColorPicker; the zero ColorPicker is not usable.
type ColorPicker struct {
	Base
	// OnChange is called as the user changes the colour, also while
	// dragging. SetColor and SetHSV do not call it.
	OnChange func(c gfx.Color)

	bound    bindSlot[gfx.Color] // BindColor
	hsv      colorspace.HSV
	plane    *colorPlane
	hue      *colorSlider
	alpha    *colorSlider
	field    *TextField
	swatches *swatchGrid
	noAlpha  bool
	setting  bool // the field is being updated from the colour
}

// NewColorPicker returns a picker showing c.
func NewColorPicker(c gfx.Color, onChange func(c gfx.Color)) *ColorPicker {
	p := &ColorPicker{OnChange: onChange}
	p.plane = &colorPlane{p: p}
	p.plane.SetFocusable(true)
	p.hue = &colorSlider{p: p, hue: true}
	p.hue.SetFocusable(true)
	p.alpha = &colorSlider{p: p}
	p.alpha.SetFocusable(true)
	p.field = NewTextField("#rrggbb")
	p.field.OnChange = p.typed
	p.field.OnSubmit = func(string) { p.showHex() }
	p.swatches = &swatchGrid{p: p, hover: -1}
	p.swatches.SetHidden(true)
	p.SetChildren(p.plane, p.hue, p.alpha, p.field, p.swatches)
	p.stringsChanged()
	p.setColor(c, false)
	p.field.focusHook = func(focused bool) {
		if !focused {
			p.showHex() // text that is no colour does not stay
		}
	}
	return p
}

// stringsChanged names the parts from the Root's Strings.
func (p *ColorPicker) stringsChanged() {
	str := stringsOf(p)
	p.plane.Label, p.hue.Label = str.SaturationBrightness, str.Hue
	p.alpha.Label, p.field.Label = str.Opacity, str.Colour
}

// Color returns the colour.
func (p *ColorPicker) Color() gfx.Color {
	n := p.hsv.RGB().NRGBA()
	return gfx.RGBA(n.R, n.G, n.B, n.A)
}

// SetColor shows c without calling OnChange.
func (p *ColorPicker) SetColor(c gfx.Color) { p.setColor(c, false) }

// BindColor keeps the colour and v in step until unbind: the picker
// shows v's colour now and whenever it changes (as SetColor; a colour
// equal to the one shown leaves the hue of a grey alone), and the
// user's changes set v before OnChange is called. Binding again (or
// BindColor(nil)) ends the previous binding. See Bind.
func (p *ColorPicker) BindColor(v *Value[gfx.Color]) (unbind func()) {
	return p.bound.bind(v, func(c gfx.Color) {
		if p.Color() != c {
			p.SetColor(c)
		}
	})
}

// HSV returns the colour as hue (degrees), saturation, value and alpha.
func (p *ColorPicker) HSV() colorspace.HSV { return p.hsv }

// SetHSV shows a colour given as HSV without calling OnChange.
func (p *ColorPicker) SetHSV(h colorspace.HSV) { p.setHSV(h, false) }

// SetAlphaEnabled shows or hides the opacity slider. Without it,
// colours are made opaque.
func (p *ColorPicker) SetAlphaEnabled(on bool) {
	p.noAlpha = !on
	p.alpha.SetHidden(!on)
	if !on && p.hsv.Alpha < 1 {
		h := p.hsv
		h.Alpha = 1
		p.setHSV(h, false)
	}
	p.Relayout()
}

// SetSwatches sets the preset colours shown under the field; nil hides
// the row.
func (p *ColorPicker) SetSwatches(cs []gfx.Color) {
	p.swatches.colors = cs
	p.swatches.SetHidden(len(cs) == 0)
	p.Relayout()
}

func (p *ColorPicker) setColor(c gfx.Color, notify bool) {
	h := toRGB(c).HSV()
	// Greys and black have no hue (or saturation): keep the current one.
	if h.S == 0 || h.V == 0 {
		h.H = p.hsv.H
	}
	if h.V == 0 {
		h.S = p.hsv.S
	}
	p.setHSV(h, notify)
}

func (p *ColorPicker) setHSV(h colorspace.HSV, notify bool) {
	h.H = math.Mod(math.Mod(h.H, 360)+360, 360)
	h.S, h.V, h.Alpha = clamp(h.S, 0, 1), clamp(h.V, 0, 1), clamp(h.Alpha, 0, 1)
	if p.noAlpha {
		h.Alpha = 1
	}
	// A NaN component keeps the current one, so a NaN never reaches
	// the stored colour (radui-go issue #177).
	if math.IsNaN(h.H) {
		h.H = 0
	}
	if math.IsNaN(h.S) {
		h.S = p.hsv.S
	}
	if math.IsNaN(h.V) {
		h.V = p.hsv.V
	}
	if math.IsNaN(h.Alpha) {
		h.Alpha = p.hsv.Alpha
	}
	if h == p.hsv && p.field.Text() != "" {
		return
	}
	old := p.Color()
	p.hsv = h
	p.plane.Invalidate()
	p.hue.Invalidate()
	p.alpha.Invalidate()
	p.swatches.Invalidate()
	p.Invalidate()
	if !p.field.Focused() {
		p.showHex()
	}
	if notify && p.Color() != old {
		p.bound.report(p.Color(), p.Color, func(c gfx.Color) {
			if p.OnChange != nil {
				p.OnChange(c)
			}
		})
	}
}

// showHex writes the colour into the field.
func (p *ColorPicker) showHex() {
	c := p.Color()
	s := toRGB(c).Hex()
	if p.field.Text() != s {
		p.setting = true
		p.field.SetText(s)
		p.setting = false
	}
}

// typed applies the field's text once it parses as a colour.
func (p *ColorPicker) typed(s string) {
	if p.setting {
		return
	}
	c, err := colorspace.Parse(s)
	if err != nil {
		return
	}
	n := c.MapToGamut().NRGBA()
	p.setColor(gfx.RGBA(n.R, n.G, n.B, n.A), true)
}

// toRGB converts a gfx colour for colorspace.
func toRGB(c gfx.Color) colorspace.RGB {
	return colorspace.RGB{R: float64(c.R) / 255, G: float64(c.G) / 255, B: float64(c.B) / 255, Alpha: float64(c.A) / 255}
}

const (
	colorPlaneH  = 150.0
	colorSliderH = 16.0
	colorPreview = 38.0
	swatchSize   = 20.0
)

// Measure returns the size the ColorPicker wants within c (Widget).
func (p *ColorPicker) Measure(c Constraints) Size {
	th := p.Theme()
	w := max(c.MinW, 232)
	if c.MaxW > 0 && w > c.MaxW {
		w = c.MaxW
	}
	h := colorPlaneH + th.Spacing + colorPreview + th.Spacing + th.ControlHeight
	if !p.swatches.Hidden() {
		h += th.Spacing + p.swatches.height(w)
	}
	return c.Clamp(Size{w, h})
}

// Arrange places the ColorPicker's children in its bounds (Widget).
func (p *ColorPicker) Arrange() {
	th := p.Theme()
	w := p.rect.W
	p.plane.SetRect(gfx.Rect{W: w, H: colorPlaneH})
	y := colorPlaneH + th.Spacing
	sx := colorPreview + th.Spacing
	sw := w - sx
	if p.noAlpha {
		p.hue.SetRect(gfx.Rect{X: sx, Y: y + (colorPreview-colorSliderH)/2, W: sw, H: colorSliderH})
	} else {
		gap := colorPreview - 2*colorSliderH
		p.hue.SetRect(gfx.Rect{X: sx, Y: y, W: sw, H: colorSliderH})
		p.alpha.SetRect(gfx.Rect{X: sx, Y: y + colorSliderH + gap, W: sw, H: colorSliderH})
	}
	y += colorPreview + th.Spacing
	p.field.SetRect(gfx.Rect{Y: y, W: w, H: th.ControlHeight})
	y += th.ControlHeight + th.Spacing
	p.swatches.SetRect(gfx.Rect{Y: y, W: w, H: p.swatches.height(w)})
}

// Paint draws the preview swatch: the colour over a checkerboard.
func (p *ColorPicker) Paint(pt *Painter) {
	th := pt.Theme
	y := colorPlaneH + th.Spacing
	r := gfx.Rect{Y: y, W: colorPreview, H: colorPreview}
	c := p.Color()
	if c.A < 255 {
		pt.Checkerboard(r, colorPreview/2, 6)
	}
	pt.FillRound(r, colorPreview/2, c)
	pt.StrokeRound(r, colorPreview/2, 1, th.Border)
}

// colorPlane is the saturation (x) and value (y) square.
type colorPlane struct {
	Base
	p *ColorPicker
}

// Overflows reports true: the focus ring and handle are drawn past the plane's
// bounds.
func (c *colorPlane) Overflows() bool { return true }

// Paint draws the hue's saturation/value gradient and the position handle.
func (c *colorPlane) Paint(pt *Painter) {
	th := pt.Theme
	r := c.Bounds()
	h := c.p.hsv
	pure := colorspace.HSV{H: h.H, S: 1, V: 1, Alpha: 1}.RGB().NRGBA()
	rad := th.Radius
	pt.FillRoundPaint(r, rad, gfx.LinearGradient{
		Start: gfx.Point{X: r.X, Y: 0}, End: gfx.Point{X: r.X + r.W, Y: 0},
		Stops: []gfx.Stop{{Offset: 0, Color: gfx.RGB(255, 255, 255)}, {Offset: 1, Color: gfx.RGB(pure.R, pure.G, pure.B)}},
	})
	pt.FillRoundPaint(r, rad, gfx.LinearGradient{
		Start: gfx.Point{X: 0, Y: r.Y}, End: gfx.Point{X: 0, Y: r.Y + r.H},
		Stops: []gfx.Stop{{Offset: 0, Color: gfx.RGBA(0, 0, 0, 0)}, {Offset: 1, Color: gfx.RGB(0, 0, 0)}}, Dither: true,
	})
	pt.StrokeRound(r, rad, 1, th.Border.WithAlpha(th.Border.A/2))
	x, y := r.X+h.S*r.W, r.Y+(1-h.V)*r.H
	col := c.p.Color()
	col.A = 255
	pt.FillCircle(x, y, 7, col)
	pt.StrokeCircle(x, y, 8, 2, gfx.RGB(255, 255, 255))
	pt.StrokeCircle(x, y, 9, 1, gfx.RGBA(0, 0, 0, 90))
	if c.focused && c.Root().WindowFocused() {
		pt.StrokeCircle(x, y, 9+th.FocusWidth, th.FocusWidth, th.Accent.WithAlpha(170))
	}
}

func (c *colorPlane) set(pos gfx.Point) {
	r := c.Bounds()
	h := c.p.hsv
	// The last pixel row and column reach the ends.
	h.S = clamp(pos.X/max(r.W-1, 1), 0, 1)
	h.V = clamp(1-pos.Y/max(r.H-1, 1), 0, 1)
	c.p.setHSV(h, true)
}

// Event picks a saturation and value from pointer presses and drags, and
// nudges them with the arrow keys (Shift for larger steps).
func (c *colorPlane) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerDown:
			if e.Button != window.ButtonLeft {
				return false
			}
			c.set(e.Pos)
			return true
		case PointerMove:
			if c.pressed {
				c.set(e.Pos)
				return true
			}
		case PointerUp:
			return true
		}
	case *KeyEvent:
		if !e.Pressed || commandMods(e) {
			return false
		}
		step := 0.01
		if e.Mods.Has(window.ModShift) {
			step = 0.1
		}
		h := c.p.hsv
		switch e.Key {
		case window.KeyLeft:
			h.S -= step
		case window.KeyRight:
			h.S += step
		case window.KeyUp:
			h.V += step
		case window.KeyDown:
			h.V -= step
		default:
			return false
		}
		c.p.setHSV(h, true)
		return true
	}
	return false
}

// Access describes the square as a slider over saturation; its
// description gives both values.
func (c *colorPlane) Access(ac *AccessContext) {
	h := c.p.hsv
	ac.Node.Role = a11y.RoleSlider
	ac.Node.Value = &a11y.Value{Min: 0, Max: 100, Step: 1, Now: math.Round(h.S * 100)}
	ac.Node.Description = formatString(c, func(s *Strings) string { return s.SaturationBrightnessValue },
		message.Args{"saturation": math.Round(h.S*100) / 100, "brightness": math.Round(h.V*100) / 100})
	ac.Node.Actions = []a11y.Action{a11y.Increment, a11y.Decrement}
}

// AccessRequest changes saturation. A value that is NaN is refused.
func (c *colorPlane) AccessRequest(key int, r a11y.Request) bool {
	if key != -1 {
		return false
	}
	h := c.p.hsv
	switch {
	case r.Kind == a11y.SetValue && math.IsNaN(r.Number):
		return false // radui-go issue #177
	case r.Kind == a11y.SetValue:
		h.S = r.Number / 100
	case r.Kind == a11y.DoAction && r.Action == a11y.Increment:
		h.S += 0.01
	case r.Kind == a11y.DoAction && r.Action == a11y.Decrement:
		h.S -= 0.01
	default:
		return false
	}
	c.p.setHSV(h, true)
	return true
}

// colorSlider is the hue or opacity strip.
type colorSlider struct {
	Base
	p   *ColorPicker
	hue bool
}

func (s *colorSlider) value() float64 {
	if s.hue {
		return s.p.hsv.H / 360
	}
	return s.p.hsv.Alpha
}

func (s *colorSlider) set(v float64) {
	h := s.p.hsv
	if s.hue {
		h.H = clamp(v, 0, 1) * 359.999
	} else {
		h.Alpha = clamp(v, 0, 1)
	}
	s.p.setHSV(h, true)
}

// Overflows reports true: the focus ring and handle are drawn past the
// slider's bounds.
func (s *colorSlider) Overflows() bool { return true }

// Paint draws the slider's track (hue spectrum or alpha ramp) and its thumb.
func (s *colorSlider) Paint(pt *Painter) {
	th := pt.Theme
	r := s.Bounds()
	rad := r.H / 2
	var stops []gfx.Stop
	if s.hue {
		for i := 0; i <= 6; i++ {
			n := colorspace.HSV{H: float64(i) * 60, S: 1, V: 1, Alpha: 1}.RGB().NRGBA()
			stops = append(stops, gfx.Stop{Offset: float64(i) / 6, Color: gfx.RGB(n.R, n.G, n.B)})
		}
	} else {
		pt.Checkerboard(r, rad, r.H/2)
		c := s.p.Color()
		stops = []gfx.Stop{{Offset: 0, Color: c.WithAlpha(0)}, {Offset: 1, Color: c.WithAlpha(255)}}
	}
	g0, g1 := r.X+rad, r.X+r.W-rad
	if s.rtl() {
		g0, g1 = g1, g0 // Min is at the right, as in Slider
	}
	pt.FillRoundPaint(r, rad, gfx.LinearGradient{Start: gfx.Point{X: g0, Y: 0}, End: gfx.Point{X: g1, Y: 0}, Stops: stops})
	pt.StrokeRound(r, rad, 1, th.Border.WithAlpha(th.Border.A/2))
	x := rad + s.value()*(r.W-2*rad)
	if s.rtl() {
		x = r.W - x
	}
	cy := r.H / 2
	var knob gfx.Color
	if s.hue {
		n := colorspace.HSV{H: s.p.hsv.H, S: 1, V: 1, Alpha: 1}.RGB().NRGBA()
		knob = gfx.RGB(n.R, n.G, n.B)
	} else {
		knob = s.p.Color()
	}
	pt.FillCircle(x, cy, rad+1, gfx.RGB(255, 255, 255))
	pt.FillCircle(x, cy, rad-2, knob)
	pt.StrokeCircle(x, cy, rad+2, 1, gfx.RGBA(0, 0, 0, 90))
	if s.focused && s.Root().WindowFocused() {
		pt.StrokeCircle(x, cy, rad+2+th.FocusWidth, th.FocusWidth, th.Accent.WithAlpha(170))
	}
}

func (s *colorSlider) at(x float64) float64 {
	rad := s.rect.H / 2
	w := s.rect.W - 2*rad
	if w <= 0 {
		return 0
	}
	f := (x - rad) / w
	if s.rtl() {
		f = 1 - f
	}
	return f
}

func (s *colorSlider) step() float64 {
	if s.hue {
		return 1.0 / 360
	}
	return 0.01
}

// Event sets the slider value from pointer presses and drags, and steps it
// with the arrow keys.
func (s *colorSlider) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerDown:
			if e.Button != window.ButtonLeft {
				return false
			}
			s.set(s.at(e.Pos.X))
			return true
		case PointerMove:
			if s.pressed {
				s.set(s.at(e.Pos.X))
				return true
			}
		case PointerUp:
			return true
		}
	case *KeyEvent:
		if !e.Pressed || commandMods(e) {
			return false
		}
		st := s.step()
		if e.Mods.Has(window.ModShift) {
			st *= 10
		}
		v := s.value()
		switch s.visualKey(e.Key) { // right to left, Left raises (as Slider)
		case window.KeyRight, window.KeyUp:
			v += st
		case window.KeyLeft, window.KeyDown:
			v -= st
		case window.KeyPageUp:
			v += 10 * s.step()
		case window.KeyPageDown:
			v -= 10 * s.step()
		case window.KeyHome:
			v = 0
		case window.KeyEnd:
			v = 1
		default:
			return false
		}
		s.set(v)
		return true
	}
	return false
}

// Access describes the strip as a slider in degrees or percent.
func (s *colorSlider) Access(ac *AccessContext) {
	ac.Node.Role = a11y.RoleSlider
	ac.Node.States |= a11y.Horizontal
	if s.hue {
		ac.Node.Value = &a11y.Value{Min: 0, Max: 360, Step: 1, Now: math.Round(s.p.hsv.H)}
	} else {
		ac.Node.Value = &a11y.Value{Min: 0, Max: 100, Step: 1, Now: math.Round(s.p.hsv.Alpha * 100)}
	}
	ac.Node.Actions = []a11y.Action{a11y.Increment, a11y.Decrement}
}

// AccessRequest sets or steps the value. A value that is NaN is refused.
func (s *colorSlider) AccessRequest(key int, r a11y.Request) bool {
	if key != -1 {
		return false
	}
	scale := 100.0
	if s.hue {
		scale = 360
	}
	switch {
	case r.Kind == a11y.SetValue && math.IsNaN(r.Number):
		return false // radui-go issue #177
	case r.Kind == a11y.SetValue:
		s.set(r.Number / scale)
	case r.Kind == a11y.DoAction && r.Action == a11y.Increment:
		s.set(s.value() + s.step())
	case r.Kind == a11y.DoAction && r.Action == a11y.Decrement:
		s.set(s.value() - s.step())
	default:
		return false
	}
	return true
}

// swatchGrid is the row (wrapping) of preset colours.
type swatchGrid struct {
	Base
	p      *ColorPicker
	colors []gfx.Color
	hover  int
	cursor int
}

func (g *swatchGrid) perRow(w float64) int {
	n := int((w + 6) / (swatchSize + 6))
	return max(n, 1)
}

func (g *swatchGrid) height(w float64) float64 {
	if len(g.colors) == 0 {
		return 0
	}
	rows := (len(g.colors) + g.perRow(w) - 1) / g.perRow(w)
	return float64(rows)*(swatchSize+6) - 6
}

func (g *swatchGrid) cell(i int) gfx.Rect {
	n := g.perRow(g.rect.W)
	return gfx.Rect{X: float64(i%n) * (swatchSize + 6), Y: float64(i/n) * (swatchSize + 6), W: swatchSize, H: swatchSize}
}

func (g *swatchGrid) at(p gfx.Point) int {
	for i := range g.colors {
		if contains(g.cell(i), p) {
			return i
		}
	}
	return -1
}

// Attached makes the grid focusable.
func (g *swatchGrid) Attached() { g.SetFocusable(true) }

// Overflows reports true: the hover and focus rings are drawn past each
// swatch.
func (g *swatchGrid) Overflows() bool { return true }

// PaintsHover reports true: the grid draws its own hover ring.
func (g *swatchGrid) PaintsHover() bool { return true }

// Paint draws the swatches, marking the current colour, the hovered one and
// the keyboard cursor.
func (g *swatchGrid) Paint(pt *Painter) {
	th := pt.Theme
	cur := g.p.Color()
	for i, c := range g.colors {
		r := g.cell(i)
		if c.A < 255 {
			pt.Checkerboard(r, th.Radius, 5)
		}
		pt.FillRound(r, th.Radius, c)
		pt.StrokeRound(r, th.Radius, 1, th.Border)
		if c == cur {
			pt.StrokeRound(r.Inset(-3), th.Radius+3, 2, th.Text)
		} else if i == g.hover {
			pt.StrokeRound(r.Inset(-3), th.Radius+3, 1, th.BorderStrong)
		}
		if i == g.cursor && g.focused && g.Root().WindowFocused() {
			pt.StrokeRound(r.Inset(-3-th.FocusWidth), th.Radius+3+th.FocusWidth, th.FocusWidth, th.Accent.WithAlpha(170))
		}
	}
}

// Event picks a swatch by pointer click or with the arrow and activation keys.
func (g *swatchGrid) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerMove, PointerEnter:
			if i := g.at(e.Pos); i != g.hover {
				g.hover = i
				g.Invalidate()
			}
		case PointerLeave:
			g.hover = -1
			g.Invalidate()
		case PointerDown:
			return e.Button == window.ButtonLeft
		case PointerUp:
			if i := g.at(e.Pos); i >= 0 && e.Button == window.ButtonLeft {
				g.cursor = i
				g.p.setColor(g.colors[i], true)
			}
			return true
		}
	case *KeyEvent:
		if !e.Pressed || len(g.colors) == 0 || commandMods(e) {
			return false
		}
		g.cursor = max(0, min(g.cursor, len(g.colors)-1)) // the swatches may have changed
		n := g.perRow(g.rect.W)
		switch e.Key {
		case window.KeyLeft:
			g.cursor--
		case window.KeyRight:
			g.cursor++
		case window.KeyUp:
			g.cursor -= n
		case window.KeyDown:
			g.cursor += n
		case window.KeyEnter, window.KeyKPEnter, window.KeySpace:
			g.p.setColor(g.colors[g.cursor], true)
			return true
		default:
			return false
		}
		g.cursor = max(0, min(g.cursor, len(g.colors)-1))
		g.Invalidate()
		return true
	}
	return false
}

// Access lists the swatches as a list of colours named by hex value.
func (g *swatchGrid) Access(ac *AccessContext) {
	ac.Node.Role = a11y.RoleList
	ac.Node.Name = stringsOf(g).Swatches
	cur := g.p.Color()
	for i, c := range g.colors {
		v := ac.Virtual(i, g.cell(i))
		v.Role = a11y.RoleListItem
		v.Name = toRGB(c).Hex()
		v.States |= a11y.Selectable
		if c == cur {
			v.States |= a11y.Selected
		}
		v.Actions = []a11y.Action{a11y.Click}
	}
	if g.cursor < len(g.colors) {
		ac.FocusVirtual(g.cursor)
	}
}

// AccessRequest picks a swatch.
func (g *swatchGrid) AccessRequest(key int, r a11y.Request) bool {
	if key < 0 || key >= len(g.colors) || r.Kind != a11y.DoAction || r.Action != a11y.Click {
		return false
	}
	g.cursor = key
	g.p.setColor(g.colors[key], true)
	return true
}

// ColorButton shows a colour and opens a ColorPicker below it when
// clicked. Configure the picker through Picker; its OnChange belongs to
// the button.
//
// Make one with NewColorButton; the zero ColorButton is not usable.
type ColorButton struct {
	Button
	// OnChange is called as the user changes the colour in the open
	// picker. SetColor does not call it.
	OnChange func(c gfx.Color)
	picker   *ColorPicker
	close    func()
	bound    bindSlot[gfx.Color] // BindColor
}

// NewColorButton returns a button showing c.
func NewColorButton(c gfx.Color, onChange func(c gfx.Color)) *ColorButton {
	b := &ColorButton{OnChange: onChange}
	b.picker = NewColorPicker(c, func(c gfx.Color) {
		b.Invalidate()
		b.bound.report(c, b.Color, func(c gfx.Color) {
			if b.OnChange != nil {
				b.OnChange(c)
			}
		})
	})
	b.SetFocusable(true)
	b.OnClick = b.Open
	return b
}

// Picker returns the picker the button opens.
func (b *ColorButton) Picker() *ColorPicker { return b.picker }

// Color returns the colour.
func (b *ColorButton) Color() gfx.Color { return b.picker.Color() }

// SetColor changes the colour without calling OnChange.
func (b *ColorButton) SetColor(c gfx.Color) {
	b.picker.SetColor(c)
	b.Invalidate()
}

// BindColor keeps the colour and v in step until unbind, as
// ColorPicker.BindColor does: the button shows v's colour now and
// whenever it changes, and the user's changes in its picker set v
// before OnChange is called. Binding again (or BindColor(nil)) ends the
// previous binding. See Bind.
func (b *ColorButton) BindColor(v *Value[gfx.Color]) (unbind func()) {
	return b.bound.bind(v, func(c gfx.Color) {
		if b.Color() != c {
			b.SetColor(c)
		}
	})
}

// Open shows the picker.
func (b *ColorButton) Open() {
	if b.close != nil || b.Root() == nil {
		return
	}
	b.picker.showHex() // drop what was left in the field last time
	b.close = b.ShowPopover(b.picker, window.PopupBelow, func() {
		b.close = nil
		b.Invalidate() // no longer expanded
	})
	b.Invalidate()
}

// IsOpen reports whether the picker is showing.
func (b *ColorButton) IsOpen() bool { return b.close != nil }

// Measure returns the size the ColorButton wants within c (Widget).
func (b *ColorButton) Measure(c Constraints) Size {
	th := b.Theme()
	return c.Clamp(Size{th.ControlHeight + 16, th.ControlHeight})
}

// Paint draws the ColorButton (Widget).
func (b *ColorButton) Paint(p *Painter) {
	saved, savedLay := b.text, b.lay
	b.text, b.lay = "", nil
	b.Button.Paint(p)
	b.text, b.lay = saved, savedLay
	th := p.Theme
	r := b.Bounds().Inset(5)
	c := b.Color()
	if c.A < 255 {
		p.Checkerboard(r, th.Radius-2, 5)
	}
	if b.Disabled() {
		c = Mix(c, th.Window, 0.55)
	}
	p.FillRound(r, th.Radius-2, c)
	p.StrokeRound(r, th.Radius-2, 1, th.Border)
}

// Event handles an input event for the ColorButton and reports whether it used it (Widget).
func (b *ColorButton) Event(e Event) bool {
	if k, ok := e.(*KeyEvent); ok && k.Pressed && k.Key == window.KeyDown && k.Mods.Has(window.ModAlt) {
		b.Open()
		return true
	}
	return b.Button.Event(e)
}

// Access describes the button as one that opens a colour picker, named
// by its colour in hex (such as #1a73e8; with a Label or form label, by
// that, its value the hex), expandable, and expanded while the picker
// shows.
func (b *ColorButton) Access(c *AccessContext) {
	col := b.Color()
	c.Node.Role = a11y.RoleButton
	accessChoice(c, &b.Base, toRGB(col).Hex())
	c.Node.States |= a11y.HasPopup | a11y.Expandable
	if b.close != nil {
		c.Node.States |= a11y.Expanded
	}
	c.Node.Actions = []a11y.Action{a11y.Click}
}

// AccessRequest opens the picker on a click action.
func (b *ColorButton) AccessRequest(key int, r a11y.Request) bool {
	if key == -1 && r.Kind == a11y.DoAction && r.Action == a11y.Click && !b.Disabled() {
		b.Open()
		return true
	}
	return false
}
