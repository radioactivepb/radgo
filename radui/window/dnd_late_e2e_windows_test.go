//go:build windows

package window_test

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// TestWinLateDropE2E drops a file from another process on the right one of
// two lists with the real mouse. The process gives the file only later, as
// the new Outlook does with a mail (#241), and meanwhile a row is dragged
// inside the window: the file still has to reach the list it was dropped
// on (#305). Run it with RADUI_E2E=1; it uses the mouse for about 5
// seconds a case.
func TestWinLateDropE2E(t *testing.T) {
	if os.Getenv(testutil.E2EEnv) == "" {
		t.Skip("set " + testutil.E2EEnv + "=1 to run")
	}
	testutil.NeedMouse(t)
	for _, c := range []struct {
		name          string
		drag, running bool // a row is dragged; the file comes while it is
		remove        bool // the list is gone by then
	}{
		{name: "no other drag"},
		{name: "after a drag inside the window", drag: true},
		{name: "during a drag inside the window", drag: true, running: true},
		{name: "list removed", remove: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "a mail.eml")
			if err := os.WriteFile(file, []byte("Subject: test\r\n\r\nHello\r\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			theme, err := widget.NewTheme(widget.Light)
			if err != nil {
				t.Fatal(err)
			}
			a := window.NewApp()
			if err := a.Err(); err != nil {
				t.Skip(err)
			}
			defer a.Close()
			w, err := a.NewWindow(window.Options{Title: "radui late drop", Width: 500, Height: 300, Positioned: true, ScreenX: 320, ScreenY: 80})
			if err != nil {
				t.Fatal(err)
			}

			var log []string
			note := func(format string, args ...any) { log = append(log, fmt.Sprintf(format, args...)) }
			list := func(name string) *widget.List {
				l := widget.NewList(8, func(i int) string { return fmt.Sprint(name, " ", i) })
				l.OnDragOver = func(*widget.Drag, widget.DropAt) window.DragAction { return window.DragCopy }
				l.OnDrop = func(d *widget.Drag, _ widget.DropAt, _ window.DragAction) {
					if d.Source != nil {
						note("row on %s", name)
						return
					}
					note("%q on %s", d.Files, name)
				}
				return l
			}
			left, right := list("left"), list("right")
			// What happens to the row's drag, for the log of a failure: it
			// also ends when the window loses the keyboard.
			start := time.Now()
			var story []string
			tell := func(format string, args ...any) {
				story = append(story, fmt.Sprintf("%5d ms ", time.Since(start).Milliseconds())+fmt.Sprintf(format, args...))
			}
			left.OnDragStart = func([]int) *widget.Drag {
				tell("the row's drag starts")
				return &widget.Drag{OnEnd: func(a window.DragAction) { tell("the row's drag ends: %v", a) }}
			}
			r := widget.NewRoot(w, theme)
			r.SetContent(widget.Row(widget.Grow(left, 1), widget.Grow(right, 1)).WithPadding(widget.Pad(10)))
			run := func(d time.Duration) {
				for end := time.Now().Add(d); time.Now().Before(end); {
					for ev := range a.PollTimeout(10 * time.Millisecond) {
						switch e := ev.(type) {
						case window.FocusEvent:
							tell("focus %v, in front is a window of class %q", e.Focused, window.ForegroundClass())
						case window.ButtonEvent:
							tell("button %v at %.0f,%.0f", e.Pressed, e.X, e.Y)
						case window.DropEvent:
							if e.Kind != window.DropMove || e.Released {
								tell("drop event %v, released %v", e.Kind, e.Released)
							}
						case window.PointerEvent:
							if e.Kind != window.PointerMove {
								tell("pointer event %v", e.Kind)
							}
						}
						if err := r.Step(ev); err != nil {
							t.Fatal(err)
						}
					}
					if err := r.Step(nil); err != nil {
						t.Fatal(err)
					}
				}
			}
			run(500 * time.Millisecond)
			const asyncWindowPos = 0x4000 // SWP_ASYNCWINDOWPOS: our UI thread runs only while the app polls
			win32.SetWindowPos(win32.HWND(w.Native()), win32.HWND_TOPMOST, 0, 0, 0, 0,
				win32.SWP_NOMOVE|win32.SWP_NOSIZE|win32.SWP_NOACTIVATE|asyncWindowPos)
			run(200 * time.Millisecond)
			at := func(x, y float64) [2]float64 {
				p := win32.ClientToScreen(win32.HWND(w.Native()), win32.Point{X: int32(x * w.Scale()), Y: int32(y * w.Scale())})
				return [2]float64{float64(p.X), float64(p.Y)}
			}
			onList := func(l *widget.List, y float64) [2]float64 {
				b := l.WindowRect()
				return at(b.X+60, b.Y+y)
			}

			// The other program, to the left of the window.
			corner := at(0, 0)
			cmd := exec.Command(os.Args[0], "-test.run=^TestLateDropSourceProcess$")
			cmd.Env = append(os.Environ(),
				fmt.Sprintf("RADUI_TEST_LATE_SOURCE=%d %d 200 200", int(corner[0])-240, int(corner[1])),
				"RADUI_TEST_LATE_FILE="+file)
			// Without a console it could get a new one, and a terminal window
			// that takes the front while the test drags.
			const createNoWindow = 0x08000000
			cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = os.Stderr // why it ended, if it does
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				in.Close()
				cmd.Process.Kill()
				cmd.Wait()
			}()
			said := make(chan string, 100)
			go func() {
				defer close(said)
				for s := bufio.NewScanner(out); s.Scan(); {
					if s.Text() != "" {
						said <- s.Text()
					}
				}
			}()
			wait := func(what string) {
				t.Helper()
				for end := time.Now().Add(20 * time.Second); time.Now().Before(end); run(20 * time.Millisecond) {
					select {
					case s, ok := <-said:
						if !ok {
							t.Fatalf("the source ended before it said %q", what)
						}
						t.Log(s)
						if strings.HasPrefix(s, "source: "+what) {
							return
						}
					default:
					}
				}
				t.Fatalf("the source did not say %q; the lists got %q\n%s", what, log, strings.Join(story, "\n"))
			}
			wait("ready")
			run(300 * time.Millisecond)

			from := [2]float64{corner[0] - 140, corner[1] + 60}
			// A click first, so that it is in front, as a program in use is.
			testutil.DragMouse(run, from)
			under := window.WindowNameAt(from)
			testutil.DragMouse(run, from, [2]float64{from[0] + 30, from[1] + 40}, onList(right, 20), onList(right, 70))
			t.Logf("dragged from %s to %s", under, window.WindowNameAt(onList(right, 70)))
			// Not for the end of its DoDragDrop: it can be asked before that
			// has returned, which it then does only once it has answered.
			wait("asked")
			if r.DropTarget() != widget.Widget(right) {
				t.Fatalf("the drop waits on %v, want the right list", r.DropTarget())
			}
			if len(log) != 0 {
				t.Fatalf("the lists got %q before the file was there", log)
			}
			arrive := func() {
				if _, err := in.Write([]byte("go\n")); err != nil {
					t.Error(err)
				}
			}
			want := []string{fmt.Sprintf("%q on right", []string{file})}
			switch {
			case c.running:
				testutil.DragMouseWatched(run, func() {
					arrive()
					time.Sleep(2 * time.Second) // the row is held meanwhile
				}, onList(left, 20), onList(left, 60), onList(left, 120))
				want = append(want, "row on left")
			case c.drag:
				testutil.DragMouse(run, onList(left, 20), onList(left, 60), onList(left, 120))
				want = append([]string{"row on left"}, want...)
				run(300 * time.Millisecond)
				arrive()
			case c.remove:
				r.SetContent(left)
				run(300 * time.Millisecond)
				arrive()
				want = nil
			default:
				arrive()
			}
			for end := time.Now().Add(5 * time.Second); len(log) < len(want) && time.Now().Before(end); {
				run(50 * time.Millisecond)
			}
			run(time.Second) // and nothing more comes
			if strings.Join(log, "\n") != strings.Join(want, "\n") {
				t.Errorf("the lists got %q, want %q\n%s", log, want, strings.Join(story, "\n"))
			}
			if len(want) == 0 {
				return
			}
			if _, err := os.Stat(file); err != nil {
				t.Error(err)
			}
			if tgt := r.DropTarget(); tgt != nil {
				t.Errorf("a drop still waits on %v", tgt)
			}
		})
	}
}
