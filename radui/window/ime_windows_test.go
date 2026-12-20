//go:build windows

package window

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// A password field detaches the window's input context, so no IME or
// text service sees the keys; leaving it attaches the context again
// (#159). It needs a desktop session.
func TestWindowsPasswordDetachesIME(t *testing.T) {
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skip(err)
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Width: 200, Height: 100})
	if err != nil {
		t.Skip(err)
	}
	h := w.be.(winWin)
	attached := func() (ok bool) {
		h.call(func() {
			if c := win32.ImmGetContext(h.ww.hwnd); c != 0 {
				win32.ImmReleaseContext(h.ww.hwnd, c)
				ok = true
			}
		})
		return ok
	}
	if !attached() {
		t.Skip("the window has no input context to begin with")
	}
	w.EnableTextInput(TextInputSpec{})
	if !attached() {
		t.Fatal("a plain field detached the input method")
	}
	w.EnableTextInput(TextInputSpec{Password: true})
	if attached() {
		t.Error("a password field left the input method attached")
	}
	w.EnableTextInput(TextInputSpec{Password: true, Cursor: 1})
	if attached() {
		t.Error("a caret update in the password field attached the input method")
	}
	w.DisableTextInput()
	if !attached() {
		t.Error("leaving the password field did not attach the input method again")
	}
}
