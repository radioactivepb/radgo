package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/window"
)

type dragHost struct {
	*testHost
	accepted []string
}

func (h *dragHost) AcceptDrop(m string)              { h.accepted = append(h.accepted, m) }
func (h *dragHost) StartDrag(map[string][]byte) bool { return true }

func TestDropText(t *testing.T) {
	f := NewTextField("")
	lbl := NewLabel("not a target")
	host := &dragHost{testHost: newTestHost(300, 120)}
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(Column(f, lbl).WithPadding(Pad(10)).WithAlign(AlignStart))
	r.Layout()
	f.SetText("ab")
	fr, lr := f.WindowRect(), lbl.WindowRect()
	mimes := []string{"text/uri-list", "text/plain;charset=utf-8"}
	r.Handle(window.DropEvent{Kind: window.DropEnter, X: lr.X + 2, Y: lr.Y + 2, Mimes: mimes})
	r.Handle(window.DropEvent{Kind: window.DropMove, X: fr.X + fr.W - 5, Y: fr.Y + 5})
	if r.DropTarget() != f {
		t.Fatalf("drop target %v", r.DropTarget())
	}
	r.Handle(window.DropEvent{Kind: window.DropDrop, X: fr.X + fr.W - 5, Y: fr.Y + 5, Mime: "text/plain;charset=utf-8", Data: []byte("XY")})
	if f.Text() != "abXY" {
		t.Errorf("after drop %q", f.Text())
	}
	if len(host.accepted) < 2 || host.accepted[len(host.accepted)-1] != "" || host.accepted[len(host.accepted)-2] != "text/plain;charset=utf-8" {
		t.Errorf("accepted %q", host.accepted)
	}
}
