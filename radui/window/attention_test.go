package window

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// TestAttentionFake checks the backend-independent part of
// RequestAttention: shown top-level windows ask the backend; hidden and
// closed windows and popups do not.
func TestAttentionFake(t *testing.T) {
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	fw := w.be.(*fakeWindow)
	if !w.RequestAttention() || !w.RequestAttention() || fw.attention != 2 {
		t.Fatalf("RequestAttention on a shown window: %d backend calls, want 2", fw.attention)
	}
	p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 1, Y: 1}, Width: 10, Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	if p.RequestAttention() {
		t.Error("a popup took RequestAttention")
	}
	w.Hide()
	if w.RequestAttention() {
		t.Error("a hidden window took RequestAttention")
	}
	w.Show()
	w.Close()
	if w.RequestAttention() {
		t.Error("a closed window took RequestAttention")
	}
	if fw.attention != 2 {
		t.Errorf("%d backend calls, want 2", fw.attention)
	}
}
