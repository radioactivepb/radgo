package recent

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// liveEnv is the environment as the program got it, for the live tests,
// which need the user's real folders.
var liveEnv []string

// liveChild, set by the macOS live test, is what the copy of this test
// program in its throwaway .app does instead of running tests.
var liveChild func()

// TestMain points HOME and XDG_DATA_HOME at a folder that does not exist,
// so no test or example can read or change the user's own
// recently-used.xbel; tests that use the default list set XDG_DATA_HOME
// to a temporary folder of their own. Tests that would reach the real
// list on Windows or macOS are skipped there.
func TestMain(m *testing.M) {
	if liveChild != nil {
		liveChild()
		return
	}
	liveEnv = os.Environ()
	none := filepath.Join(os.TempDir(), fmt.Sprintf("radlib-recent-none-%d", os.Getpid()))
	for _, k := range []string{"HOME", "USERPROFILE"} {
		os.Setenv(k, none)
	}
	for _, k := range []string{"XDG_DATA_HOME", "APPDATA", "LOCALAPPDATA"} {
		os.Setenv(k, filepath.Join(none, "data"))
	}
	testutil.IsolatedMain(m)
}
