package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func fake(env map[string]string, exe string, files ...string) sys {
	return sys{
		getenv: func(k string) string { return env[k] },
		exe:    func() (string, error) { return exe, nil },
		exists: func(p string) bool { return slices.Contains(files, p) },
		read:   func(string) ([]byte, error) { return nil, os.ErrNotExist },
		resolve: func(p string) (string, error) {
			if rest, ok := strings.CutPrefix(p, "/snap/"); ok { // as on Fedora
				return "/var/lib/snapd/snap/" + rest, nil
			}
			return p, nil
		},
		goos: "linux",
	}
}

func TestSnap(t *testing.T) {
	for _, tt := range []struct {
		name, snap, exe string
		want            bool
	}{
		{"no variable", "", "/home/u/pad", false},
		{"a snap's program", "/snap/pad/12", "/snap/pad/12/bin/pad", true},
		{"the resolved path", "/snap/pad/12", "/var/lib/snapd/snap/pad/12/bin/pad", true},
		{"inherited from a terminal", "/snap/term/3", "/home/u/.local/bin/pad", false},
		{"another snap's variable", "/snap/term/3", "/snap/pad/12/bin/pad", false},
		{"a name that starts alike", "/snap/pad/1", "/snap/pad/12/bin/pad", false},
		{"the root", "/", "/usr/bin/pad", false},
		{"relative", "snap", "/usr/bin/pad", false},
	} {
		s := fake(map[string]string{"SNAP": tt.snap, "SNAP_NAME": "x"}, tt.exe)
		if got := s.snap(); got != tt.want {
			t.Errorf("%s: snap() = %v", tt.name, got)
		}
	}
	s := fake(map[string]string{"SNAP": "/snap/pad/12"}, "/snap/pad/12/bin/pad")
	s.goos = "windows"
	if s.snap() {
		t.Error("a snap on Windows")
	}
	s.goos, s.exe = "linux", func() (string, error) { return "", errors.New("no") }
	if s.snap() {
		t.Error("a snap without an executable")
	}
}

// TestAny checks the running test program: another program's variables do
// not make it sandboxed, a $SNAP around its executable does.
func TestAny(t *testing.T) {
	t.Setenv("FLATPAK_ID", "org.example.Term")
	t.Setenv("SNAP", "/snap/term/3")
	if Any() != Flatpak() {
		t.Error("inherited variables count")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SNAP", filepath.Dir(exe))
	if !Any() && runtime.GOOS == "linux" {
		t.Error("a program inside $SNAP is not seen")
	}
}

func TestFlatpak(t *testing.T) {
	if fake(map[string]string{"FLATPAK_ID": "org.example.Term"}, "/home/u/pad").flatpak() {
		t.Error("an inherited FLATPAK_ID counts")
	}
	if !fake(nil, "/app/bin/pad", "/.flatpak-info").flatpak() {
		t.Error("a Flatpak sandbox is not seen")
	}
}

func TestClassicSnap(t *testing.T) {
	for _, tt := range []struct {
		name, yaml string
		confined   bool
	}{
		{"strict", "name: pad\nconfinement: strict\n", true},
		{"not said", "name: pad\n", true},
		{"devmode", "name: pad\nconfinement: devmode\n", true},
		{"classic", "name: pad\nconfinement: classic\n", false},
		{"quoted, with a comment", "confinement: \"classic\" # an editor\r\nname: pad\n", false},
		{"another key's value", "name: pad\napps:\n  confinement: classic\n", true},
	} {
		s := fake(map[string]string{"SNAP": "/snap/pad/12"}, "/snap/pad/12/bin/pad")
		s.read = func(p string) ([]byte, error) {
			if p != "/snap/pad/12/meta/snap.yaml" {
				t.Errorf("read %q", p)
			}
			return []byte(tt.yaml), nil
		}
		if !s.snap() {
			t.Errorf("%s: not a snap", tt.name)
		}
		if got := s.any(); got != tt.confined {
			t.Errorf("%s: any() = %v", tt.name, got)
		}
	}
}
