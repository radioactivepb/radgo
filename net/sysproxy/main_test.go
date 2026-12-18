package sysproxy

import (
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session: no
// session bus, no display. Tests never read the real desktop settings:
// they hand the readers their own environment and files.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
