package shellenv

import (
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestMain keeps every test, and every Example, away from the user's real
// shell, start-up files and desktop: SHELL names a stand-in that fails,
// HOME and the passwd lookup name a folder that is not there, and the
// session is cut off (testutil.IsolatedMain). Tests that run a shell write
// their own stand-in with shellenvFake.
func TestMain(m *testing.M) {
	none := filepath.Join(os.TempDir(), "shellenv-test-no-home")
	os.Setenv("HOME", none)
	os.Setenv("SHELL", none+"/no-such-shell")
	shellenvNoPasswd(none)
	testutil.IsolatedMain(m)
}
