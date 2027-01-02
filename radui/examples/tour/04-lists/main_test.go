package main

import (
	"fmt"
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

func TestSelectAndRemove(t *testing.T) {
	list := sample()
	h := start(t, list)
	h.Find(a11y.RoleCheckBox, "Packed: Wool socks").Click()
	h.Find(a11y.RoleLabel, "2 of 3 packed")

	h.Find(a11y.RoleLabel, "Wool socks").Click()
	h.Golden("testdata/window.png", tol)
	h.Find(a11y.RoleButton, "Remove").Click()
	if got := names(list); got != "Passport, Head torch" {
		t.Fatalf("after Remove: %s", got)
	}
	h.Find(a11y.RoleLabel, "Head torch").Click()
	h.Press(window.KeyDelete, 0)
	if got := names(list); got != "Passport" {
		t.Fatalf("after Delete: %s", got)
	}
	h.Find(a11y.RoleLabel, "1 of 1 packed")
}

func TestLongList(t *testing.T) {
	list := &packing.List{}
	for i := range 10_000 {
		list.Add(fmt.Sprintf("Item %d", i+1))
	}
	h := start(t, list)
	if n := len(h.FindAll(a11y.RoleCheckBox, "")); n == 0 || n > 30 {
		t.Errorf("%d rows built for 10 000 items", n)
	}
	h.Find(a11y.RoleTextField, "New item").Type("Last")
	h.Press(window.KeyEnter, 0)
	h.Settle(200)
	h.Find(a11y.RoleCheckBox, "Packed: Last") // scrolled into view
}
