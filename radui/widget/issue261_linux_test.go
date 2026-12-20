package widget

import (
	"path/filepath"
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/x11/x11test"
	"git.radon.win/radon/radui-go/v2/window"
)

// TestIssue261ClosedRoot runs the case of issue #261 against the fake X
// server, so it needs no display.
func TestIssue261ClosedRoot(t *testing.T) {
	for _, c := range issue261Pending {
		t.Run(c.name, func(t *testing.T) {
			s := x11test.New(t, x11test.Options{})
			t.Setenv("DISPLAY", s.Display)
			t.Setenv("XAUTHORITY", filepath.Join(t.TempDir(), "none"))
			t.Setenv("RADUI_BACKEND", "x11")
			t.Setenv("RADUI_X11_NOSHM", "")
			app := window.NewApp()
			if app.Err() != nil {
				t.Fatal(app.Err())
			}
			defer app.Close()
			issue261Run(t, app, c.pend)
		})
	}
}

// A commit queued by a function posted to a closed Root is delivered in
// the same Step, not left for a frame that never comes.
func TestIssue261ClosedRootPostedCommit(t *testing.T) {
	s := x11test.New(t, x11test.Options{})
	t.Setenv("DISPLAY", s.Display)
	t.Setenv("XAUTHORITY", filepath.Join(t.TempDir(), "none"))
	t.Setenv("RADUI_BACKEND", "x11")
	t.Setenv("RADUI_X11_NOSHM", "")
	app := window.NewApp()
	if app.Err() != nil {
		t.Fatal(app.Err())
	}
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "A", Width: 120, Height: 80})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	r.SetContent(NewLabel("a"))
	w.Close()
	if !w.Closed() {
		t.Fatal("window not closed")
	}
	delivered := false
	r.Post(func() {
		r.commits = append(r.commits, func() { delivered = true })
	})
	if err := r.Step(nil); err != nil {
		t.Fatal(err)
	}
	if !delivered || len(r.commits) != 0 {
		t.Fatalf("delivered %v, %d commits left", delivered, len(r.commits))
	}
}
