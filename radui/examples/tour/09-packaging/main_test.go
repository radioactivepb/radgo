package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/settings"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/examples/tour/packing"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

func TestMain(m *testing.M) {
	// IsolatedMain moves the folders the Go build cache is in on Windows;
	// keep the cache for TestBuildPlan.
	if os.Getenv("GOCACHE") == "" {
		if out, err := exec.Command("go", "env", "GOCACHE").Output(); err == nil {
			os.Setenv("GOCACHE", strings.TrimSpace(string(out)))
		}
	}
	testutil.IsolatedMain(m)
}

// tol absorbs the difference between processors' anti-aliasing.
var tol = widgettest.Tolerance{Channel: 8, Pixels: 40}

// open opens the settings in the file at path.
func open(t *testing.T, path string) *settings.Store[Prefs] {
	t.Helper()
	prefs, err := settings.Open(dirs.App{}, defaultPrefs, &settings.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := prefs.Close(); err != nil {
			t.Error(err)
		}
	})
	return prefs
}

// sample is a list to start from.
func sample() *packing.List {
	return &packing.List{Items: []packing.Item{
		{Name: "Passport", Packed: true}, {Name: "Wool socks"}, {Name: "Head torch"},
	}}
}

// start shows list in a window of the tour's size.
func start(t *testing.T, list *packing.List, prefs *settings.Store[Prefs]) *widgettest.Harness {
	t.Helper()
	h := widgettest.New(t, widget.NewLabel(""), &widgettest.Options{Width: 480, Height: 360, Scale: 2})
	h.Root().SetContent(newView(h.Root(), list, prefs, nil))
	h.Settle(50)
	return h
}

func names(list *packing.List) string {
	var s []string
	for _, it := range list.Items {
		s = append(s, it.Name)
	}
	return strings.Join(s, ", ")
}

// press clicks the last button named name: a dialog's, when one is open.
func press(h *widgettest.Harness, name string) {
	all := h.FindAll(a11y.RoleButton, name)
	all[len(all)-1].Click()
}

func TestAbout(t *testing.T) {
	h := start(t, sample(), open(t, filepath.Join(t.TempDir(), "settings.toml")))
	h.Find(a11y.RoleMenuItem, "Help").Click()
	h.Find(a11y.RoleMenuItem, "About Packing").Click()
	h.Find(a11y.RoleDialog, "Packing dev")
	h.Settle(100)
	h.Golden("testdata/window.png", tol)
	press(h, "OK")
}

// TestBuildPlan compiles build.go and has it say what "package" would do.
func TestBuildPlan(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles build.go")
	}
	out, err := exec.Command("go", "run", "build.go", "-n", "package").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, step := range []string{"appimage", "flatpak", "macapp", "archives", "checksums"} {
		if !strings.Contains(string(out), step+"\n") {
			t.Errorf("no %s step in\n%s", step, out)
		}
	}
}
