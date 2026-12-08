//go:build unix && !darwin

package autostart

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestXDG(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CONFIG_DIRS", filepath.Join(home, "etc"))
	ctx := context.Background()
	if on, _ := Enabled("org.example.App"); on {
		t.Fatal("enabled at start")
	}
	if err := Enable(ctx, App{ID: "org.example.App", Name: "Example", Exec: []string{"/opt/ex app/ex"}, Args: []string{"--minimized"}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".config/autostart/org.example.App.desktop")
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), `Exec="/opt/ex app/ex" --minimized`) {
		t.Errorf("entry:\n%s", b)
	}
	if v, err := exec.LookPath("desktop-file-validate"); err == nil {
		if out, err := exec.Command(v, path).CombinedOutput(); err != nil {
			t.Errorf("validate: %s", out)
		}
	}
	if on, _ := Enabled("org.example.App"); !on {
		t.Error("not enabled")
	}
	if err := Disable(ctx, "org.example.App"); err != nil {
		t.Fatal(err)
	}
	if on, _ := Enabled("org.example.App"); on {
		t.Error("still enabled")
	}

	// An entry for all users is hidden, not deleted.
	sys := filepath.Join(home, "etc/autostart")
	os.MkdirAll(sys, 0o755)
	os.WriteFile(filepath.Join(sys, "org.example.Sys.desktop"), []byte("[Desktop Entry]\nType=Application\nName=S\nExec=s\n"), 0o644)
	if on, _ := Enabled("org.example.Sys"); !on {
		t.Error("system entry not seen")
	}
	Disable(ctx, "org.example.Sys")
	if on, _ := Enabled("org.example.Sys"); on {
		t.Error("system entry not hidden")
	}
	if _, err := os.Stat(filepath.Join(sys, "org.example.Sys.desktop")); err != nil {
		t.Error("system entry removed")
	}
}

// TestXDGPercent checks that a percent sign in an argument is written as
// "%%", so the launcher does not read it as a field code.
func TestXDGPercent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CONFIG_DIRS", filepath.Join(home, "etc"))
	if err := Enable(context.Background(), App{ID: "org.example.App", Exec: []string{"/opt/ex"}, Args: []string{"--open=a%20b", "%k"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(home, ".config/autostart/org.example.App.desktop"))
	if !strings.Contains(string(b), "Exec=/opt/ex --open=a%%20b %%k\n") {
		t.Errorf("entry:\n%s", b)
	}
}
