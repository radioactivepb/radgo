package main

import (
	"strings"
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

// sample is a list to start from.
func sample() *packing.List {
	return &packing.List{Items: []packing.Item{
		{Name: "Passport", Packed: true}, {Name: "Wool socks"}, {Name: "Head torch"},
	}}
}

// start shows list in a window of the tour's size.
func start(t *testing.T, list *packing.List) *widgettest.Harness {
	t.Helper()
	h := widgettest.New(t, widget.NewLabel(""), &widgettest.Options{Width: 480, Height: 360, Scale: 2})
	h.Root().SetContent(newView(h.Root(), list))
	h.Settle(50)
	return h
}

func names(list *packing.List) string {
	var s []string
	for _, it := range list.Items {
		s = append(s, it.Name)
	}
	return strings.Join(s, ", ")
}

// press clicks the last button named name: a dialog's, when one is open.
func press(h *widgettest.Harness, name string) {
	all := h.FindAll(a11y.RoleButton, name)
	all[len(all)-1].Click()
}

func TestRemoveAsks(t *testing.T) {
	list := sample()
	h := start(t, list)
	press(h, "Remove")
	press(h, "OK") // nothing selected

	h.Find(a11y.RoleLabel, "Wool socks").Click()
	press(h, "Remove")
	h.Settle(100)
	h.Golden("testdata/window.png", tol)
	h.Press(window.KeyEscape, 0)
	if got := names(list); got != "Passport, Wool socks, Head torch" {
		t.Fatalf("after Escape: %s", got)
	}
	press(h, "Remove")
	press(h, "Remove")
	if got := names(list); got != "Passport, Head torch" {
		t.Fatalf("after Remove: %s", got)
	}
}

func TestRename(t *testing.T) {
	list := sample()
	h := start(t, list)
	x, y := h.Find(a11y.RoleLabel, "Head torch").Center()
	h.DoubleClick(x, y)
	h.Type("Lantern") // the old name is selected
	h.Press(window.KeyEnter, 0)
	if got := names(list); got != "Passport, Wool socks, Lantern" {
		t.Fatalf("items: %s", got)
	}
	h.Find(a11y.RoleCheckBox, "Packed: Lantern")
}

func TestRemovePacked(t *testing.T) {
	list := sample()
	h := start(t, list)
	press(h, "Remove packed")
	press(h, "Cancel")
	press(h, "Remove packed")
	press(h, "Remove")
	if got := names(list); got != "Wool socks, Head torch" {
		t.Fatalf("items: %s", got)
	}
	h.Find(a11y.RoleLabel, "0 of 2 packed")
	press(h, "Remove packed") // none packed: no question
	if n := len(h.FindAll(a11y.RoleDialog, "")); n != 0 {
		t.Errorf("%d dialogs", n)
	}
}
