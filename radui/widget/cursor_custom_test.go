package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// cursorLabel is a Label that shows the cursor in c.
type cursorLabel struct {
	*Label
	c window.Cursor
}

func (l *cursorLabel) Cursor() window.Cursor { return l.c }

// An app that releases a custom cursor and makes another for the same
// widget, without calling CursorChanged, sees the new one as soon as the
// pointer moves: window.App.NewCursor hands out a value other than the
// one just released (#279 review), so the Root's cached cursor differs.
func TestRootCustomCursorReplaced(t *testing.T) {
	l := &cursorLabel{Label: NewLabel("brush"), c: 128}
	r, host := newTestRoot(t, 200, 100, l)
	move(r, 10, 10)
	if host.cursor != 128 {
		t.Fatalf("cursor %d, want 128", host.cursor)
	}
	// ReleaseCursor(128) puts the window back to the default cursor;
	// the next NewCursor returns 129.
	host.SetCursor(window.CursorDefault)
	l.c = 129
	move(r, 11, 10)
	if host.cursor != 129 {
		t.Errorf("cursor %d after replacing it, want 129", host.cursor)
	}
}
