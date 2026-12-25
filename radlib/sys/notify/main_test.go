package notify

import (
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// activationChild, set on Windows, is what the test program does when COM
// starts it for a click (TestStartOnClickColdStart).
var activationChild func()

// bundleChild, set on macOS, is what the test program does when
// TestBundleSendE2E starts it as an .app, with bundleFlag and the report
// file as its arguments.
var bundleChild func(report string)

const bundleFlag = "-notify.bundle"

// TestMain cuts the tests off from the user's desktop session: no
// session or system bus, no display (#187). Tests that need a bus start
// their own with testutil.StartBus.
func TestMain(m *testing.M) {
	if IsActivation(os.Args) && activationChild != nil {
		activationChild()
		return
	}
	if bundleChild != nil && len(os.Args) == 3 && os.Args[1] == bundleFlag {
		bundleChild(os.Args[2])
		return
	}
	testutil.IsolatedMain(m)
}
