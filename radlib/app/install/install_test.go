package install

import (
	"context"
	"errors"
	"image"
	"image/color"
	"runtime"
	"strings"
	"testing"
)

func TestCheckID(t *testing.T) {
	good := []string{"org.example.Pad", "a.b", "com.x-y.z_1", strings.Repeat("a", 60) + "." + strings.Repeat("b", 67)}
	bad := []string{"", "pad", ".", "..", "a..b", ".a.b", "a.b.", "-a.b", "a.-b", "a/b.c", `a\b.c`, "a b.c", "a.b\n", "ä.b", strings.Repeat("a", 64) + "." + strings.Repeat("b", 64)}
	for _, s := range good {
		if err := checkID(s); err != nil {
			t.Errorf("checkID(%q) = %v", s, err)
		}
	}
	for _, s := range bad {
		if err := checkID(s); err == nil {
			t.Errorf("checkID(%q) = nil", s)
		}
	}
}

func TestCheckComponent(t *testing.T) {
	good := []string{"Pad", "Pad Editor", "Pâd", "pad-1.2", strings.Repeat("x", 64)}
	bad := []string{"", ".", "..", "a/b", `a\b`, "a:b", "Pad.", "Pad ", " Pad", "CON", "con", "nul.txt", "COM1", "lpt9.x", "a\x00b", "a\nb", "a\u2028b", "a*b", strings.Repeat("x", 65), "\xff"}
	for _, s := range good {
		if err := checkComponent("Name", s); err != nil {
			t.Errorf("checkComponent(%q) = %v", s, err)
		}
	}
	for _, s := range bad {
		if err := checkComponent("Name", s); err == nil {
			t.Errorf("checkComponent(%q) = nil", s)
		}
	}
	a := App{ID: "org.example.Pad", Name: "Pad", Summary: "line\nbreak"}
	if err := checkApp(&a); err == nil {
		t.Error("checkApp accepted a Summary with a line break")
	}
}

func TestIsUninstall(t *testing.T) {
	if !IsUninstall([]string{"pad", UninstallArg}) || !IsUninstall([]string{"pad", "-q", UninstallArg}) {
		t.Error("IsUninstall missed UninstallArg")
	}
	if IsUninstall([]string{UninstallArg}) || IsUninstall([]string{"pad"}) || IsUninstall(nil) {
		t.Error("IsUninstall: false positive")
	}
}

func TestRefuseElevated(t *testing.T) {
	old := sys
	t.Cleanup(func() { sys = old })
	sys.elevated = func() bool { return true }
	ctx := context.Background()
	if _, err := Install(ctx, &Options{App: App{ID: "org.example.Pad", Name: "Pad"}}); !errors.Is(err, ErrElevated) {
		t.Errorf("Install: %v", err)
	}
	if err := Uninstall(ctx, "org.example.Pad", nil); !errors.Is(err, ErrElevated) {
		t.Errorf("Uninstall: %v", err)
	}
	if _, err := Find("org.example.Pad"); !errors.Is(err, ErrElevated) {
		t.Errorf("Find: %v", err)
	}
	if err := Relaunch(&Installation{Target: "/bin/true"}); !errors.Is(err, ErrElevated) {
		t.Errorf("Relaunch: %v", err)
	}
}

func TestManaged(t *testing.T) {
	old := sys
	t.Cleanup(func() { sys = old })
	sys.elevated = func() bool { return false }
	sys.managed = func() string { return "flatpak" }
	if _, err := Install(context.Background(), &Options{App: App{ID: "org.example.Pad", Name: "Pad"}}); !errors.Is(err, ErrManaged) {
		t.Errorf("Install under Flatpak: %v", err)
	}
}

// TestProgramOption: Options.Program and Uninstaller are Windows' only.
func TestProgramOption(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("supported here (windows_test.go)")
	}
	old := sys
	t.Cleanup(func() { sys = old })
	sys.elevated = func() bool { return false }
	app := App{ID: "org.example.Pad", Name: "Pad"}
	for _, opt := range []*Options{{App: app, Program: "a.exe"}, {App: app, Uninstaller: "u.exe"}} {
		if _, err := Install(context.Background(), opt); !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("Install with Program %q, Uninstaller %q: %v", opt.Program, opt.Uninstaller, err)
		}
	}
}

func TestLeftoverError(t *testing.T) {
	var err error = &LeftoverError{Paths: []string{"/a", "/b"}}
	if !strings.Contains(err.Error(), "2 files") {
		t.Error(err)
	}
}

// icon draws a solid square.
func icon(n int) image.Image {
	m := image.NewNRGBA(image.Rect(0, 0, n, n))
	for i := range m.Pix {
		m.Pix[i] = 0x80
	}
	m.Set(0, 0, color.NRGBA{255, 0, 0, 255})
	return m
}
