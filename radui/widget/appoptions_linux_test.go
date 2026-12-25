package widget

import (
	"context"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// RunApp gives AppOptions.App to the window.App it makes. There is no
// display here, so it ends at once.
func TestRunAppPassesAppOptions(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", filepath.Join(t.TempDir(), "none"))
	t.Setenv("DISPLAY", "")
	var got []window.AppOptions
	old := newWindowApp
	defer func() { newWindowApp = old }()
	newWindowApp = func(o *window.AppOptions) *window.App {
		got = append(got, *o)
		return old(o)
	}
	want := window.AppOptions{NoSystemTabs: true, NoSystemFullScreenItem: true}
	for _, opt := range []*AppOptions{{App: want}, nil} {
		if err := RunApp(context.Background(), opt, func(*Root) Widget { return nil }); err == nil {
			t.Fatal("RunApp opened a window without a display")
		}
	}
	if len(got) != 2 || got[0] != want || got[1] != (window.AppOptions{}) {
		t.Errorf("window.NewAppWithOptions got %+v", got)
	}
}
