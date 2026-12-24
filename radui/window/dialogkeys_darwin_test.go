//go:build darwin

package window_test

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

const (
	codeEscape = 53
	codeSpace  = 49
	codeQ      = 12
	codeW      = 13
)

// keyWindow returns AppKit's key window and its number, 0 and 0 for none.
func keyWindow() (darwin.ID, int) {
	w := darwin.Class("NSApplication").Send("sharedApplication").Send("keyWindow")
	if w == 0 {
		return 0, 0
	}
	return w, int(w.SendUint("windowNumber"))
}

// press posts a key press and release to the key window, as the window
// server sends them.
func press(code uint16, flags uint64, chars string) {
	_, n := keyWindow()
	window.PostKey(n, true, code, flags, chars)
	window.PostKey(n, false, code, flags, chars)
}

// TestDialogWindowKeysE2E works a Prompt in a window of its own with the
// mouse and the keyboard (#111): a click opens it, Escape closes it and
// gives the keyboard back to the button, so Space opens it again, and
// Command-Q in it asks the main window to close and quits.
func TestDialogWindowKeysE2E(t *testing.T) {
	window.NeedE2E(t)
	window.OnMain(func() { dialogKeys(t, false) })
}

// dialogKeys runs the steps with the dialog in a window of its own, or
// with sheets as a sheet on the main one.
func dialogKeys(t *testing.T, sheets bool) {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	opened, cancelled, asked := 0, 0, 0
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	err := widget.RunApp(ctx, &widget.AppOptions{
		Window: window.Options{Title: "dialog keys", Width: 400, Height: 300},
	}, func(r *widget.Root) widget.Widget {
		r.DialogWindows, r.DialogSheets = true, sheets
		r.OnClose = func() bool { asked++; return true }
		button := widget.NewButton("Prompt", nil)
		button.OnClick = func() {
			opened++
			r.Prompt("Rename", "New name:", "notes.txt", "Rename", func(_ string, ok bool) {
				if !ok {
					cancelled++
				}
			})
		}
		main := r.Window()
		mainNumber := func() int {
			return int(darwin.ID(main.Native()).Send("window").SendUint("windowNumber"))
		}
		// wait runs next once ok holds, or fails after five seconds.
		var wait func(what string, ok func() bool, next func())
		wait = func(what string, ok func() bool, next func()) {
			deadline := time.Now().Add(5 * time.Second)
			var look func()
			look = func() {
				switch {
				case ok():
					r.After(200*time.Millisecond, next) // let it settle
				case time.Now().After(deadline):
					_, n := keyWindow()
					t.Errorf("%s: no; opened %d, cancelled %d, asked %d; key window %d, main %d (focused %v), focus on the button %v",
						what, opened, cancelled, asked, n, mainNumber(), main.Focused(), r.Focus() == widget.Widget(button))
					stop()
				default:
					r.After(50*time.Millisecond, look)
				}
			}
			look()
		}
		mainKey := func() bool { _, n := keyWindow(); return main.Focused() && n == mainNumber() }
		dialogKey := func(n int) func() bool {
			return func() bool {
				w, k := keyWindow()
				return opened == n && k != 0 && k != mainNumber() && (w.Send("sheetParent") != 0) == sheets
			}
		}
		type step struct {
			do   func()
			what string
			ok   func() bool
		}
		steps := []step{
			{func() {}, "the main window is key", mainKey},
			{func() {
				window.PostMouse(mainNumber(), window.EvLeftDown, 200, 130)
				window.PostMouse(mainNumber(), window.EvLeftUp, 200, 130)
			}, "a click opens the dialog", dialogKey(1)},
			{func() { press(codeEscape, 0, "\x1b") }, "Escape closes it and the main window is key again",
				func() bool { return cancelled == 1 && mainKey() }},
			{func() { press(codeSpace, 0, " ") }, "Space opens it again", dialogKey(2)},
			{func() { press(codeEscape, 0, "\x1b") }, "Escape after Space closes it",
				func() bool { return cancelled == 2 && mainKey() }},
			{func() { press(codeSpace, 0, " ") }, "Space opens it a third time", dialogKey(3)},
		}
		if sheets { // the app's Close item is not greyed for a sheet of its own
			steps = append(steps,
				step{func() { press(codeW, darwin.FlagCommand, "w") }, "Command-W closes it",
					func() bool { return cancelled == 3 && mainKey() }},
				step{func() { press(codeSpace, 0, " ") }, "Space opens it a fourth time", dialogKey(4)})
		}
		steps = append(steps, step{func() { press(codeQ, darwin.FlagCommand, "q") }, "Command-Q asks the main window to close",
			func() bool { return asked == 1 }})
		var run func()
		run = func() {
			if len(steps) == 0 {
				return
			}
			s := steps[0]
			steps = steps[1:]
			s.do()
			wait(s.what, s.ok, run)
		}
		run()
		return widget.Column(
			widget.NewMenuBar().AddMenu("File", &widget.MenuItem{
				Label: "Quit", Shortcut: "Primary+Q", Action: r.Close,
			}),
			widget.Grow(button, 1),
		).WithAlign(widget.AlignStretch)
	})
	if err != nil && ctx.Err() == nil {
		t.Error(err)
	}
	wantOpened, wantCancelled := 3, 2
	if sheets {
		wantOpened, wantCancelled = 4, 3
	}
	if ctx.Err() != nil || opened != wantOpened || cancelled != wantCancelled || asked != 1 {
		t.Errorf("opened %d, cancelled %d, asked to close %d, timed out %v; want %d, %d, 1, no",
			opened, cancelled, asked, ctx.Err() != nil, wantOpened, wantCancelled)
	}
}
