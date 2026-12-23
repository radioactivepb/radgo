package inspect

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// inspectApp is a small window: a label, a Save button and a field.
type inspectApp struct {
	h      *widgettest.Harness
	label  *widget.Label
	save   *widget.Button
	field  *widget.TextField
	clicks int
}

func newInspectApp(t *testing.T) *inspectApp {
	a := &inspectApp{label: widget.NewLabel("Ready"), field: widget.NewTextField("")}
	a.save = widget.NewButton("Save", func() { a.clicks++ })
	col := widget.Column(a.label, a.save, a.field)
	col.Padding = widget.Pad(10)
	a.h = widgettest.New(t, col, &widgettest.Options{Width: 500, Height: 400})
	return a
}

// inspectCenter is the middle of w in window coordinates.
func inspectCenter(w widget.Widget) gfx.Point {
	r := w.WidgetBase().WindowRect()
	return gfx.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
}

func TestInspectorKeyToggles(t *testing.T) {
	a := newInspectApp(t)
	r := a.h.Root()
	var other int
	r.OnKey = func(e *widget.KeyEvent) bool {
		if e.Pressed && e.Key == window.KeyF5 {
			other++
		}
		return false
	}
	in := Attach(r, nil)
	a.h.Press(window.KeyI, window.ModPrimary|window.ModShift)
	if !in.Shown() || len(r.Layers()) != 1 || r.Layers()[0] != in.layer {
		t.Fatalf("not shown: %v %d", in.Shown(), len(r.Layers()))
	}
	a.h.Press(window.KeyF5, 0)
	if other != 1 {
		t.Errorf("app's OnKey saw F5 %d times", other)
	}
	a.h.Press(window.KeyI, window.ModPrimary|window.ModShift)
	if in.Shown() || len(r.Layers()) != 0 {
		t.Fatal("not hidden")
	}
	in.Show()
	in.Detach()
	if in.Shown() || len(r.Layers()) != 0 {
		t.Fatal("Detach left the overlay")
	}
	a.h.Press(window.KeyI, window.ModPrimary|window.ModShift)
	a.h.Press(window.KeyF5, 0)
	if in.Shown() || other != 2 {
		t.Errorf("after Detach: shown %v, F5 %d", in.Shown(), other)
	}
	in.Show() // does nothing once detached
	if in.Shown() {
		t.Error("Show after Detach")
	}
}

func TestInspectorPanelOverNothing(t *testing.T) {
	a := newInspectApp(t)
	a.h.Move(-5, -5) // outside the window
	in := Attach(a.h.Root(), nil)
	in.Show()
	a.h.Frame()
	pr := in.ov.panel.WidgetBase().Rect()
	if in.Target() != nil || pr.Empty() || pr.X+pr.W > 500 || pr.Y+pr.H > 400 || in.Report() != "(nothing under the pointer)" {
		t.Fatalf("panel %v, target %T, report %q", pr, in.Target(), in.Report())
	}
	a.h.Resize(700, 500)
	a.h.Advance(2 * pollEvery)
	if pr2 := in.ov.panel.WidgetBase().Rect(); pr2.X+pr2.W < 600 {
		t.Errorf("panel %v not moved to the new corner", pr2)
	}
}

func TestInspectorOwnKey(t *testing.T) {
	a := newInspectApp(t)
	in := Attach(a.h.Root(), &Options{Key: window.KeyF12})
	a.h.Press(window.KeyI, window.ModPrimary|window.ModShift)
	if in.Shown() {
		t.Fatal("default key still toggles")
	}
	a.h.Press(window.KeyF12, 0)
	if !in.Shown() {
		t.Fatal("F12 did not show")
	}
}

func TestInspectorDescribesTarget(t *testing.T) {
	a := newInspectApp(t)
	in := Attach(a.h.Root(), nil)
	in.Show()
	c := inspectCenter(a.save)
	a.h.Move(c.X, c.Y)
	a.h.Advance(2 * pollEvery)
	if in.Target() != a.save {
		t.Fatalf("target %T", in.Target())
	}
	rep := in.Report()
	for _, want := range []string{
		`widget.Button`, `in widget.Flex`, `Tab stop 1 of 2`, `constraints w 0–`,
		`a11y: button "Save" [focusable]`,
	} {
		if !strings.Contains(rep, want) {
			t.Errorf("report lacks %q:\n%s", want, rep)
		}
	}
	if got := in.ov.panel.WidgetBase().Rect(); got.Empty() || strings.Join(in.ov.panel.lines, "\n") != rep {
		t.Errorf("panel %v %q", got, in.ov.panel.lines)
	}
	h := in.ov.hover.WidgetBase().Rect()
	sr := a.save.WindowRect()
	if !(h.X <= sr.X && h.Y <= sr.Y && h.X+h.W >= sr.X+sr.W && h.Y+h.H >= sr.Y+sr.H) {
		t.Errorf("highlight %v does not cover %v", h, sr)
	}
	// The pointer still reaches the app.
	a.h.Click(c.X, c.Y)
	if a.clicks != 1 {
		t.Errorf("click through the overlay: %d", a.clicks)
	}
	// The column: its padding is in the report.
	col := a.save.WidgetBase().Parent()
	cr := col.WidgetBase().WindowRect()
	a.h.Move(cr.X+3, cr.Y+3)
	a.h.Advance(2 * pollEvery)
	if in.Target() != col || !strings.Contains(in.Report(), "padding 10 10 10 10") {
		t.Errorf("column target %T:\n%s", in.Target(), in.Report())
	}
	if in.ov.hover.padding != widget.Pad(10) {
		t.Errorf("highlight padding %v", in.ov.hover.padding)
	}
}

