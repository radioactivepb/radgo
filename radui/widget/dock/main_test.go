//go:build !darwin

package dock

import (
	"testing"

	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// TestMain cuts the tests off from the desktop session (#102), as
// widget's tests are: a Dock's tests run Roots that could reach D-Bus.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
