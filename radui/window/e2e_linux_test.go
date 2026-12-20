package window

import (
	"os"
	"testing"
)

// needWaylandE2E skips t unless RADUI_E2E is set and a Wayland display is
// named (WAYLAND_DISPLAY or WAYLAND_SOCKET; the wayland-0 default is not
// tried, so that the test does not silently pick up a stray socket), and
// pins the window package to the Wayland backend, so that a Wayland
// failure is reported as one instead of falling back to X11.
func needWaylandE2E(t *testing.T, server string) {
	t.Helper()
	if os.Getenv("RADUI_E2E") == "" || (os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("WAYLAND_SOCKET") == "") {
		t.Skip("set RADUI_E2E=1 and WAYLAND_DISPLAY (or WAYLAND_SOCKET) to " + server)
	}
	t.Setenv("RADUI_BACKEND", "wayland")
}
