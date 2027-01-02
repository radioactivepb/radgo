package main

import (
	"runtime"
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

func TestActions(t *testing.T) {
	list := sample()
	h := start(t, list)
	if h.Find(a11y.RoleButton, "Remove").Enabled() {
		t.Error("Remove is enabled with nothing selected")
	}
	h.Find(a11y.RoleLabel, "Wool socks").Click()

	h.Press(window.KeyF2, 0)
	h.Type("Gloves")
	h.Press(window.KeyEnter, 0)
	if got := names(list); got != "Passport, Gloves, Head torch" {
		t.Fatalf("after F2: %s", got)
	}
	h.Press(window.KeyDelete, 0)
	press(h, "Remove") // the question
	if got := names(list); got != "Passport, Head torch" {
		t.Fatalf("after Delete: %s", got)
	}
	h.Press(window.KeyDelete, window.ModPrimary|window.ModShift)
	press(h, "Remove")
	if got := names(list); got != "Head torch" {
		t.Fatalf("after Remove packed: %s", got)
	}
}

func TestDeleteInTheField(t *testing.T) {
	list := sample()
	h := start(t, list)
	h.Find(a11y.RoleLabel, "Wool socks").Click()
	h.Find(a11y.RoleTextField, "New item").Focus()
	// The field's keys, also with nothing to delete.
	h.Press(window.KeyDelete, 0)
	h.Press(window.KeyBackspace, 0)
	if n := len(h.FindAll(a11y.RoleDialog, "")); n != 0 {
		t.Error("Delete in the field asked to remove an item")
	}
}

func TestContextMenu(t *testing.T) {
	list := sample()
	h := start(t, list)
	x, y := h.Find(a11y.RoleLabel, "Wool socks").Center()
	h.RightClick(x, y)
	h.Settle(100)
	// The picture shows shortcuts, which macOS writes its own way.
	if runtime.GOOS != "darwin" {
		h.Golden("testdata/window.png", tol)
	}
	h.Find(a11y.RoleMenuItem, "Remove").Click()
	press(h, "Remove")
	if got := names(list); got != "Passport, Head torch" {
		t.Fatalf("items: %s", got)
	}
}
