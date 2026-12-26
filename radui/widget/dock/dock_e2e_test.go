//go:build darwin || windows

package dock

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/testhook"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// TestWinDockFloatTabDragE2E does the owner's steps of #107 with the real
// pointer and real windows: click the main window, then drag the only
// tab of a floating panel onto the main window's left edge. It docks
// there and the floating window closes. The CI job picks the test by
// "Win" in its name on Windows and by "E2E" on macOS.
//
// A failure logs what the windows were sent (dragTrace). On Windows it
// skips, naming the window, when another process's window is under the
// pointer at a press or at the release, as that window gets it, or took
// the focus in the middle of the drag, which ends it. -count=N works; each run
// takes about 4 s, so raise -timeout with it.
func TestWinDockFloatTabDragE2E(t *testing.T) { floatTabDragE2E(t, 0) }

// floatTabDragE2E is the test, with the app's loop asleep for busy once
// the drag has begun.
func floatTabDragE2E(t *testing.T, busy time.Duration) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows and move the pointer")
	}
	testutil.NeedMouse(t)
	th, err := widgettest.Theme(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	root := lay(t, "H([a] C)")
	foreign := "" // another process's window under the pointer at a press or the drop
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "radui dock e2e", Width: 560, Height: 400, Positioned: true, ScreenX: 40, ScreenY: 100})
		if err != nil {
			t.Error(err)
			return
		}
		r := widget.NewRoot(w, th)
		r.FollowSystem = false
		d := New([]*Panel{
			{ID: "a", Title: "Files", Content: widget.NewLabel("files")},
			{ID: "b", Title: "Outline", Content: widget.NewLabel("outline")},
		}, Layout{Root: root, Floating: []Float{{Group: Node{Panels: []string{"b"}},
			Window: widget.SavedWindow{Width: 260, Height: 180, Positioned: true, X: 680, Y: 140}}}},
			&Options{Center: widget.NewTextField("")})
		r.SetContent(d)
		trace := newDragTrace(w, r)
		defer func() {
			if t.Failed() {
				t.Log(trace.String())
			}
		}()
		pump := func(dur time.Duration) {
			for end := time.Now().Add(dur); time.Now().Before(end); {
				for ev := range app.PollTimeout(10 * time.Millisecond) {
					r.Step(ev)
					trace.add(ev)
					if p, ok := ev.(window.PointerEvent); ok && busy > 0 && trace.float != nil && p.Window == trace.float && p.Y > 60 {
						trace.note("the app is busy for %v", busy)
						time.Sleep(busy)
						busy = 0
					}
				}
				if err := r.Step(nil); err != nil {
					t.Error(err)
				}
			}
		}
		pump(500 * time.Millisecond)
		var fv *floatView
		for _, v := range d.floats {
			fv = v
		}
		if fv == nil || fv.win() == nil || !d.Floating("b") {
			t.Error("the panel does not float")
			return
		}
		float := fv.win()
		trace.float, trace.floatRoot = float, fv.root
		// Other programs' windows (a terminal of the CI machine) came to
		// the front and took the presses, so the panel stayed floating
		// (#172).
		keepInFront(w)
		keepInFront(float)
		pump(100 * time.Millisecond)
		// covered moves the pointer to p and reports whether a press there
		// would go to another program.
		covered := func(p [2]float64) bool {
			testutil.PostMouse(testutil.MouseMove, p[0], p[1])
			_, foreign = underPointer()
			return foreign != ""
		}
		click := contentAt(w, 400, 300)
		if covered(click) {
			return
		}
		testutil.PostMouse(testutil.MouseDown, click[0], click[1])
		pump(100 * time.Millisecond)
		testutil.PostMouse(testutil.MouseUp, click[0], click[1])
		pump(300 * time.Millisecond)

		tabs := d.groups[d.m.group("b")].tabs
		tab := winCenter(tabs)
		tab.X = tabs.WindowRect().X + tabs.TabRect(0).W/2
		from, down := contentAt(float, tab.X, tab.Y), contentAt(float, tab.X, tab.Y+100)
		to := contentAt(w, 6, 200)
		if covered(from) {
			return
		}
		trace.note("drag from %v by %v to %v", from, down, to)
		var release, other string
		testutil.DragMouseWatched(pump, func() { release, other = underPointer() }, from, down, to)
		trace.note("at the release: %s", release)
		if trace.lost && trace.taker == "" {
			trace.taker = foreground()
		}
		if other == "" && trace.lost && d.Floating("b") {
			other = trace.taker // it ended the drag, as it should
		}
		if other != "" {
			foreign = other
			return
		}
		for end := time.Now().Add(3 * time.Second); d.Floating("b") && time.Now().Before(end); {
			pump(50 * time.Millisecond)
		}
		pump(time.Second) // the desktop ends the drag; the closed window must not matter
		if got := layStr(d); got != "H([b] [a] C)" {
			t.Errorf("layout %s, want H([b] [a] C)", got)
		}
		if !float.Closed() {
			t.Error("the floating window is still open")
		}
		if dr := r.Dragging(); dr != nil {
			t.Error("a drag is still running")
		}
	})
	if foreign != "" && !t.Failed() {
		t.Skipf("another process's %s took the pointer or the focus from the test's window", foreign)
	}
}

