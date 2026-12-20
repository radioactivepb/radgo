//go:build windows

package window

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// TestWindowsOwnedModal opens a modal owned window and checks what
// Windows sees: the owner HWND, no task bar entry (WS_EX_APPWINDOW
// cleared), no minimize or maximize box, and the owner disabled while
// the dialog is shown, enabled again when it is hidden and when it
// closes. A nested modal window keeps its own owner disabled.
func TestWindowsOwnedModal(t *testing.T) {
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skip(err)
	}
	defer a.Close()
	owner, err := a.NewWindow(Options{Title: "owner", Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	d, err := a.NewWindow(Options{Title: "dialog", Width: 200, Height: 100, Owner: owner, Modal: true})
	if err != nil {
		t.Fatal(err)
	}
	oh, dh := win32.HWND(owner.Native()), win32.HWND(d.Native())
	var gotOwner win32.HWND
	var ex, style uintptr
	var enabled bool
	ui := func(f func()) { d.be.(winWin).call(f) }
	ui(func() {
		gotOwner = win32.GetWindow(dh, win32.GW_OWNER)
		ex = win32.GetWindowLongPtr(dh, win32.GWL_EXSTYLE)
		style = win32.GetWindowLongPtr(dh, win32.GWL_STYLE)
		enabled = win32.IsWindowEnabled(oh)
	})
	if gotOwner != oh {
		t.Errorf("GW_OWNER = %#x, want the owner %#x", gotOwner, oh)
	}
	if ex&win32.WS_EX_APPWINDOW != 0 {
		t.Error("dialog has WS_EX_APPWINDOW: it would be in the task bar")
	}
	if style&(win32.WS_MINIMIZEBOX|win32.WS_MAXIMIZEBOX) != 0 {
		t.Errorf("dialog style %#x has a minimize or maximize box", style)
	}
	if enabled {
		t.Error("owner enabled while the modal dialog is shown")
	}

	nested, err := a.NewWindow(Options{Owner: d, Modal: true})
	if err != nil {
		t.Fatal(err)
	}
	ui(func() { enabled = win32.IsWindowEnabled(dh) })
	if enabled {
		t.Error("dialog enabled while its nested modal dialog is shown")
	}
	nested.Close()
	ui(func() { enabled = win32.IsWindowEnabled(dh) })
	if !enabled {
		t.Error("dialog still disabled after its nested dialog closed")
	}

	d.Hide()
	ui(func() { enabled = win32.IsWindowEnabled(oh) })
	if !enabled {
		t.Error("owner disabled while the modal dialog is hidden")
	}
	d.Show()
	ui(func() { enabled = win32.IsWindowEnabled(oh) })
	if enabled {
		t.Error("owner enabled after the modal dialog was shown again")
	}
	d.Close()
	ui(func() { enabled = win32.IsWindowEnabled(oh) })
	if !enabled {
		t.Error("owner still disabled after the modal dialog closed")
	}

	// A modeless owned window leaves its owner enabled.
	if _, err := a.NewWindow(Options{Owner: owner}); err != nil {
		t.Fatal(err)
	}
	ui(func() { enabled = win32.IsWindowEnabled(oh) })
	if !enabled {
		t.Error("a modeless owned window disabled its owner")
	}
}
