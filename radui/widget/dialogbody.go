package widget

import "math"

// The body of a Dialog sits in a ScrollView that is out of the way while
// the dialog fits: it hands the body its own constraints and bounds, does
// not clip, and screen readers do not see it. When the dialog is taller
// than there is room for, the title and the buttons keep their height and
// the body takes what is left (Dialog.Arrange): a body that can do with
// less, as something in it scrolls, is laid out at that height, and any
// other scrolls.

// bodyMode is how a Dialog's body is laid out.
type bodyMode uint8

const (
	bodyFits    bodyMode = iota // as a plain child
	bodySqueeze                 // a plain child, at the height that is left
	bodyScroll                  // scrolled
)

// bodyPadX and bodyPadY are how far a scrolling body's view reaches past
// the body, into the panel's padding and the gaps, so that the scroll bar
// is beside the body and focus rings are not cut off.
const (
	bodyPadX = 12
	bodyPadY = 4
)

// bodyLeast is the least height, in logical pixels, that a widget that
// scrolls by itself is squeezed to: a few lines.
const bodyLeast = 96

// newDialogBody returns the view NewDialog puts body in.
func newDialogBody(body Widget) *ScrollView {
	sv := NewScrollView(body)
	sv.plain, sv.clip = true, false
	return sv
}

// layBody readies the body's view for layout in mode m: in its Column it
// stands for the body, with the body's margin, grow factor and alignment.
func (d *Dialog) layBody(m bodyMode) {
	sv := d.body
	d.bodyMode = m
	sv.plain, sv.clip, sv.pad = m != bodyScroll, m == bodyScroll, Insets{}
	margin, grow, shrink, align := Insets{}, 0.0, 0.0, AlignAuto
	if len(sv.children) > 0 && !sv.children[0].WidgetBase().hidden {
		b := sv.children[0].WidgetBase()
		margin, grow, shrink, align = b.Margin, b.Grow, b.Shrink, b.AlignSelf
	} else {
		margin.Top = -dialogGap // as a hidden child, which has no gap
	}
	if m != bodyFits {
		shrink = 1
	}
	if m == bodyScroll {
		sv.pad = Insets{Left: bodyPadX, Right: bodyPadX, Top: bodyPadY, Bottom: bodyPadY}
		margin.Left -= bodyPadX
		margin.Right -= bodyPadX
		margin.Top -= bodyPadY
		margin.Bottom -= bodyPadY
	}
	sv.Margin, sv.Grow, sv.Shrink, sv.AlignSelf = margin, grow, shrink, align
	// The sizes kept from another mode do not hold.
	sv.mcOK = false
	if sv.parent != nil {
		sv.parent.WidgetBase().mcOK = false
	}
}

// Arrange fits the title, the body and the buttons into the panel
// (Widget).
func (d *Dialog) Arrange() {
	if d.body != nil && len(d.children) > 0 {
		was := d.bodyMode
		d.layBody(bodyFits)
		need := MeasureChild(d.children[0], Constraints{MaxW: d.rect.W, MaxH: Inf}).H
		if over := need - d.rect.H; over > 0.5 && len(d.body.children) > 0 {
			body := d.body.children[0]
			wide := max(0, d.rect.W-2*dialogPad-body.WidgetBase().Margin.H())
			left := MeasureChild(body, Constraints{MaxW: wide, MaxH: Inf}).H - over
			if leastHeight(body, wide) <= left {
				d.layBody(bodySqueeze)
			} else {
				d.layBody(bodyScroll)
			}
		}
		if (was == bodyScroll) != (d.bodyMode == bodyScroll) {
			d.body.invalidateTree()
			d.body.accessChanged()
		}
	}
	d.Base.Arrange()
}

