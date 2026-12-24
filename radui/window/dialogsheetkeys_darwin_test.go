//go:build darwin

package window_test

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// TestDialogSheetKeysE2E is TestDialogWindowKeysE2E with the dialog as a
// sheet (Root.DialogSheets): Escape and Command-W close it, the keyboard
// goes back to the main window, and Command-Q in it quits.
func TestDialogSheetKeysE2E(t *testing.T) {
	window.NeedE2E(t)
	window.OnMain(func() { dialogKeys(t, true) })
}
