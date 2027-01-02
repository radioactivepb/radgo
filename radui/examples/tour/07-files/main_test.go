package main

import (
	"os"
	"path/filepath"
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
func start(t *testing.T, list *packing.List, args ...string) *widgettest.Harness {
	t.Helper()
	h := widgettest.New(t, widget.NewLabel(""), &widgettest.Options{Width: 480, Height: 360, Scale: 2})
	h.Root().SetContent(newView(h.Root(), list, args))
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

// file writes a list file and returns its path.
func file(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "trip.txt")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("the file holds %q, %v, want %q", got, err, want)
	}
}

func TestOpenEditSave(t *testing.T) {
	const text = "[x] Passport\n[ ] Wool socks\n"
	path := file(t, text)
	list := &packing.List{}
	h := start(t, list, path)
	h.Find(a11y.RoleLabel, "1 of 2 packed")
	if !h.Root().OnClose() {
		t.Fatal("a file just opened counts as changed")
	}

	h.Find(a11y.RoleCheckBox, "Packed: Wool socks").Click()
	if h.Root().OnClose() {
		t.Fatal("the window closes over unsaved changes")
	}
	h.Settle(100)
	h.Golden("testdata/window.png", tol)
	press(h, "Cancel")
	wantFile(t, path, text)

	h.Press(window.KeyS, window.ModPrimary)
	wantFile(t, path, "[x] Passport\n[x] Wool socks\n")
	if !h.Root().OnClose() {
		t.Fatal("the saved list counts as changed")
	}
}

func TestNew(t *testing.T) {
	list := &packing.List{}
	h := start(t, list, file(t, "[ ] Map\n"))
	h.Press(window.KeyN, window.ModPrimary)
	if len(list.Items) != 0 {
		t.Fatalf("items %+v", list.Items)
	}
	h.Find(a11y.RoleLabel, "Nothing to pack yet")
}

func TestNotAList(t *testing.T) {
	path := file(t, "Dear diary\n")
	list := &packing.List{}
	h := start(t, list, path)
	press(h, "OK") // the alert
	if len(list.Items) != 0 || !h.Root().OnClose() {
		t.Fatalf("items %+v", list.Items)
	}
	wantFile(t, path, "Dear diary\n")
}
