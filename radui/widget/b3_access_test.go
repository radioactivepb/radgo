package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
)

// A request for a widget covered by a modal dialog is ignored; one for a
// widget in the dialog still works.
func TestHandleAccessModalScope(t *testing.T) {
	clicked, okClicked := 0, 0
	btn := NewButton("Delete", func() { clicked++ })
	r, _ := newTestRoot(t, 600, 400, btn)
	d := NewDialog("Title", NewLabel("body"))
	ok := d.AddButton("OK", ButtonNormal, func() bool { okClicked++; return false })
	r.ShowDialog(d)
	r.Layout()
	r.AccessTree("w")
	req := func(w Widget, act a11y.Action) a11y.Request {
		for k, x := range r.accessWidgets {
			if x == w {
				return a11y.Request{Kind: a11y.DoAction, Action: act, Node: uint64(k) << 32}
			}
		}
		t.Fatalf("%T not in access tree", w)
		return a11y.Request{}
	}
	r.HandleAccess(req(btn, a11y.Click))
	if clicked != 0 {
		t.Fatal("button under a modal dialog was clicked through the accessibility API")
	}
	r.HandleAccess(req(btn, a11y.Focus))
	if btn.Focused() {
		t.Fatal("focus moved under the modal dialog")
	}
	r.HandleAccess(req(ok, a11y.Click))
	if okClicked != 1 {
		t.Fatal("button inside the dialog did not receive the access click")
	}
}