// dragTrace is what the test's windows were sent, for the log of a
// failure: it tells a drag that never reached the desktop (no drop
// events, no DragEndEvent) from a drop that was refused or went
// elsewhere.
type dragTrace struct {
	start           time.Time
	main, float     *window.Window
	root, floatRoot *widget.Root
	lines           []string

	held  bool   // the button is down in the floating window
	lost  bool   // that window lost the focus meanwhile
	taker string // to this window of another process, "" when not known
}

func newDragTrace(main *window.Window, root *widget.Root) *dragTrace {
	return &dragTrace{start: time.Now(), main: main, root: root}
}

func (d *dragTrace) note(format string, args ...any) {
	d.lines = append(d.lines, fmt.Sprintf("%6dms ", time.Since(d.start).Milliseconds())+fmt.Sprintf(format, args...))
}

// add notes ev, after the Root has taken it, so the accepted type is its
// answer to ev.
func (d *dragTrace) add(ev window.Event) {
	actions := map[window.DragAction]string{window.DragNone: "none", window.DragCopy: "copy", window.DragMove: "move"}
	switch e := ev.(type) {
	case window.DropEvent:
		kinds := map[window.DropKind]string{window.DropEnter: "DropEnter", window.DropMove: "DropMove",
			window.DropLeave: "DropLeave", window.DropDrop: "DropDrop"}
		r := d.root
		if e.Window == d.float {
			r = d.floatRoot
		}
		accepted := e.Mime
		if e.Kind != window.DropDrop && r != nil {
			accepted = testhook.DropMime(r)
		}
		d.note("%s %s at %.1f,%.1f, accepted %q", kinds[e.Kind], d.name(e.Window), e.X, e.Y, accepted)
	case window.DragEndEvent:
		d.note("DragEnd %s: %v, action %s, screen %d,%d (known %t)", d.name(e.Window),
			e.Kind, actions[e.Action], e.ScreenX, e.ScreenY, e.ScreenKnown)
	case window.ButtonEvent:
		d.held = e.Pressed && e.Window == d.float
		d.note("Button %s: button %d pressed %t at %.1f,%.1f, modifiers %#x", d.name(e.Window), e.Button, e.Pressed, e.X, e.Y, e.Mods)
	case window.FocusEvent:
		d.note("Focus %s: %t", d.name(e.Window), e.Focused)
		if d.held && !e.Focused && e.Window == d.float {
			d.lost, d.taker = true, foreground()
		}
	}
}

func (d *dragTrace) name(w *window.Window) string {
	switch w {
	case d.main:
		return "main"
	case d.float:
		return "float"
	}
	return "another window"
}

func (d *dragTrace) String() string { return "the drag:\n" + strings.Join(d.lines, "\n") }
