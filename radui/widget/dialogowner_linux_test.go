//go:build linux

package widget

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/window"
)

// The dialogs of a Root without a window belong to the window named with
// SetDialogOwner while it shows, answer through Run's loop beside that
// window's Root, and are cancelled when it closes (#682).
func TestDialogRootOwner(t *testing.T) {
	app, _ := dialogRootApp(t)
	win, err := app.NewWindow(window.Options{Title: "Main", Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	main := NewRoot(win, testTheme(t, Light))
	dialogs := NewDialogRoot(app, testTheme(t, Light))
	dialogs.SetDialogOwner(win)
	main.SetDialogOwner(win) // ignored: it has a window

	var got []bool
	var d *Dialog
	confirm := func() {
		d = dialogs.Confirm("Sign in?", "", "Sign in", "", func(ok bool) { got = append(got, ok) })
	}
	shown := func() bool { return d.Window() != nil }
	owner := func(want *window.Window) {
		if o := d.Window().Owner(); o != want {
			t.Errorf("after %d answers: owner %v, want %v", len(got), o, want)
		}
		if d.Window().Modal() {
			t.Error("the dialog is modal")
		}
	}
	answered := func(n int) func() bool { return func() bool { return len(got) == n } }
	runScript(t, app, newRootSet([]*Root{main, dialogs}), []func() bool{
		once(confirm),
		shown,
		once(func() {
			owner(win)
			// The answer reaches the dialog, not the owner's Root.
			clickAt(app, d.Window(), d.Default)
		}),
		answered(1),
		once(func() { win.Hide(); confirm() }),
		shown,
		once(func() {
			owner(nil)
			pressKey(app, d.Window(), window.KeyEscape)
		}),
		answered(2),
		once(func() { win.Show(); confirm() }),
		shown,
		once(func() { owner(win); win.Close() }),
		answered(3),
		once(confirm),
		shown,
		once(func() {
			owner(nil)
			clickAt(app, d.Window(), d.Default)
		}),
		answered(4),
	})
	if want := []bool{true, false, false, true}; !slices.Equal(got, want) {
		t.Errorf("answers %v, want %v", got, want)
	}
}

// The loop draws a Root without a window after the others, so that its
// dialog appears above a window opened just before it, also where the
// compositor does not reorder for an owner that appears later (#682).
func TestDialogRootDrawsLast(t *testing.T) {
	app, _ := dialogRootApp(t)
	win, err := app.NewWindow(window.Options{Title: "Main", Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	main := NewRoot(win, testTheme(t, Light))
	dialogs := NewDialogRoot(app, testTheme(t, Light))
	var order []string
	note := func(r *Root, name string) {
		done := false
		r.Animate(func(time.Time) bool {
			if !done {
				order, done = append(order, name), true
			}
			return false
		})
	}
	d := dialogs.Alert("Sign in", "", nil)
	note(main, "window")
	note(d.Root(), "dialog")
	runScript(t, app, newRootSet([]*Root{dialogs, main}), []func() bool{
		func() bool { return len(order) == 2 },
	})
	if want := []string{"window", "dialog"}; !slices.Equal(order, want) {
		t.Errorf("drawn %v, want %v", order, want)
	}
}
