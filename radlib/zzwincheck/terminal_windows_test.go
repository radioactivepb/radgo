package zzwincheck

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/terminal"
	"git.radon.win/radon/radgo/radui/window"
)

// uiCall runs f on the UI goroutine of a running app. It returns false,
// with the test failed, when the loop does not run it.
type uiCall func(what string, f func()) bool

// runApp runs an app with one window and, beside it, drive, which reaches
// the UI goroutine through ui. The app is ended when drive returns. drive
// is not on the test's goroutine: no t.Fatal in it.
func runApp(t *testing.T, o window.Options, build func(r *widget.Root) widget.Widget, drive func(r *widget.Root, ui uiCall)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	roots := make(chan *widget.Root, 1)
	drove := make(chan struct{})
	go func() {
		defer close(drove)
		var root *widget.Root
		select {
		case root = <-roots:
		case <-ctx.Done():
			return
		}
		defer cancel()
		drive(root, func(what string, f func()) bool {
			done := make(chan struct{})
			root.Post(func() {
				defer close(done)
				f()
			})
			select {
			case <-done:
				return true
			case <-time.After(20 * time.Second):
				t.Errorf("HUNG: the UI loop did not finish %q within 20 s", what)
				return false
			case <-ctx.Done():
				t.Errorf("the app ended before %q ran", what)
				return false
			}
		})
	}()
	err := widget.RunApp(ctx, &widget.AppOptions{Window: o}, func(r *widget.Root) widget.Widget {
		w := build(r)
		roots <- r
		return w
	})
	cancel()
	<-drove
	t.Log("RunApp returned:", errText(err))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("RunApp: %s, want context.Canceled", errText(err))
	}
}

var shellSize = regexp.MustCompile(`size(\d)=(\d+)x(\d+);`)

// TestTerminalViewInWindow runs cmd.exe in a terminal.View in a real
// window: echo, resize, the text stays and the shell has the new size.
func TestTerminalViewInWindow(t *testing.T) {
	isolated(t, 4*time.Minute, func(t *testing.T) {
		needDesktop(t)
		var v *terminal.View
		var startErr, exitErr error
		exited := make(chan struct{})
		dir := os.TempDir() // the one the parent process made and removes
		runApp(t, window.Options{Title: "zzwincheck terminal", Width: 900, Height: 560}, func(*widget.Root) widget.Widget {
			v = terminal.NewView(nil)
			v.OnExit = func(err error) {
				exitErr = err
				close(exited)
			}
			c := exec.Command("cmd.exe", "/d", "/q", "/k")
			c.Dir = dir
			startErr = v.Start(c)
			return v
		}, func(root *widget.Root, ui uiCall) {
			var cols, rows int
			var screen string
			read := func() bool {
				return ui("read the screen", func() {
					cols, rows = v.Size()
					screen = v.Screen().MainText(0)
				})
			}
			dump := func() string {
				s := screen
				if len(s) > 800 {
					s = s[len(s)-800:]
				}
				return redact(s)
			}
			waitText := func(s string, d time.Duration) bool {
				for end := time.Now().Add(d); read(); time.Sleep(50 * time.Millisecond) {
					if strings.Contains(screen, s) {
						return true
					}
					if time.Now().After(end) {
						t.Errorf("%q not on the screen after %v; grid %dx%d; screen ends %q", s, d, cols, rows, dump())
						break
					}
				}
				return false
			}
			send := func(s string) bool { return ui("Send", func() { v.Send([]byte(s)) }) }
			defer ui("View.Close", func() { v.Close() })

			if startErr != nil {
				t.Error("View.Start:", errText(startErr))
				return
			}
			if !send("echo zz^mark1\r") || !waitText("zzmark1", 30*time.Second) {
				return
			}
			t.Logf("echo on the screen; grid %dx%d", cols, rows)

			// shellSees asks the shell for its size.
			shellSees := func(n int) bool {
				cmd := fmt.Sprintf(`powershell -NoLogo -NoProfile -Command "'size%d='+[Console]::WindowWidth+'x'+[Console]::WindowHeight+';'"`, n)
				if !send(cmd + "\r") {
					return false
				}
				tag := fmt.Sprintf("size%d=", n)
				for end := time.Now().Add(45 * time.Second); read(); time.Sleep(100 * time.Millisecond) {
					for _, m := range shellSize.FindAllStringSubmatch(screen, -1) {
						if m[1] != fmt.Sprint(n) {
							continue
						}
						got, want := m[2]+"x"+m[3], fmt.Sprintf("%dx%d", cols, rows)
						t.Logf("%s shell sees %s, the View's grid is %s", tag, got, want)
						if got != want {
							t.Errorf("shell size %s, View grid %s", got, want)
						}
						return true
					}
					if time.Now().After(end) {
						t.Errorf("no %s answer; screen ends %q", tag, dump())
						break
					}
				}
				return false
			}
			if !shellSees(1) {
				return
			}
			for i, size := range [][2]int{{600, 360}, {1000, 640}} {
				oldCols, oldRows := cols, rows
				var err error
				var ww, wh int
				if !ui("SetSize", func() {
					err = root.Window().SetSize(size[0], size[1])
					ww, wh = root.Window().Size()
				}) {
					return
				}
				t.Logf("window.SetSize(%d, %d): %s; Size now %dx%d", size[0], size[1], errText(err), ww, wh)
				for end := time.Now().Add(10 * time.Second); read() && cols == oldCols && rows == oldRows && time.Now().Before(end); {
					time.Sleep(50 * time.Millisecond)
				}
				time.Sleep(time.Second) // the console repaints
				if !read() {
					return
				}
				t.Logf("grid %dx%d -> %dx%d; \"zzmark1\" on screen and history %d time(s)", oldCols, oldRows, cols, rows, strings.Count(screen, "zzmark1"))
				if cols == oldCols && rows == oldRows {
					t.Error("the grid did not change with the window")
				}
				if !strings.Contains(screen, "zzmark1") {
					t.Errorf("the text did not survive the resize; screen %q", dump())
				}
				if !shellSees(i + 2) {
					return
				}
			}
			if !send("exit\r") {
				return
			}
			select {
			case <-exited:
				t.Log("OnExit after exit:", errText(exitErr))
				if exitErr != nil {
					t.Error("OnExit error:", errText(exitErr))
				}
			case <-time.After(20 * time.Second):
				t.Error("OnExit did not run within 20 s of exit")
			}
		})
	})
}
