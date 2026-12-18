//go:build windows

package window

import (
	"testing"

	"git.radon.win/radon/radlib-go/v2/sys/win32"
)

// A window's input context is attached only while a text field that is
// not a password field has text input on, so no IME or text service sees
// the keys of a password field or of a window without a field (#50,
// #159). It needs a desktop session.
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
	if attached() {
		t.Error("a new window has the input method attached before EnableTextInput")
	}
	w.EnableTextInput(TextInputSpec{})
	if !attached() {
		t.Skip("a plain field got no input context (no input method installed?)")
	}
	w.EnableTextInput(TextInputSpec{Password: true})
	if attached() {
		t.Error("a password field left the input method attached")
	}
	w.EnableTextInput(TextInputSpec{Password: true, Cursor: 1})
	if attached() {
		t.Error("a caret update in the password field attached the input method")
	}
	w.EnableTextInput(TextInputSpec{})
	if !attached() {
		t.Error("leaving the password field for a plain one did not attach the input method again")
	}
	w.DisableTextInput()
	if attached() {
		t.Error("DisableTextInput left the input method attached")
	}
}
