package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/internal/charthook"
	"git.radon.win/radon/radgo/radui/window"
)

// liveOwner is a plain widget that shows a content tip where the
// pointer moves, as a chart does.
type liveOwner struct {
	Base
	content Widget
}

func (o *liveOwner) Measure(c Constraints) Size { return c.Clamp(Size{300, 100}) }

func (o *liveOwner) Event(e Event) bool {
	if pe, ok := e.(*PointerEvent); ok && pe.Kind == PointerMove {
		wr := o.WindowRect()
		charthook.ShowTip(o, o.content, "live text", gfx.Point{X: wr.X + pe.Pos.X, Y: wr.Y + pe.Pos.Y})
		return true
	}
	return false
}

func liveTipContent(r *Root) Widget {
	if r.tipLayer == nil {
		return nil
	}
	if t, ok := r.tipLayer.Widget.(*tooltip); ok {
		return t.content
	}
	return nil
}

func TestChartHookLiveTip(t *testing.T) {
	a, b := NewLabel("first"), NewLabel("second, longer")
	o := &liveOwner{content: a}
	other := NewLabel("x")
	r, _ := newTestRoot(t, 600, 400, Column(o, other).WithPadding(Pad(100)))
	wr := o.WindowRect()
	move(r, wr.X+150, wr.Y+50)
	if liveTipContent(r) != a {
		t.Fatal("no tip after a move")
	}
	if !charthook.Shown(o) || charthook.Shown(other) {
		t.Errorf("Shown(owner) = %v, Shown(other) = %v", charthook.Shown(o), charthook.Shown(other))
	}
	named := false
	for _, n := range r.AccessTree("").Nodes {
		if n.Role == a11y.RoleTooltip && n.Name == "live text" {
			named = true
		}
	}
	if !named {
		t.Error("tooltip node not named with the text")
	}
	r.Layout()
	tw := r.tipLayer.Widget.WidgetBase().WindowRect()
	if d := tw.X + tw.W/2 - (wr.X + 150); d > 1 || d < -1 || tw.Y+tw.H > wr.Y+50 {
		t.Errorf("tip at %v, point at (%v, %v)", tw, wr.X+150, wr.Y+50)
	}
	if a.WidgetBase().Rect().W <= 0 {
		t.Errorf("content not laid out: %v", a.WidgetBase().Rect())
	}
	// Same owner: the content swaps in the same layer and moves.
	l := r.tipLayer
	o.content = b
	move(r, wr.X+10, wr.Y+60)
	if r.tipLayer != l || liveTipContent(r) != b {
		t.Fatal("tip not swapped in place")
	}
	r.Layout()
	if tw := r.tipLayer.Widget.WidgetBase().WindowRect(); tw.X < 0 {
		t.Errorf("tip outside the window: %v", tw)
	}
	// A press hides it.
	click(r, wr.X+10, wr.Y+60)
	if r.tipLayer != nil {
		t.Error("tip still shown after a press")
	}
	if charthook.Shown(o) {
		t.Error("Shown after a press")
	}
	move(r, wr.X+20, wr.Y+60)
	if liveTipContent(r) != b {
		t.Fatal("no tip after a second move")
	}
	// Leaving the owner hides it.
	move(r, other.WindowRect().X+2, other.WindowRect().Y+2)
	if r.tipLayer != nil {
		t.Error("tip still shown after leaving")
	}
	move(r, wr.X+20, wr.Y+60)
	press(r, window.KeyA, 0)
	if r.tipLayer != nil {
		t.Error("tip still shown after a key")
	}
	move(r, wr.X+30, wr.Y+60)
	charthook.HideTip(other) // not the owner: stays
	if r.tipLayer == nil {
		t.Error("HideTip of another widget hid the tip")
	}
	charthook.HideTip(o)
	if r.tipLayer != nil {
		t.Error("HideTip left the tip")
	}
	// The tip stays inside the window.
	move(r, wr.X+30, wr.Y+60)
	r.Layout()
	if tw := r.tipLayer.Widget.WidgetBase().WindowRect(); tw.Y < 0 {
		t.Errorf("tip above the window: %v", tw)
	}
	// Leaving the tree hides it.
	r.SetContent(other)
	if r.tipLayer != nil {
		t.Error("tip still shown after the owner left the tree")
	}
	// No Root: nothing happens.
	charthook.ShowTip(&liveOwner{}, a, "", gfx.Point{})
	charthook.HideTip(&liveOwner{})
	if charthook.Shown(&liveOwner{}) {
		t.Error("Shown without a Root")
	}
}
