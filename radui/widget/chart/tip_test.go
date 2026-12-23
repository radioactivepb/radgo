package chart

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// tipOwner shows a tooltip at the pointer, as charts do.
type tipOwner struct {
	widget.Base
	tip tipContent
}

func (o *tipOwner) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: 300, H: 200})
}

func (o *tipOwner) Event(e widget.Event) bool {
	pe, ok := e.(*widget.PointerEvent)
	if ok && pe.Kind == widget.PointerLeave {
		// The Root hides a tip when the pointer moves onto another
		// widget, but not onto a parent's gap: charts hide it, after
		// the event (hiding it changes the hovered widgets).
		o.Root().Post(func() { hideTip(o) })
	}
	if ok && pe.Kind == widget.PointerMove {
		wr := o.WindowRect()
		showTip(o, &o.tip, gfx.Point{X: wr.X + pe.Pos.X, Y: wr.Y + pe.Pos.Y}, true)
		return true
	}
	return false
}

func TestTipContent(t *testing.T) {
	o := &tipOwner{}
	var rows []tipRow
	rows = append(rows, tipRow{text: "12:00"})
	for i := range 11 {
		rows = append(rows, tipRow{color: LightPalette[i%8], swatch: true, text: fmt.Sprintf("S%d: %d", i, i)})
	}
	o.tip.set(rows)
	if got := o.tip.text(); got != "12:00\nS0: 0\nS1: 1\nS2: 2\nS3: 3\nS4: 4\nS5: 5\nS6: 6\nS7: 7\n+3" {
		t.Errorf("rows %q", got)
	}
	other := widget.NewLabel("x")
	h := widgettest.New(t, widget.Column(o, other), &widgettest.Options{Width: 400, Height: 400})
	h.Move(150, 150)
	if o.tip.Root() == nil {
		t.Fatal("tip not shown")
	}
	r := o.tip.WindowRect()
	if r.W <= 0 || r.H <= 0 || r.Y < 150 && r.Y+r.H > 150 {
		t.Errorf("tip content at %v", r)
	}
	// A swatch is drawn in its colour at the left of the second row.
	sw := h.Pixel(r.X+4, r.Y+o.tip.lays[0].Height+tipLead+o.tip.lays[1].Height/2)
	if c := LightPalette[0]; sw.R != c.R || sw.G != c.G || sw.B != c.B {
		t.Errorf("swatch pixel %v, want %v", sw, c)
	}
	h.Move(2, 204) // into the column's gap
	if o.tip.Root() != nil {
		t.Error("tip still shown after leaving for the gap")
	}
	h.Move(150, 150)
	h.Move(2, 212) // onto the label
	if o.tip.Root() != nil {
		t.Error("tip still shown after leaving")
	}
	h.Move(150, 150)
	h.Press(window.KeyA, 0)
	if o.tip.Root() != nil {
		t.Error("tip still shown after a key")
	}
	h.Move(150, 150)
	hideTip(o)
	if o.tip.Root() != nil {
		t.Error("hideTip left it")
	}
}

func TestTipContentRTL(t *testing.T) {
	o := &tipOwner{}
	o.tip.set([]tipRow{{color: gfx.RGB(255, 0, 0), swatch: true, text: "abc"}})
	o.SetDirection(widget.DirRTL)
	h := widgettest.New(t, o, &widgettest.Options{Width: 400, Height: 300})
	h.Move(200, 150)
	r := o.tip.WindowRect()
	if px := h.Pixel(r.X+r.W-4, r.Y+r.H/2); px.R < 200 || px.G > 80 {
		t.Errorf("no swatch at the right: %v", px)
	}
}
