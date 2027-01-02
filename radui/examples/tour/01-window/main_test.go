package main

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// tol absorbs the difference between processors' anti-aliasing.
var tol = widgettest.Tolerance{Channel: 8, Pixels: 40}

func TestWindow(t *testing.T) {
	h := widgettest.New(t, widget.NewLabel(""), &widgettest.Options{Width: 420, Height: 320, Scale: 2})
	h.Root().SetContent(newView(h.Root()))
	h.Settle(50)
	h.Find(a11y.RoleHeading, "Packing list")
	h.Golden("testdata/window.png", tol)

	asked := false
	h.Root().OnClose = func() bool { asked = true; return false }
	h.Find(a11y.RoleButton, "Quit").Click()
	if !asked {
		t.Error("Quit did not ask to close")
	}
}
