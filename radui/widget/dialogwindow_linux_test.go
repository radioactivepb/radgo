//go:build linux

package widget

import (
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radui/internal/x11/x11test"
	"git.radon.win/radon/radgo/radui/window"
)

// TestDialogWindowOnX11 shows a Confirm in a real window, on a fake X
// server: an owned, modal window titled with the dialog's title; the
// owner Root routes the dialog window's events to the dialog's Root
// (Step, and a rootSet, as Run does); the owner's input is held back;
// Escape cancels and closes the window.
func TestDialogWindowOnX11(t *testing.T) {
	s := x11test.New(t, x11test.Options{})
	t.Setenv("DISPLAY", s.Display)
	t.Setenv("XAUTHORITY", filepath.Join(t.TempDir(), "none"))
	t.Setenv("RADUI_BACKEND", "x11")
	t.Setenv("RADUI_X11_NOSHM", "")
	app := window.NewApp()
	if app.Err() != nil {
		t.Fatal(app.Err())
	}
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "main", Width: 200, Height: 120})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	r.SetContent(NewLabel("main"))
	r.DialogWindows = true
	var result []bool
	d := r.Confirm("Delete?", "It cannot be undone.", "", "", func(ok bool) { result = append(result, ok) })
	dw := d.Window()
	if dw == nil {
		t.Fatal("Confirm did not open a dialog window")
	}
	if dw.Owner() != w || !dw.Modal() || dw.Title() != "Delete?" {
		t.Errorf("dialog window: owner %v modal %v title %q", dw.Owner() == w, dw.Modal(), dw.Title())
	}
	if ww, _ := dw.Size(); ww < 320 {
		t.Errorf("dialog window %d wide, want at least 320", ww)
	}
	set := newRootSet([]*Root{r})
	if set.rootOf(dw) != r {
		t.Error("the run loop's root set does not route the dialog window to its owner's Root")
	}
	tool, err := app.NewWindow(window.Options{Title: "tool", Width: 100, Height: 80, Owner: w})
	if err != nil {
		t.Fatal(err)
	}
	if set.rootOf(tool) != nil {
		t.Error("an owned window the app opened itself is routed to the owner's Root")
	}
	tool.Close()
	picker, err := app.NewWindow(window.Options{Title: "picker", Width: 100, Height: 80, Owner: dw})
	if err != nil {
		t.Fatal(err)
	}
	if set.rootOf(picker) != nil {
		t.Error("a window the app opened, owned by a dialog window, is routed to a Root")
	}
	picker.Close()
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	r.Step(window.KeyEvent{Window: dw, Key: window.KeyEscape, Pressed: true})
	if len(result) != 1 || result[0] || d.Window() != nil || !dw.Closed() {
		t.Errorf("Escape: result %v, window closed %v", result, dw.Closed())
	}
	// Closing the owner's window closes an open dialog window, without
	// its callback.
	d = r.Confirm("Again?", "", "", "", func(ok bool) { result = append(result, ok) })
	dw = d.Window()
	w.Close()
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if !dw.Closed() || d.Window() != nil || len(result) != 1 {
		t.Errorf("owner closed: dialog window closed %v, showing %v, results %v", dw.Closed(), d.Window() != nil, result)
	}
}
