package settings_test

import (
	"errors"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/settings"
	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"path/filepath"
)

// TestRefuseInHelper: inside a sys/elevate helper the package must not
// touch the user's folders (SR0 I4).
func TestRefuseInHelper(t *testing.T) {
	old := os.Args
	os.Args = []string{old[0], privilege.HelperArg}
	defer func() { os.Args = old }()
	_, err := settings.Open(dirs.App{}, struct{}{}, &settings.Options{Path: filepath.Join(t.TempDir(), "s.json")})
	if !errors.Is(err, privilege.ErrHelperMode) {
		t.Fatalf("in helper mode: %v", err)
	}
}
