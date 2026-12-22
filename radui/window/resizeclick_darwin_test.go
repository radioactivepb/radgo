//go:build darwin

package window_test

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// TestResizeThenClickE2E is radgo #104 as it was reported, with real
// widgets in a real window: resize the window by a border that reaches
// into the content, click the text field, and the buttons must still
// take clicks.
func TestResizeThenClickE2E(t *testing.T) {
	window.PressNeedE2E(t)
	window.PressOnMain(func() { resizeThenClick(t) })
}

func resizeThenClick(t *testing.T) {
	a := window.NewApp()
	if a.Err() != nil {
		t.Error(a.Err())
		return
	}
	defer a.Close()
	w, err := a.NewWindow(window.Options{Title: "radui e2e resize, then click", Width: 400, Height: 300})
	if err != nil {
		t.Error(err)
		return
	}
	theme, err := widgettest.Theme(widget.Light)
	if err != nil {
		t.Error(err)
		return
	}
	r := widget.NewRoot(w, theme)
	clicked := map[string]int{}
	field := widget.NewTextField("a text field")
	one := widget.NewButton("One", func() { clicked["one"]++ })
	two := widget.NewButton("Two", func() { clicked["two"]++ })
	r.SetContent(widget.Column(field, one, two))
	pump := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for ev := range a.PollTimeout(10 * time.Millisecond) {
				r.Step(ev)
			}
			if err := r.Step(nil); err != nil {
				t.Error(err)
			}
		}
	}
	pump(300 * time.Millisecond)
	win := darwin.ID(w.Native()).Send("window")
	num := int(win.SendUint("windowNumber"))
	click := func(b *widget.Base) {
		c := b.WindowRect()
		_, h := w.Size()
		x, y := c.X+c.W/2, float64(h)-c.Y-c.H/2
		window.PressMouse(num, window.PressDown, x, y)
		window.PressMouse(num, window.PressUp, x, y)
		pump(100 * time.Millisecond)
	}
	for _, c := range []struct {
		name   string
		x, y   float64 // in a content of 400 by 300, y up
		dx, dy float64
	}{{"corner", 398, 2, 20, -15}, {"right edge", 399, 150, 20, 0}, {"bottom edge", 200, 1, 0, -15}} {
		win.Send("setContentSize:", darwin.Size{W: 400, H: 300})
		pump(100 * time.Millisecond)
		clear(clicked)
		window.PressMouse(num, window.PressDown, c.x, c.y)
		window.PressMouse(num, window.PressDragged, c.x+c.dx, c.y+c.dy)
		window.PressMouse(num, window.PressDragged, c.x+2*c.dx, c.y+2*c.dy)
		window.PressMouse(num, window.PressUp, c.x+2*c.dx, c.y+2*c.dy)
		pump(200 * time.Millisecond)
		if width, height := w.Size(); width == 400 && height == 300 {
			t.Errorf("%s: the drag did not resize the window: this shows nothing", c.name)
		}
		click(field.WidgetBase())
		click(one.WidgetBase())
		click(two.WidgetBase())
		if clicked["one"] != 1 || clicked["two"] != 1 {
			t.Errorf("%s: after the resize and a click in the text field, the buttons took %v clicks; want one each", c.name, clicked)
		}
	}
	w.Close()
	pump(100 * time.Millisecond)
}
