package widget

import (
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Toast is a short, non-blocking message shown at the bottom of the
// window, such as "Note deleted" with an Undo action. Show one with
// Root.ShowToast or Base.ShowToast; several stack upwards, newest at
// the bottom. A click on a toast leaves the keyboard where it is, and a
// new toast goes above an open dialog.
type Toast struct {
	// Text is the message.
	Text string
	// Icon, if set, is drawn before the text, in IconColor or, when
	// that is transparent, the toast's text colour.
	Icon      Icon
	IconColor gfx.Color
	// Action, if not empty, adds a button with this label; clicking it
	// runs OnAction and closes the toast.
	Action   string
	OnAction func()
	// Duration is how long the toast stays. Zero means four seconds,
	// longer for long messages; negative means until closed. The time
	// is paused while the pointer is over the toast.
	Duration time.Duration
	// NoClose hides the close button.
	NoClose bool
	// OnClose is called once the toast is gone, however it closed.
	OnClose func()
	// Content, if set, is shown instead of Text and Icon: any widget,
	// for progress bars or richer messages. Screen readers announce
	// Text, or without it the labels in Content.
	Content Widget
}

// ShowToast shows t and returns a function that closes it early.
func (r *Root) ShowToast(t Toast) (close func()) {
	if r.toasts == nil {
		r.toasts = &toastStack{}
		r.toasts.Axis, r.toasts.Gap, r.toasts.Align = Vertical, 8, AlignCenter
	}
	st := r.toasts
	card := newToastCard(t, st)
	st.Add(card)
	if st.layer == nil {
		st.layer = &Layer{Widget: st, Overlay: true, Place: func(s, win Size) gfx.Point {
			return gfx.Point{X: (win.W - s.W) / 2, Y: win.H - s.H - 16}
		}}
		r.Push(st.layer)
	} else {
		r.raiseLayer(st.layer)
	}
	card.startTimer()
	r.Invalidate()
	// With Root.Transitions the card slides up and fades in.
	if r.Transitions {
		rise := toastRise
		card.shift, card.fade = gfx.Point{Y: rise}, 1
		card.arrive.run(&card.Base, transitionLong, EaseOut, func(v float64) {
			card.setShift(gfx.Point{Y: Lerp(rise, 0, v)})
			card.setFade(1 - v)
		})
	}
	return card.close
}

// toastRise is how far a toast slides in from below.
const toastRise = 24.0

// ShowToast shows t in the widget's window, inheriting the widget's
// theme. It does nothing while the widget is not in a window.
func (b *Base) ShowToast(t Toast) (close func()) {
	if b.root == nil {
		return func() {}
	}
	return b.root.ShowToast(t)
}

// toastStack holds the visible toasts in one overlay layer.
type toastStack struct {
	Flex
	layer *Layer
}

// HitTest leaves the room between and beside the cards to what is below.
func (s *toastStack) HitTest(p gfx.Point) bool {
	for _, c := range s.Children() {
		if contains(c.WidgetBase().rect, p) {
			return true
		}
	}
	return false
}

// raiseLayer moves l above a modal layer that was pushed after it, so
// that what it shows next can be seen and clicked.
func (r *Root) raiseLayer(l *Layer) {
	i := slices.Index(r.layers, l)
	if i < 0 || !slices.ContainsFunc(r.layers[i+1:], func(l *Layer) bool { return l.Modal }) {
		return
	}
	r.layers = append(slices.Concat(r.layers[:i], r.layers[i+1:]), l)
	r.needLayout, r.dirty = true, true
	r.damageAll()
	r.updateHover()
}

func (s *toastStack) remove(c *toastCard) {
	kids := s.Children()
	for i, k := range kids {
		if k == Widget(c) {
			s.SetChildren(append(append([]Widget{}, kids[:i]...), kids[i+1:]...)...)
			break
		}
	}
	if len(s.Children()) == 0 && s.layer != nil {
		if r := s.Root(); r != nil {
			r.Pop(s.layer)
		}
		s.layer = nil
	}
}

type toastCard struct {
	Flex
	t      Toast
	stack  *toastStack
	cancel func()
	left   time.Duration
	since  time.Time
	closed bool
	closeB *Button // the close button, or nil
	arrive motion  // sliding in (Root.Transitions)
}

// stringsChanged names the close button from the Root's Strings.
func (c *toastCard) stringsChanged() {
	if c.closeB != nil {
		c.closeB.Label = stringsOf(c).Close
	}
}

func newToastCard(t Toast, st *toastStack) *toastCard {
	c := &toastCard{t: t, stack: st}
	c.Axis, c.Align, c.Gap = Horizontal, AlignCenter, 10
	c.Padding = Insets{Top: 6, Right: 6, Bottom: 6, Left: 14}
	var kids []Widget
	if t.Content != nil {
		kids = append(kids, t.Content)
	} else {
		if t.Icon != nil {
			iv := NewIconView(t.Icon, 18)
			iv.Color = t.IconColor
			kids = append(kids, iv)
		}
		l := NewLabel(t.Text)
		l.Wrap = true
		l.Grow, l.Shrink = 1, 1
		kids = append(kids, l)
	}
	if t.Action != "" {
		b := NewButton(t.Action, func() {
			c.close()
			if t.OnAction != nil {
				t.OnAction()
			}
		})
		b.Kind = ButtonFlat
		b.SetFocusable(false)
		b.SetThemeFunc(func(th *Theme) *Theme {
			n := *th
			n.Text = th.Accent // the card's lightened accent
			return &n
		})
		kids = append(kids, b)
	}
	if !t.NoClose {
		b := NewButton("", c.close)
		b.Kind, b.Icon, b.Label = ButtonFlat, closeIcon, englishStrings.Close
		c.closeB = b
		b.SetFocusable(false)
		kids = append(kids, b)
	}
	c.SetChildren(kids...)
	// The card is drawn in the tooltip colours, so its children take
	// those as their text and hover colours.
	c.SetThemeFunc(func(th *Theme) *Theme {
		n := *th
		n.Text, n.TextMuted = th.TooltipText, Mix(th.TooltipText, th.TooltipBg, 0.3)
		n.Window, n.Surface = th.TooltipBg, th.TooltipBg
		n.ControlHover = th.TooltipText.WithAlpha(30)
		n.ControlPress = th.TooltipText.WithAlpha(55)
		n.Hover = th.TooltipText.WithAlpha(30)
		n.Accent = Mix(th.Accent, th.TooltipText, 0.35)
		return &n
	})
	return c
}

func (c *toastCard) duration() time.Duration {
	d := c.t.Duration
	if d == 0 {
		d = 4*time.Second + time.Duration(len([]rune(c.t.Text)))*40*time.Millisecond
		d = min(d, 10*time.Second)
	}
	return d
}

func (c *toastCard) startTimer() {
	c.left = c.duration()
	c.resume()
}

func (c *toastCard) resume() {
	r := c.Root()
	if c.left < 0 || r == nil || c.closed || c.cancel != nil {
		return
	}
	c.since = r.now()
	c.cancel = r.After(c.left, c.close)
}

func (c *toastCard) pause() {
	if c.cancel == nil {
		return
	}
	c.cancel()
	c.cancel = nil
	now := time.Now()
	if r := c.Root(); r != nil {
		now = r.now()
	}
	c.left = max(time.Second, c.left-now.Sub(c.since))
}

func (c *toastCard) close() {
	if c.closed {
		return
	}
	c.closed = true
	c.arrive.cancel()
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	c.stack.remove(c)
	if c.t.OnClose != nil {
		c.t.OnClose()
	}
}

// Measure keeps toasts between 240 and 480 pixels wide.
func (c *toastCard) Measure(cs Constraints) Size {
	cs.MaxW = min(cs.MaxW, 480)
	cs.MinW = max(cs.MinW, min(240, cs.MaxW))
	return c.Flex.Measure(cs)
}

// Overflows reports true: the shadow is drawn past the card's bounds.
func (c *toastCard) Overflows() bool { return true }

// Paint draws the card's shadow and background.
func (c *toastCard) Paint(p *Painter) {
	r := c.Bounds()
	rad := p.Theme.Radius * 1.6
	p.Shadow(r, rad, 12, p.Theme.Shadow)
	p.FillRound(r, rad, p.Theme.TooltipBg)
}

// Event pauses the dismissal timer while the pointer is over the card and
// resumes it when it leaves; it consumes nothing.
func (c *toastCard) Event(e Event) bool {
	if pe, ok := e.(*PointerEvent); ok {
		switch pe.Kind {
		case PointerEnter:
			c.pause()
		case PointerLeave:
			c.resume()
		}
	}
	return false
}

// Access describes the toast as an alert, so screen readers announce it.
func (c *toastCard) Access(ac *AccessContext) {
	ac.Node.Role = a11y.RoleAlert
	ac.Node.Name = c.t.Text
	if ac.Node.Name == "" && c.t.Content != nil {
		// Adapters announce the name: without one a toast says nothing.
		var says []string
		Walk(c.t.Content, func(w Widget) bool {
			b := w.WidgetBase()
			if b.hidden {
				return false
			}
			if l, ok := w.(*Label); ok && b.Label == "" {
				says = append(says, l.text)
			} else if b.Label != "" {
				says = append(says, b.Label)
			}
			return true
		})
		ac.Node.Name = strings.Join(says, ", ")
	}
}
