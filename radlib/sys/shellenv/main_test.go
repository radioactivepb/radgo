package shellenv

import (
	"fmt"
	"os"
	"testing"
)

// TestMain keeps every test, and every Example, away from the user's real
// shell and start-up files: SHELL names a stand-in that fails, HOME is an
// empty temporary directory, and the passwd lookup reads nothing.
// Tests that run a shell write their own stand-in with shellenvFake.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "shellenv-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("HOME", dir)
	os.Setenv("SHELL", dir+"/no-such-shell")
	shellenvNoPasswd(dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
