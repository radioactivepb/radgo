//go:build darwin

package window

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestSplitHeld: a held button is lost when the system says it is up; a
// right press may be a Control-click of the left button.
func TestSplitHeld(t *testing.T) {
	all := []Button{ButtonLeft, ButtonRight, ButtonMiddle, ButtonBack, ButtonForward, ButtonOther}
	for _, c := range []struct {
		held  []Button
		down  uint64
		still []Button
	}{
		{all, 0, nil},
		{all, 1, []Button{ButtonLeft, ButtonRight}},
		{all, 2, []Button{ButtonRight}},
		{all, 4 | 8, []Button{ButtonMiddle, ButtonBack}},
		{all, 16 | 1<<7, []Button{ButtonForward, ButtonOther}},
		{nil, 1, nil},
	} {
		still, lost := splitHeld(c.held, c.down)
		if !slices.Equal(still, c.still) || len(still)+len(lost) != len(c.held) {
			t.Errorf("splitHeld(%v, %b) = %v, %v; want %v still held", c.held, c.down, still, lost, c.still)
		}
	}
}

// buttonLog lists the button events in evs.
func buttonLog(evs []Event) []string {
	var out []string
	for _, e := range findAll[ButtonEvent](evs) {
		s := "up"
		if e.Pressed {
			s = "down"
		}
		if e.X == lostPos && e.Y == lostPos {
			s += " lost"
		}
		out = append(out, fmt.Sprint(s, " ", e.Button))
	}
	return out
}

// TestCocoaResizeBorderE2E is radgo #104: the resize border reaches into
// the content, and AppKit's resize loop keeps the mouse-up of a press
// there. The app must not be told of such a press, or the button would
// count as held for good and the widget clicked next would get every
// later click.
func TestCocoaResizeBorderE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui e2e resize", Width: 400, Height: 300})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		num := int(cw.win.SendUint("windowNumber"))
		click := []string{"down 1", "up 1"}
		resized := false
		for _, c := range []struct {
			name string
			x, y float64 // y up
		}{{"corner", 398, 2}, {"right side", 399, 150}, {"bottom side", 200, 1}} {
			for _, drag := range []bool{false, true} {
				cw.win.Send("setContentSize:", darwin.Size{W: 400, H: 300})
				pump(a, 100*time.Millisecond)
				postMouse(num, evMouseMoved, c.x, c.y)
				postMouse(num, evLeftDown, c.x, c.y)
				if drag {
					postMouse(num, evLeftDragged, c.x+20, c.y-10)
					postMouse(num, evLeftDragged, c.x+40, c.y-20)
					postMouse(num, evLeftUp, c.x+40, c.y-20)
				} else {
					postMouse(num, evLeftUp, c.x, c.y)
				}
				evs := pump(a, 200*time.Millisecond)
				got := buttonLog(evs)
				r, sized := find[ResizeEvent](evs)
				if sized && drag && r.Width == 440 {
					resized = true
				}
				// Nothing for a press AppKit took; a whole click where
				// this macOS has no border at that place.
				if len(got) != 0 && !slices.Equal(got, click) {
					t.Errorf("%s, drag %v: the app saw %v", c.name, drag, got)
				}
				if len(cw.held) != 0 {
					t.Errorf("%s, drag %v: %v still held", c.name, drag, cw.held)
				}
				postMouse(num, evMouseMoved, 200, 150)
				postMouse(num, evLeftDown, 200, 150)
				postMouse(num, evLeftUp, 200, 150)
				if got := buttonLog(pump(a, 100*time.Millisecond)); !slices.Equal(got, click) {
					t.Errorf("a click after %s, drag %v: the app saw %v", c.name, drag, got)
				}
			}
		}
		if !resized {
			t.Error("no drag of the border resized the window: this test shows nothing")
		}
		w.Close()
		pump(a, 100*time.Millisecond)
	})
}

// TestCocoaLostReleaseE2E: a press whose mouse-up never came is released
// when the pointer moves with no button down, or at the next press.
func TestCocoaLostReleaseE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui e2e lost release", Width: 400, Height: 300})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		num := int(cw.win.SendUint("windowNumber"))
		pump(a, 200*time.Millisecond)
		for _, c := range []struct {
			name string
			evs  []uint64
			want []string
		}{
			{"a move", []uint64{evLeftDown, evMouseMoved}, []string{"down 1", "up lost 1"}},
			{"the same button", []uint64{evLeftDown, evLeftDown, evLeftUp}, []string{"down 1", "up lost 1", "down 1", "up 1"}},
			{"another button", []uint64{evLeftDown, evRightDown, evRightUp}, []string{"down 1", "up lost 1", "down 2", "up 2"}},
			{"a late release", []uint64{evLeftDown, evMouseMoved, evLeftUp}, []string{"down 1", "up lost 1"}},
			// The system says left is up when right goes down, but its
			// mouse-up is still to come.
			{"two buttons", []uint64{evLeftDown, evRightDown, evLeftUp, evRightUp}, []string{"down 1", "down 2", "up 1", "up 2"}},
			{"a drag", []uint64{evLeftDown, evLeftDragged, evLeftUp}, []string{"down 1", "up 1"}},
		} {
			for _, typ := range c.evs {
				postMouse(num, typ, 200, 150)
			}
			if got := buttonLog(pump(a, 100*time.Millisecond)); !slices.Equal(got, c.want) {
				t.Errorf("%s: the app saw %v, want %v", c.name, got, c.want)
			}
			if len(cw.held) != 0 {
				t.Errorf("%s: %v still held", c.name, cw.held)
			}
		}
		w.Close()
		pump(a, 100*time.Millisecond)
	})
}

// TestCocoaTitleButtonPressE2E: with a custom title bar the traffic
// lights lie in the content, and their own tracking keeps the mouse-up,
// as the resize border does.
func TestCocoaTitleButtonPressE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui e2e title button", Width: 400, Height: 300, CustomTitleBar: true})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		num := int(cw.win.SendUint("windowNumber"))
		pump(a, 300*time.Millisecond)
		f := cw.closeBtn.SendRect("convertRect:toView:", cw.closeBtn.SendRect("bounds"), darwin.ID(0))
		x, y := f.Origin.X+f.Size.W/2, f.Origin.Y+f.Size.H/2
		postMouse(num, evMouseMoved, x, y)
		postMouse(num, evLeftDown, x, y)
		postMouse(num, evLeftUp, x, y)
		evs := pump(a, 300*time.Millisecond)
		if _, ok := find[CloseEvent](evs); !ok {
			t.Error("a click on the close button gave no CloseEvent")
		}
		if got := buttonLog(evs); len(got) != 0 || len(cw.held) != 0 {
			t.Errorf("a click on the close button: the app saw %v, %v still held", got, cw.held)
		}
		w.Close()
		pump(a, 100*time.Millisecond)
	})
}
