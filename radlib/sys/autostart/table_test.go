//go:build unix && !darwin

package autostart

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestCommand checks how an App becomes a command line: Exec wins over the
// running executable, Args are appended, and the caller's slices are not
// aliased.
func TestCommand(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	tests := []struct {
		name     string
		app      App
		appImage string
		want     []string
	}{
		{"exec and args", App{Exec: []string{"/bin/x", "-a"}, Args: []string{"-b"}}, "", []string{"/bin/x", "-a", "-b"}},
		{"exec only", App{Exec: []string{"/bin/x"}}, "", []string{"/bin/x"}},
		{"default is this executable", App{}, "", []string{self}},
		{"default with args", App{Args: []string{"--min"}}, "", []string{self, "--min"}},
		{"another program's AppImage", App{Args: []string{"--min"}}, "/tmp/App.AppImage", []string{self, "--min"}},
		{"AppImage does not override Exec", App{Exec: []string{"/bin/x"}}, "/tmp/App.AppImage", []string{"/bin/x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("APPIMAGE", tt.appImage)
			got, err := tt.app.command()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("command() = %q, want %q", got, tt.want)
			}
		})
	}
	t.Run("no aliasing", func(t *testing.T) {
		exec := make([]string, 1, 8)
		exec[0] = "/bin/x"
		a := App{Exec: exec, Args: []string{"1"}}
		got, _ := a.command()
		got[0] = "changed"
		if exec[0] != "/bin/x" || exec[:2][1] != "" {
			t.Errorf("command() wrote into App.Exec: %q", exec[:2])
		}
	})
}

func TestCommandAppImage(t *testing.T) {
	testutil.CheckAppImageSelf(t, func() (string, error) {
		c, err := App{}.command()
		if err != nil {
			return "", err
		}
		return c[0], nil
	})
}

// TestEnabledStates writes entries by hand, as other tools and desktops do,
// and checks the Autostart spec's rules: Hidden=true and
// X-GNOME-Autostart-enabled=false switch an entry off, and a user entry wins
// over a system one.
func TestEnabledStates(t *testing.T) {
	const head = "[Desktop Entry]\nType=Application\nName=T\nExec=t\n"
	tests := []struct {
		name string
		user string // content of the user entry; "" for none
		sys  string // content of the system entry; "" for none
		want bool
	}{
		{"none", "", "", false},
		{"user plain", head, "", true},
		{"user hidden", head + "Hidden=true\n", "", false},
		{"user hidden false", head + "Hidden=false\n", "", true},
		{"gnome disabled", head + "X-GNOME-Autostart-enabled=false\n", "", false},
		{"gnome enabled", head + "X-GNOME-Autostart-enabled=true\n", "", true},
		{"system plain", "", head, true},
		{"system hidden", "", head + "Hidden=true\n", false},
		{"user off beats system on", head + "Hidden=true\n", head, false},
		{"user on beats system off", head, head + "Hidden=true\n", true},
		{"unparsable user entry is off", "no group header\n", head, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
			t.Setenv("XDG_CONFIG_DIRS", filepath.Join(home, "etc"))
			for dir, content := range map[string]string{"cfg": tt.user, "etc": tt.sys} {
				if content == "" {
					continue
				}
				d := filepath.Join(home, dir, "autostart")
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(d, "a.desktop"), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Enabled("a")
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("Enabled = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestEnableDisableEdges(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("XDG_CONFIG_DIRS", filepath.Join(home, "etc"))
	ctx := context.Background()
	if err := Enable(ctx, App{Exec: []string{"x"}}); err == nil {
		t.Error("Enable with empty ID succeeded")
	}
	if err := Disable(ctx, "never-enabled"); err != nil {
		t.Errorf("Disable of an entry that does not exist: %v", err)
	}
	// With no Name the ID is the name; the file is replaced in place, no .tmp left.
	if err := Enable(ctx, App{ID: "a", Exec: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if err := Enable(ctx, App{ID: "a", Exec: []string{"y"}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(home, "cfg/autostart/a.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := parseEntry(b)
	if err != nil {
		t.Fatal(err)
	}
	if f.name != "a" || f.exec != "y" {
		t.Errorf("entry name=%q exec=%q, want a and y", f.name, f.exec)
	}
	ents, _ := os.ReadDir(filepath.Join(home, "cfg/autostart"))
	if len(ents) != 1 {
		t.Errorf("autostart dir holds %d files, want 1", len(ents))
	}
}

type entry struct{ name, exec string }

func parseEntry(b []byte) (entry, error) {
	f, err := desktopentry.ParseBytes(b)
	if err != nil {
		return entry{}, err
	}
	g := f.Group("Desktop Entry")
	n, _ := g.Get("Name")
	e, _ := g.Get("Exec")
	return entry{n, e}, nil
}
