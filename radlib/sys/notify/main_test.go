package notify

import (
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// activationChild, set on Windows, is what the test program does when COM
// starts it for a click (TestStartOnClickColdStart).
var activationChild func()

// TestMain cuts the tests off from the user's desktop session: no
// session or system bus, no display (#187). Tests that need a bus start
// their own with testutil.StartBus.
func TestMain(m *testing.M) {
	if IsActivation(os.Args) && activationChild != nil {
		activationChild()
		return
	}
	testutil.IsolatedMain(m)
}
