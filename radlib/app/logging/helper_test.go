package logging_test

import (
	"errors"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/logging"
	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"path/filepath"
)

// TestRefuseInHelper: inside a sys/elevate helper the package must not
// touch the user's folders (SR0 I4).
func TestRefuseInHelper(t *testing.T) {
	old := os.Args
	os.Args = []string{old[0], privilege.HelperArg}
	defer func() { os.Args = old }()
	_, err := logging.OpenFile(filepath.Join(t.TempDir(), "x.log"), nil)
	if !errors.Is(err, privilege.ErrHelperMode) {
		t.Fatalf("in helper mode: %v", err)
	}
}
