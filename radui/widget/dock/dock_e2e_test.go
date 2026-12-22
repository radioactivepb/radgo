//go:build darwin || windows

package dock

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// TestWinDockFloatTabDragE2E does the owner's steps of #107 with the real
// pointer and real windows: click the main window, then drag the only
// tab of a floating panel onto the main window's left edge. It docks
// there and the floating window closes. The CI job picks the test by
// "Win" in its name on Windows and by "E2E" on macOS.
func TestWinDockFloatTabDragE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows and move the pointer")
	}
	testutil.NeedMouse(t)
	th, err := widgettest.Theme(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	root := lay(t, "H([a] C)")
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
		pump := func(dur time.Duration) {
			for end := time.Now().Add(dur); time.Now().Before(end); {
				for ev := range app.PollTimeout(10 * time.Millisecond) {
					r.Step(ev)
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
		click := contentAt(w, 400, 300)
		testutil.PostMouse(testutil.MouseMove, click[0], click[1])
		testutil.PostMouse(testutil.MouseDown, click[0], click[1])
		pump(100 * time.Millisecond)
		testutil.PostMouse(testutil.MouseUp, click[0], click[1])
		pump(300 * time.Millisecond)

		tab := winCenter(fv.g.tabs)
		tab.X = fv.g.tabs.WindowRect().X + fv.g.tabs.TabRect(0).W/2
		from, down := contentAt(float, tab.X, tab.Y), contentAt(float, tab.X, tab.Y+100)
		to := contentAt(w, 6, 200)
		testutil.DragMouse(pump, from, down, to)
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
}
