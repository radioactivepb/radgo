package outlinetext

import (
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session: font/sysfont
// reads the desktop's font settings through the session bus (#187, #347).
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
