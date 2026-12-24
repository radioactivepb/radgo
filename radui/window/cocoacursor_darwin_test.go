//go:build darwin

package window

import (
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// The cursors that macOS has but does not document are still there. If
// this fails on a new macOS, the shapes have gone back to their fallbacks.
func TestUndocumentedCursors(t *testing.T) {
	if err := darwin.Load(); err != nil {
		t.Fatal(err)
	}
	cls := darwin.Class("NSCursor")
	for _, c := range []Cursor{CursorHelp, CursorWait, CursorProgress} {
		if e := cursorTable[c]; e.ns == "" || !cls.SendBool("respondsToSelector:", darwin.Sel(e.ns)) {
			t.Errorf("no NSCursor %q for %q", e.ns, e.css)
		}
	}
	b := &cocoaBackend{}
	defer b.releaseFileCursors()
	for c, name := range cocoaCursorFiles {
		if b.fileCursor(c) == 0 {
			t.Errorf("no cursor file %q for %q", name, cursorTable[c].css)
		}
	}
	if b.fileCursor(CursorText) != 0 || loadCursorFile(filepath.Join(t.TempDir(), "none")) != 0 {
		t.Error("a cursor without a file")
	}
}
