package recent

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestMain points HOME and XDG_DATA_HOME at a folder that does not exist,
// so no test or example can read or change the user's own
// recently-used.xbel; tests that use the default list set XDG_DATA_HOME
// to a temporary folder of their own. Tests that would reach the real
// list on Windows or macOS are skipped there.
func TestMain(m *testing.M) {
	none := filepath.Join(os.TempDir(), fmt.Sprintf("radlib-recent-none-%d", os.Getpid()))
	for _, k := range []string{"HOME", "USERPROFILE"} {
		os.Setenv(k, none)
	}
	for _, k := range []string{"XDG_DATA_HOME", "APPDATA", "LOCALAPPDATA"} {
		os.Setenv(k, filepath.Join(none, "data"))
	}
	testutil.IsolatedMain(m)
}