// TestInspectorFlashesAppFramesOnly checks that the app's repaints are
// flashed and timed, and that the overlay's own repaints (its flashes
// going away, the panel) are neither, so the overlay goes quiet.
func TestInspectorFlashesAppFramesOnly(t *testing.T) {
	a := newInspectApp(t)
	r := a.h.Root()
	frames := 0
	r.OnFrame = func(widget.FrameInfo) { frames++ }
	in := Attach(r, nil)
	in.Show()
	a.h.Advance(time.Second)
	if in.nFrames != 0 {
		t.Fatalf("%d app frames with no change", in.nFrames)
	}
	if frames == 0 {
		t.Fatal("the OnFrame set before Attach is not called")
	}
	a.label.SetText("Saving the document now")
	a.h.Frame()
	if in.nFrames != 1 {
		t.Fatalf("app frames %d", in.nFrames)
	}
	lr := a.label.WindowRect()
	var lit bool
	for _, f := range in.ov.flashes {
		if fr := f.WidgetBase().Rect(); f.gen != 0 && fr.Intersect(lr) == lr {
			lit = true
		}
	}
	if !lit {
		t.Fatalf("label %v not flashed", lr)
	}
	a.h.Advance(time.Second)
	for i, f := range in.ov.flashes {
		if f.gen != 0 || !f.WidgetBase().Rect().Empty() {
			t.Errorf("flash %d still shown", i)
		}
	}
	if in.nFrames != 1 {
		t.Errorf("the overlay's own frames counted: %d", in.nFrames)
	}
	if !strings.Contains(in.Report(), "frame ") || !strings.Contains(in.Report(), "(last 1)") {
		t.Errorf("no frame time:\n%s", in.Report())
	}
	n := frames
	a.h.Advance(time.Second)
	if frames != n {
		t.Errorf("%d frames painted while idle", frames-n)
	}
}

func TestInspectorFlashOff(t *testing.T) {
	a := newInspectApp(t)
	in := Attach(a.h.Root(), &Options{Flash: -1})
	in.Show()
	a.h.Frame()
	a.label.SetText("Changed")
	a.h.Frame()
	for i, f := range in.ov.flashes {
		if f.gen != 0 {
			t.Errorf("flash %d with flashing off", i)
		}
	}
	if in.nFrames != 1 {
		t.Errorf("app frames %d", in.nFrames)
	}
}

func TestInspectorStaysOnTop(t *testing.T) {
	a := newInspectApp(t)
	r := a.h.Root()
	in := Attach(r, nil)
	in.Show()
	menu := r.PopupMenu([]*widget.MenuItem{{Label: "Open"}}, gfx.Point{X: 20, Y: 20}, nil)
	a.h.Advance(2 * pollEvery)
	ls := r.Layers()
	if len(ls) < 2 || ls[len(ls)-1] != in.layer {
		t.Fatalf("overlay not on top of %d layers", len(ls))
	}
	// The menu is inspected, not the overlay.
	mw := ls[0].Widget
	c := inspectCenter(mw)
	a.h.Move(c.X, c.Y)
	a.h.Advance(2 * pollEvery)
	if tg := in.Target(); tg == nil || tg == widget.Widget(in.ov) {
		t.Errorf("target %T", tg)
	} else if tw := tg.WidgetBase(); tw != mw.WidgetBase() && !strings.Contains(in.Report(), "in ") {
		t.Errorf("target outside the menu:\n%s", in.Report())
	}
	menu()
	in.Hide()
	if len(r.Layers()) != 0 {
		t.Errorf("%d layers left", len(r.Layers()))
	}
}

func TestInspectorCovered(t *testing.T) {
	self := []gfx.Rect{{X: 0, Y: 0, W: 100, H: 50}, {X: 0, Y: 50, W: 100, H: 50}}
	for _, c := range []struct {
		p    gfx.Rect
		want bool
	}{
		{gfx.Rect{X: 10, Y: 10, W: 80, H: 80}, true},    // across both
		{gfx.Rect{X: 0, Y: 0, W: 100, H: 104}, true},    // a little past, rounding
		{gfx.Rect{X: 50, Y: 50, W: 100, H: 100}, false}, // mostly outside
		{gfx.Rect{X: 200, Y: 0, W: 10, H: 10}, false},
	} {
		if got := covered(c.p, self); got != c.want {
			t.Errorf("covered(%v) = %v", c.p, got)
		}
	}
	if covered(gfx.Rect{X: 1, Y: 1, W: 5, H: 5}, nil) {
		t.Error("covered by nothing")
	}
}

// A tooltip shown while the overlay is up stays: the poll that puts the
// overlay back on top of it must not close it.
func TestInspectorKeepsTooltip(t *testing.T) {
	a := newInspectApp(t)
	r := a.h.Root()
	a.save.Tooltip = "Save the file"
	in := Attach(r, nil)
	in.Show()
	c := inspectCenter(a.save)
	a.h.Move(c.X, c.Y)
	a.h.Advance(time.Second)
	ls := r.Layers()
	if len(ls) != 2 || ls[1] != in.layer {
		t.Fatalf("want the tooltip under the overlay, got %d layers", len(ls))
	}
	tip := ls[0]
	a.h.Advance(10 * pollEvery)
	if ls := r.Layers(); len(ls) != 2 || ls[0] != tip || ls[1] != in.layer {
		t.Errorf("tooltip gone after polls: %d layers", len(ls))
	}
}
