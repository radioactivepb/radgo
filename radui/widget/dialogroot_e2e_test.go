package widget

import (
	"math"
	"os"
	"runtime"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/window"
)

// TestDialogRootE2E asks for a line of text on a real desktop from a
// program with no window: the dialog's window gets a frame, Windows
// opens it in the middle of the primary monitor, Enter answers, and the
// loop then goes on with no window.
func TestDialogRootE2E(t *testing.T) {
	if os.Getenv(testutil.E2EEnv) == "" {
		t.Skip("set RADUI_E2E=1 on a desktop")
	}
	onMain(t, func(t testing.TB) {
		app := window.NewApp()
		defer app.Close()
		if app.Err() != nil {
			t.Fatal(app.Err())
		}
		app.SetKeepRunning(true)
		root := NewDialogRoot(app, testTheme(t, Light))
		// run turns the loop until until reports true, at most max.
		run := func(max time.Duration, until func() bool) bool {
			for end := time.Now().Add(max); time.Now().Before(end); {
				if until() {
					return true
				}
				if !app.Running() {
					t.Fatal("the loop ended: ", app.Err())
				}
				for ev := range app.PollTimeout(10 * time.Millisecond) {
					root.Step(ev)
				}
				if err := root.Step(nil); err != nil {
					t.Fatal(err)
				}
			}
			return false
		}
		run(300*time.Millisecond, func() bool { return false })
		text, answers := "", 0
		d := root.Prompt("New account name", "Shown in the tray menu:", "Work", "", func(s string, ok bool) {
			if ok {
				text = s
			}
			answers++
		})
		w := d.Window()
		if w == nil {
			t.Fatal("no window opened")
		}
		if !run(3*time.Second, w.Focused) {
			// A desktop may refuse the focus to a program in the
			// background, so this is no fault of ours.
			t.Log("the dialog did not get the keyboard")
		}
		run(300*time.Millisecond, func() bool { return false })
		x, y, ok := w.ScreenPosition()
		width, height := w.Size()
		t.Logf("window %d by %d at %d, %d (%v), focused %v", width, height, x, y, ok, w.Focused())
		if m, known := w.Monitor(); ok && known && runtime.GOOS == "windows" {
			if dx := float64(x) + float64(width)/2 - (m.WorkArea.X + m.WorkArea.W/2); math.Abs(dx) > 20 {
				t.Errorf("%v off the middle of %v", dx, m.WorkArea)
			}
		}
		app.Post(window.KeyEvent{Window: w, Key: window.KeyEnter, Pressed: true})
		app.Post(window.KeyEvent{Window: w, Key: window.KeyEnter})
		if !run(3*time.Second, func() bool { return answers > 0 }) || text != "Work" {
			t.Errorf("%d answers, %q", answers, text)
		}
		run(300*time.Millisecond, func() bool { return false })
		if !w.Closed() || !app.Running() {
			t.Errorf("window closed: %v; the program still runs: %v", w.Closed(), app.Running())
		}
	})
}
