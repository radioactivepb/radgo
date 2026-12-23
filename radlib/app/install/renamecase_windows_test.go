package install

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// A new version that changes only the case of App.Name ("Pad" to "PAD")
// goes into the same folder, and Uninstall then leaves nothing.
func TestWindowsRenameCase(t *testing.T) {
	f := winSetup(t)
	ctx := context.Background()
	opt := &Options{App: App{ID: testID, Name: "Pad", Version: "1.0"},
		Files: setupFiles([]byte("MZ v1")), Program: "app.exe", Uninstaller: "uninstall.exe", DesktopShortcut: true}
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	opt.App.Name, opt.App.Version = "PAD", "2.0"
	opt.Files = setupFiles([]byte("MZ v2"))
	opt.DesktopShortcut = false
	inst, err := Install(ctx, opt)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if b, err := os.ReadFile(inst.Target); err != nil || string(b) != "MZ v2" {
		t.Errorf("program = %q, %v", b, err)
	}
	if exists(filepath.Join(f.desktop, "Pad.lnk")) {
		t.Error("the desktop shortcut is still there")
	}
	key := uninstallKey(testID)
	if v, err := win32.RegString(win32.HKEY_CURRENT_USER, key, "DisplayName"); err != nil || v != "PAD" {
		t.Errorf("DisplayName = %q, %v", v, err)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		var left *LeftoverError
		errors.As(err, &left)
		t.Fatalf("Uninstall: %v (%+v)", err, left)
	}
	if exists(filepath.Join(f.programs, "Pad")) || exists(filepath.Join(f.startMenu, "Pad.lnk")) {
		t.Error("Uninstall left something")
	}
}
