package main

import (
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// start runs the editor on a new file of text.
func start(t *testing.T, text string) (h *widgettest.Harness, path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	h = widgettest.New(t, widget.NewLabel(""), &widgettest.Options{Width: 800, Height: 600})
	h.Root().SetContent(newEditor(h.Root(), []string{path}))
	h.Settle(50)
	return h, path
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("the file holds %q, %v, want %q", got, err, want)
	}
}

func TestEditAndSave(t *testing.T) {
	h, path := start(t, "one\r\ntwo\r\n")
	if got := h.Focused().Name(); got != "Text" {
		t.Fatalf("the focus is on %q", got)
	}
	h.Type("e\u0301🇫🇷")
	h.Find(a11y.RoleLabel, "Line 1, column 3") // not bytes, nor code points
	if h.Root().OnClose() {
		t.Fatal("the window closes over unsaved text")
	}
	h.Find(a11y.RoleButton, "Cancel").Click()
	wantFile(t, path, "one\r\ntwo\r\n")

	h.Press(window.KeyS, window.ModPrimary)
	wantFile(t, path, "e\u0301🇫🇷one\r\ntwo\r\n")
	if !h.Root().OnClose() {
		t.Fatal("the saved text counts as unsaved")
	}

	// Undo past the saved state and redo back to it.
	h.Press(window.KeyZ, window.ModPrimary)
	if h.Root().OnClose() {
		t.Fatal("undoing what was saved does not count as a change")
	}
	h.Find(a11y.RoleButton, "Cancel").Click()
	h.Press(window.KeyZ, window.ModPrimary|window.ModShift)
	if !h.Root().OnClose() {
		t.Fatal("the saved text counts as unsaved after redo")
	}
}

func TestFind(t *testing.T) {
	h, _ := start(t, "one\ntwo\ntwo\n")
	h.Press(window.KeyF, window.ModPrimary)
	h.Type("two")
	h.Settle(50)
	h.Find(a11y.RoleLabel, "1 of 2")
}

func TestNotText(t *testing.T) {
	for _, data := range []string{"caf\xe9", "a\x00b"} {
		h, path := start(t, data)
		h.Find(a11y.RoleButton, "OK").Click() // the alert
		if !h.Root().OnClose() {
			t.Errorf("%q: the empty editor counts as changed", data)
		}
		wantFile(t, path, data)
	}
}
