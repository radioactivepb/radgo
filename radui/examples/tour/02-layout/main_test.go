package main

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// tol absorbs the difference between processors' anti-aliasing.
var tol = widgettest.Tolerance{Channel: 8, Pixels: 40}

func TestLayout(t *testing.T) {
	h := widgettest.New(t, newView(nil), &widgettest.Options{Width: 420, Height: 320, Scale: 2})
	field := h.Find(a11y.RoleTextField, "New item")
	add := h.Find(a11y.RoleButton, "Add")
	if f, a := field.Bounds(), add.Bounds(); f.Y != a.Y || f.W < 2*a.W {
		t.Errorf("the field %v does not fill the row beside the button %v", f, a)
	}
	if n := len(h.FindAll(a11y.RoleCheckBox, "")); n != 3 {
		t.Errorf("%d items", n)
	}
	status := h.Find(a11y.RoleLabel, "Nothing to pack yet").Bounds()
	if status.Y+status.H < 320-16-1 {
		t.Errorf("the status %v is not at the bottom", status)
	}
	h.Golden("testdata/window.png", tol)
}
