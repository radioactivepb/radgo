//go:build linux

package widget

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/window"
)

// TestKeepStatePositionE2E restores a saved position to a real X11
// window and reads it back. Xvfb has no window manager, so the move
// takes effect as asked:
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run KeepStatePositionE2E ./widget
func TestKeepStatePositionE2E(t *testing.T) {
	if os.Getenv(testutil.E2EEnv) == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	t.Setenv("RADUI_BACKEND", "x11")
	a := window.NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	ms, err := a.Monitors()
	if err != nil || len(ms) == 0 {
		t.Fatalf("monitors %v, %v", ms, err)
	}
	m := ms[0]
	saved := SavedWindow{Width: 300, Height: 200, Positioned: true,
		X: int(m.WorkArea.X) + 120, Y: int(m.WorkArea.Y) + 80, Monitor: m.Name}
	o := window.Options{Title: "radui keep position"}
	saved.Apply(&o)
	w, err := a.NewWindow(o)
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	k := NewStateKeeper(SavedState{Window: saved})
	k.Window(r)
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		for ev := range a.PollTimeout(20 * time.Millisecond) {
			r.Handle(ev)
		}
		if x, y, ok := w.ScreenPosition(); ok && x == saved.X && y == saved.Y {
			break
		}
	}
	if got := k.State().Window; got != saved {
		t.Errorf("State %+v, want %+v", got, saved)
	}
}
