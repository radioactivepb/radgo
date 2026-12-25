package widget

import (
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// stateTestHost is a test host that reports a window state.
type stateTestHost struct {
	*testHost
	state window.WindowState
}

func (h *stateTestHost) State() window.WindowState { return h.state }

// Dialog windows are sheets only when asked (Root.DialogSheets), by
// ShowDialogWindow and by every ShowDialog with DialogWindows, and so
// are the dialogs shown from them.
func TestDialogSheets(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, made := dialogFactory(nil)
	r.newDialogHost = f

	d := r.Alert("Plain", "In the window.", nil)
	if d.layer == nil {
		t.Fatal("dialogs are not drawn inside the window by default")
	}
	d.Close()
	r.DialogWindows = true
	r.Alert("Window", "A window.", nil).Close()
	if len(*made) != 1 || (*made)[0].sheet {
		t.Fatalf("a dialog window is a sheet by default (%d windows)", len(*made))
	}

	// Alone, DialogSheets changes nothing about where ShowDialog shows.
	r.DialogWindows, r.DialogSheets = false, true
	d = r.Alert("Layer", "In the window.", nil)
	if d.layer == nil || len(*made) != 1 {
		t.Fatal("DialogSheets alone made ShowDialog open a window")
	}
	d.Close()

	outer := NewDialog("Outer", NewLabel("B"))
	if err := r.ShowDialogWindow(outer); err != nil {
		t.Fatal(err)
	}
	r.DialogWindows = true
	if len(*made) != 2 || !(*made)[1].sheet {
		t.Fatalf("ShowDialogWindow with DialogSheets did not ask for a sheet (%d windows)", len(*made))
	}
	// A dialog shown from the sheet is a sheet on it.
	inner := NewDialog("Inner", NewLabel("C"))
	outer.Root().DialogWindows = true
	outer.Root().ShowDialog(inner)
	if len(*made) != 3 || !(*made)[2].sheet || (*made)[2].owner != (*made)[1] {
		t.Fatalf("a dialog of a sheet is not a sheet on it (%d windows)", len(*made))
	}
	outer.Close() // the inner one moves to r, and stays a sheet
	if len(*made) != 4 || !(*made)[3].sheet || (*made)[3].owner != r.host {
		t.Errorf("the dialog over a closed sheet did not come back as a sheet (%d windows)", len(*made))
	}
}

// Tool windows hand DialogSheets to their dialogs.
func TestDialogSheetsFromToolWindow(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, made := dialogFactory(nil)
	tf, _ := toolFactory(nil)
	r.newDialogHost, r.newToolHost = f, tf
	r.DialogWindows, r.DialogSheets = true, true
	tool, err := r.OpenToolWindow(NewLabel("tool"), nil)
	if err != nil {
		t.Fatal(err)
	}
	tool.Alert("From a tool", "A sheet.", nil)
	if len(*made) != 1 || !(*made)[0].sheet {
		t.Errorf("a tool window's dialog is not a sheet (%d windows)", len(*made))
	}
}

// A fullscreen window has its dialogs drawn inside it, unless they are
// sheets and the platform has those.
func TestDialogSheetsFullscreen(t *testing.T) {
	for _, tc := range []struct {
		name            string
		sheets, can     bool
		window, factory bool
	}{
		{name: "no sheets", can: true},
		{name: "sheets elsewhere", sheets: true},
		{name: "sheets on a Mac", sheets: true, can: true, window: true},
	} {
		h := &stateTestHost{testHost: newTestHost(400, 300)}
		r := NewRoot(h, testTheme(t, Light))
		r.SetContent(NewLabel("main"))
		f, made := dialogFactory(nil)
		r.newDialogHost, r.canSheet = f, tc.can
		r.DialogWindows, r.DialogSheets = true, tc.sheets
		r.Alert("Windowed", "Not fullscreen.", nil).Close()
		if len(*made) != 1 {
			t.Errorf("%s: %d windows while not fullscreen, want 1", tc.name, len(*made))
			continue
		}
		h.state.Fullscreen = true
		d := r.Alert("Full", "Fullscreen.", nil)
		if got := d.child != nil; got != tc.window || (d.layer != nil) == tc.window {
			t.Errorf("%s: in a window %v, want %v", tc.name, got, tc.window)
		}
	}
}

// A sheet that cannot open falls back to the dialog in the window, as
// any dialog window does.
func TestDialogSheetsFallback(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	r.newDialogHost, _ = dialogFactory(errors.New("no window"))
	r.DialogWindows, r.DialogSheets = true, true
	if d := r.Alert("T", "B", nil); d.layer == nil || d.child != nil {
		t.Error("no layer when the sheet's window did not open")
	}
}
