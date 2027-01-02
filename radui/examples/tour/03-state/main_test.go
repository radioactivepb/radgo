package main

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/examples/tour/packing"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// tol absorbs the difference between processors' anti-aliasing.
var tol = widgettest.Tolerance{Channel: 8, Pixels: 40}

func TestAddAndPack(t *testing.T) {
	list := &packing.List{}
	h := widgettest.New(t, widget.NewLabel(""), &widgettest.Options{Width: 420, Height: 320, Scale: 2})
	h.Root().SetContent(newView(h.Root(), list))
	h.Settle(50)

	h.Type("Passport") // the field has the focus
	h.Press(window.KeyEnter, 0)
	h.Type("Wool socks")
	h.Find(a11y.RoleButton, "Add").Click()
	h.Press(window.KeyEnter, 0) // an empty field adds nothing
	h.Type("Head torch")
	h.Press(window.KeyEnter, 0)
	h.Find(a11y.RoleCheckBox, "Passport").Click()
	h.Find(a11y.RoleLabel, "1 of 3 packed")
	if len(list.Items) != 3 || !list.Items[0].Packed || list.Items[1].Packed {
		t.Fatalf("items %+v", list.Items)
	}
	h.Golden("testdata/window.png", tol)
}
