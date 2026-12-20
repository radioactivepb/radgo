package trash

import (
	"os"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session (no
// session bus) and from a Snap sandbox, so Move takes the trash folder
// route unless a test sets up a sandbox and a portal of its own.
func TestMain(m *testing.M) {
	os.Unsetenv("SNAP")
	testutil.IsolatedMain(m)
}
