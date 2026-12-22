//go:build darwin

package window

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"syscall"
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
		}{{"corner", 398, 2}, {"inside the corner", 390, 8}, {"right side", 399, 150}, {"left side", 2, 150}, {"bottom side", 200, 1}} {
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
				if sized && drag && len(got) != 0 {
					t.Errorf("%s: the app saw %v of a press that resized the window", c.name, got)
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

// TestInResizeBorder: 3 points at a side, more at a corner, and the top
// only where the content reaches it.
func TestInResizeBorder(t *testing.T) {
	for _, c := range []struct {
		x, y float64
		top  bool
		want bool
	}{
		{200, 150, true, false}, {1, 150, false, true}, {4, 150, false, false}, {399, 150, false, true},
		{200, 299, false, true}, {200, 295, false, false}, {391, 291, false, true}, {385, 291, false, false},
		{200, 1, false, false}, {200, 1, true, true}, {391, 9, false, false}, {391, 9, true, true},
	} {
		if got := inResizeBorder(c.x, c.y, 400, 300, c.top); got != c.want {
			t.Errorf("inResizeBorder(%v, %v, top %v) = %v", c.x, c.y, c.top, got)
		}
	}
}

// macMajor returns the major version of the running macOS.
func macMajor(t *testing.T) int {
	t.Helper()
	s, err := syscall.Sysctl("kern.osproductversion")
	if err != nil {
		t.Fatal(err)
	}
	major, _, _ := strings.Cut(s, ".")
	v, err := strconv.Atoi(major)
	if err != nil {
		t.Fatalf("macOS version %q: %v", s, err)
	}
	return v
}

// TestCocoaEdgePressLateReleaseE2E: the app goes on running between a press
// on the resize border and its release, on every macOS. Before macOS 27
// AppKit's resize loop starts at the press and used to keep the app until
// the mouse-up, which comes here only after the app has run again
// (startEdgeDrag). A click there stays AppKit's on those.
func TestCocoaEdgePressLateReleaseE2E(t *testing.T) {
	needE2E(t)
	major := macMajor(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui e2e late release", Width: 400, Height: 300})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		num := int(cw.win.SendUint("windowNumber"))
		pump(a, 200*time.Millisecond)
		was := cw.win.SendRect("frame")
		for _, end := range []uint64{evLeftUp, evMouseMoved} { // evMouseMoved: the mouse-up got lost
			// Apart, or they make a double click.
			pump(a, 100*time.Millisecond+time.Duration(darwin.Class("NSEvent").SendFloat("doubleClickInterval")*float64(time.Second)))
			postMouse(num, evLeftDown, 399, 150)
			start := time.Now()
			evs := pump(a, 100*time.Millisecond)
			if d := time.Since(start); d > 2*time.Second {
				t.Errorf("the press kept the app for %v", d)
			}
			if resizing := cw.b.sizing.win != nil; resizing != (major < 27) {
				t.Errorf("after the press, resizing: %v on macOS %d", resizing, major)
			}
			postMouse(num, end, 399, 150)
			got := buttonLog(append(evs, pump(a, 100*time.Millisecond)...))
			if major < 27 && len(got) != 0 || end == evLeftUp && major >= 27 && !slices.Equal(got, []string{"down 1", "up 1"}) {
				t.Errorf("the app saw %v on macOS %d", got, major)
			}
			if len(cw.held) != 0 || cw.b.sizing.win != nil || cw.b.hold.win != nil || cw.b.edge.win != nil {
				t.Errorf("%v still held, resizing %v, waiting %v", cw.held, cw.b.sizing.win != nil, cw.b.hold.win != nil || cw.b.edge.win != nil)
			}
			if f := cw.win.SendRect("frame"); f != was {
				t.Errorf("the frame is %v, was %v", f, was)
			}
		}
		w.Close()
		pump(a, 50*time.Millisecond)
	})
}

// TestCocoaEdgePressE2E: a press on the resize border that resizes
// nothing reaches the app, late but whole. Only from macOS 27 on: before,
// AppKit's resize loop starts at the press and keeps the whole click
// (TestCocoaResizeBorderE2E, TestCocoaEdgePressLateReleaseE2E).
func TestCocoaEdgePressE2E(t *testing.T) {
	needE2E(t)
	if v := macMajor(t); v < 27 {
		t.Skipf("macOS %d: AppKit keeps every press on the resize border", v)
	}
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui e2e edge press", Width: 400, Height: 300})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		num := int(cw.win.SendUint("windowNumber"))
		pump(a, 200*time.Millisecond)
		click := []string{"down 1", "up 1"}
		for _, c := range []struct {
			name string
			evs  []uint64
			want []string
		}{
			{"a click", []uint64{evLeftDown, evLeftUp}, click},
			{"a move before the release", []uint64{evLeftDown, evMouseMoved, evLeftUp}, click},
		} {
			// Apart, or they make a double click. (Two presses without a
			// release between them would hang here: AppKit waits for a
			// real mouse-up.)
			pump(a, 100*time.Millisecond+time.Duration(darwin.Class("NSEvent").SendFloat("doubleClickInterval")*float64(time.Second)))
			for _, typ := range c.evs {
				postMouse(num, typ, 399, 150)
			}
			if got := buttonLog(pump(a, 100*time.Millisecond)); !slices.Equal(got, c.want) {
				t.Errorf("%s: the app saw %v, want %v", c.name, got, c.want)
			}
			if len(cw.held) != 0 || cw.b.edge.win != nil {
				t.Errorf("%s: %v still held, waiting %v", c.name, cw.held, cw.b.edge.win != nil)
			}
		}
		// A double click makes the window wider: its second click is
		// AppKit's. One that did nothing is the app's.
		pump(a, 100*time.Millisecond+time.Duration(darwin.Class("NSEvent").SendFloat("doubleClickInterval")*float64(time.Second)))
		was := cw.win.SendRect("frame")
		for range 2 {
			postMouse(num, evLeftDown, 399, 150)
			postMouse(num, evLeftUp, 399, 150)
		}
		want := append(click[:2:2], click...)
		got := buttonLog(pump(a, 200*time.Millisecond))
		if cw.win.SendRect("frame") != was {
			want = click
			cw.win.Send("setFrame:display:", was, true)
		} else {
			t.Log("this macOS did not widen the window: edgeUp is only half tested")
		}
		if !slices.Equal(got, want) {
			t.Errorf("a double click: the app saw %v, want %v", got, want)
		}
		// A press whose mouse-up got lost is forgotten at the next move,
		// and another button's press reports one that waits. AppKit may
		// keep the left mouse-up then, so a move ends that test.
		for _, c := range []struct {
			name string
			evs  []uint64
			want []string
		}{
			{"the right button while it waits", []uint64{evLeftDown, evRightDown, evRightUp, evLeftUp, evMouseMoved}, []string{"down 1", "down 2"}},
			// The mouse-up is posted too late here, to end it for AppKit.
			{"a lost release", []uint64{evLeftDown, evMouseMoved, 0, evLeftUp}, nil},
		} {
			pump(a, 100*time.Millisecond+time.Duration(darwin.Class("NSEvent").SendFloat("doubleClickInterval")*float64(time.Second)))
			var evs []Event
			for _, typ := range c.evs {
				if typ == 0 {
					evs = append(evs, pump(a, 100*time.Millisecond)...)
					continue
				}
				postMouse(num, typ, 399, 150)
			}
			got := buttonLog(append(evs, pump(a, 100*time.Millisecond)...))
			if !slices.Equal(got[:min(len(got), 2)], c.want) || len(cw.held) != 0 {
				t.Errorf("%s: the app saw %v, want %v first; %v still held", c.name, got, c.want, cw.held)
			}
		}
		// AppKit leaves the drag of a window of one size alone, though it
		// has a border: the press goes to the app.
		pump(a, 100*time.Millisecond+time.Duration(darwin.Class("NSEvent").SendFloat("doubleClickInterval")*float64(time.Second)))
		size := cw.win.Send("contentView").SendRect("bounds").Size
		cw.win.Send("setContentMinSize:", size)
		cw.win.Send("setContentMaxSize:", size)
		postMouse(num, evLeftDown, 399, 150)
		postMouse(num, evLeftDragged, 380, 150)
		postMouse(num, evLeftDragged, 360, 150)
		postMouse(num, evLeftUp, 360, 150)
		if got := buttonLog(pump(a, 200*time.Millisecond)); !slices.Equal(got, click) {
			t.Errorf("a drag at the edge of a window of one size: the app saw %v", got)
		}
		if len(cw.held) != 0 || cw.b.edge.win != nil {
			t.Errorf("a window of one size: %v still held, waiting %v", cw.held, cw.b.edge.win != nil)
		}
		// Without a resize border nothing waits.
		cw.win.Send("setStyleMask:", cw.win.SendUint("styleMask")&^(1<<3))
		pump(a, 100*time.Millisecond)
		postMouse(num, evLeftDown, 399, 150)
		if got := buttonLog(pump(a, 100*time.Millisecond)); !slices.Equal(got, click[:1]) {
			t.Errorf("a press at the edge of a window of fixed size: the app saw %v", got)
		}
		postMouse(num, evLeftUp, 399, 150)
		pump(a, 100*time.Millisecond)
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
			{"a release to come", []uint64{evLeftDown, evMouseMoved, evLeftUp}, []string{"down 1", "up 1"}},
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
