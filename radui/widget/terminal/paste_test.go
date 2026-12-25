package terminal

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// lateHost is a host whose clipboard is another program's: the test
// answers the requests.
type lateHost struct {
	*bufHost
	asked []window.ClipboardRequest
}

func (h *lateHost) RequestClipboard(q window.ClipboardRequest) int {
	h.asked = append(h.asked, q)
	return len(h.asked)
}
func (h *lateHost) CancelClipboard(int) {}

// What is typed while a paste is on its way reaches the program after it.
func TestViewPasteLate(t *testing.T) {
	v := NewView(nil)
	th, _ := widgettest.Theme(widget.Dark)
	host := &lateHost{bufHost: &bufHost{w: 500, h: 300, scale: 1, bufs: make([]*gfx.Surface, 1), shown: make([]int, 1)}}
	r := widget.NewRoot(host, th)
	r.SetContent(v)
	p := newPipeRW()
	v.Attach(p)
	defer v.Close()
	r.Frame()
	v.Focus()
	mods := window.ModCtrl | window.ModShift
	if isMac {
		mods = window.ModSuper
	}
	typed := func(s string) { r.Handle(window.TextEvent{Text: s}) }
	typed("a")
	r.Handle(window.KeyEvent{Key: window.KeyV, Pressed: true, Mods: mods})
	typed("b")
	r.Handle(window.KeyEvent{Key: window.KeyEnter, Pressed: true})
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 20, Y: 20})
	r.Handle(window.ButtonEvent{Button: window.ButtonMiddle, Pressed: true, X: 20, Y: 20})
	r.Handle(window.ButtonEvent{Button: window.ButtonMiddle, X: 20, Y: 20})
	typed("c")
	if got := p.take(t, 1); got != "a" || len(host.asked) != 1 {
		t.Fatalf("before the text came: %q, %d requests", got, len(host.asked))
	}
	r.Handle(window.ClipboardEvent{ID: 1, Type: window.MimeText, Data: []byte("x\ny")})
	if got := p.take(t, 5); got != "x\ryb\r" || len(host.asked) != 2 || !host.asked[1].Primary {
		t.Fatalf("paste: %q, requests %+v", got, host.asked)
	}
	r.Handle(window.ClipboardEvent{ID: 2, Type: window.MimeText, Data: []byte("P")})
	if got := p.take(t, 2); got != "Pc" {
		t.Fatalf("middle button: %q", got)
	}
}
