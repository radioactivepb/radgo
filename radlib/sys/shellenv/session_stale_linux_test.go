package shellenv

import (
	"context"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// The user manager outlives sessions: an X11 session after a Wayland one.
func TestSessionEnvironStale(t *testing.T) {
	f := graphical(t)
	f.kind = "x11"
	startLogind(t, f)
	testutil.StartBus(t, testutil.SessionBusEnv)
	startSystemd(t, []string{"DISPLAY=:0", "WAYLAND_DISPLAY=wayland-0", "XDG_SESSION_TYPE=wayland"})
	env, err := SessionEnviron(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(env, "XDG_SESSION_TYPE=x11") || slices.Contains(env, "WAYLAND_DISPLAY=wayland-0") {
		t.Errorf("%q", env)
	}
}