// scrollBody hands e, a key or a turn of the wheel that nothing in the
// dialog used, to the body, if that scrolls because the dialog does not
// fit.
func (d *Dialog) scrollBody(e Event) bool {
	if d.body == nil || d.bodyMode == bodyFits {
		return false
	}
	sv := d.body
	if d.bodyMode == bodySqueeze {
		own, ok := sv.children[0].(*ScrollView)
		if !ok || own.Disabled() {
			return false
		}
		sv = own
	}
	switch e := e.(type) {
	case *KeyEvent:
		return sv.s.keyScroll(e, true)
	case *PointerEvent:
		return e.Kind == PointerScroll && sv.s.event(e)
	}
	return false
}

// leastHeight returns the least height w can be laid out at, wide logical
// pixels wide, with nothing cut off: its natural height, or less when
// something in it that scrolls by itself takes up the difference.
func leastHeight(w Widget, wide float64) float64 {
	b := w.WidgetBase()
	natural := func(w Widget, wide float64) float64 {
		return MeasureChild(w, Constraints{MaxW: wide, MaxH: Inf}).H
	}
	h := natural(w, wide)
	if scrollsItself(w) {
		return min(h, max(b.MinH, bodyLeast))
	}
	switch w := w.(type) {
	case *Image: // scales down to the room there is
		if b.Grow > 0 || b.Shrink > 0 {
			return min(h, max(b.MinH, bodyLeast))
		}
		return h
	case *Wizard: // its Column fills it
		return min(h, max(b.MinH, leastHeight(w.children[0], wide)))
	case *Padding:
		if len(w.children) > 0 {
			return min(h, max(b.MinH, w.Insets.V()+leastHeight(w.children[0], max(0, wide-w.Insets.H()))))
		}
		return h
	case *Flex:
		if w.Axis != Vertical || w.Wrap {
			break
		}
		// The growing children share what the others leave (Flex.layout),
		// so the room must do for the one that needs most for its share.
		vis := w.visible()
		in := max(0, wide-w.Padding.H())
		fixed, grow, most := w.Padding.V()+w.gap()*float64(max(0, len(vis)-1)), 0.0, 0.0
		// The other children with Shrink give up height together, each
		// in proportion to its Shrink times its height: weight is the
		// sum of those, and give how far that goes before one of them
		// is below its least.
		weight, give := 0.0, math.Inf(1)
		for _, c := range vis {
			cb := c.WidgetBase()
			cw := max(0, in-cb.Margin.H())
			if cb.Grow > 0 {
				grow += cb.Grow
				most = max(most, (leastHeight(c, cw)+cb.Margin.V())/cb.Grow)
			} else {
				n := natural(c, cw)
				fixed += n + cb.Margin.V()
				if cb.Shrink > 0 && n > 0 {
					weight += cb.Shrink * n
					give = min(give, (n-leastHeight(c, cw))/(cb.Shrink*n))
				}
			}
		}
		// Growing children get only what the others leave at their
		// natural height, so one that needs height gains nothing by it.
		if weight > 0 && grow*most == 0 {
			fixed -= give * weight
		}
		return min(h, max(b.MinH, fixed+grow*most))
	}
	// Another container (Tabs, a NavView, an app's own) that was told to
	// take the room there is, or to give way, and holds something that
	// scrolls.
	if (b.Grow > 0 || b.Shrink > 0) && holdsScroller(w) {
		return min(h, max(b.MinH, bodyLeast))
	}
	return h
}

// scrollsItself reports whether w scrolls its content up and down, or
// (ZoomView) fits it to the room there is.
func scrollsItself(w Widget) bool {
	switch w := w.(type) {
	case *ScrollView:
		return w.s.v
	case touchPanner, scroller, *Table, *DiffView, *RichEditor:
		return true
	}
	return false
}

// holdsScroller reports whether something shown in w scrolls by itself.
func holdsScroller(w Widget) bool {
	for _, c := range w.WidgetBase().children {
		if !c.WidgetBase().hidden && (scrollsItself(c) || holdsScroller(c)) {
			return true
		}
	}
	return false
}
