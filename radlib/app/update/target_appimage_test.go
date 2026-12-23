package update

import (
	"os"
	"path/filepath"
	"runtime"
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

// TestManagedIgnoresInherited is radgo #81: a program started from a Snap
// or Flatpak terminal inherits its variables; it is not managed by it.
func TestManagedIgnoresInherited(t *testing.T) {
	t.Setenv("SNAP", "/snap/term/3")
	t.Setenv("SNAP_NAME", "term")
	t.Setenv("FLATPAK_ID", "org.example.Term")
	if m := Managed(); m != "" {
		t.Errorf("Managed() = %q with another program's variables", m)
	}
	if runtime.GOOS != "linux" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SNAP", filepath.Dir(exe))
	if m := Managed(); m != "snap" {
		t.Errorf("Managed() = %q for a program inside $SNAP", m)
	}
}
