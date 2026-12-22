package update

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTargetIgnoresInheritedAppImage is radgo #74: a program started from
// an AppImage terminal inherits APPIMAGE and APPDIR; Target must not name
// that other program's file.
func TestTargetIgnoresInheritedAppImage(t *testing.T) {
	other := filepath.Join(t.TempDir(), "Terminal.AppImage")
	if err := os.WriteFile(other, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APPIMAGE", other)
	t.Setenv("APPDIR", "/tmp/.mount_TermXYZ")
	got, err := Target()
	if err != nil {
		t.Fatal(err)
	}
	if got == other {
		t.Fatalf("Target() = %q, the inherited AppImage", got)
	}
}
