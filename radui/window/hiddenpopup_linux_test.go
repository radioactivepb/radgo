//go:build linux

package window

import "testing"

// A popup of a hidden window has no parent surface on Wayland, which the
// compositor answers by ending the connection.
func TestNoPopupOnHiddenWindow(t *testing.T) {
	s, _ := newRenderWl(t, renderWlOptions{serverDeco: true})
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.Hide()
	if _, err := w.NewPopup(PopupOptions{Width: 20, Height: 20}); err == nil {
		t.Error("NewPopup on a hidden window gave no error")
	}
	if err := w.be.(*wlWindow).b.conn.Roundtrip(); err != nil {
		t.Fatal(err)
	}
	for _, r := range s.requests("xdg_surface") {
		if r.op == 2 {
			t.Errorf("get_popup sent, parent %d", wle.Uint32(r.args[4:]))
		}
	}
}
