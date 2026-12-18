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
