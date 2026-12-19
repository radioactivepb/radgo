package window

import "testing"

// portalHandleWindow is a fake window backend with a portal handle.
type portalHandleWindow struct {
	fakeWindow
	handle string
}

func (p *portalHandleWindow) exportHandle() string { return p.handle }

// TestPortalHandle: a window gives its backend's handle, a popup its
// top-level window's, and a closed window none (#248).
func TestPortalHandle(t *testing.T) {
	top := &Window{be: &portalHandleWindow{handle: "x11:4a00007"}}
	popup := &Window{be: &portalHandleWindow{handle: "x11:popup"}, parent: top}
	if got := top.PortalHandle(); got != "x11:4a00007" {
		t.Errorf("window: %q", got)
	}
	if got := popup.PortalHandle(); got != "x11:4a00007" {
		t.Errorf("popup: %q, want its parent's", got)
	}
	popup.closed = true
	if got := popup.PortalHandle(); got != "" {
		t.Errorf("closed popup: %q, want none", got)
	}
	popup.closed = false
	top.closed = true
	if got := popup.PortalHandle(); got != "" {
		t.Errorf("closed parent: %q", got)
	}
	if got := (&Window{}).PortalHandle(); got != "" {
		t.Errorf("no backend: %q", got)
	}
}
