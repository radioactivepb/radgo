package main

import (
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

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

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

// choose picks an item of a menu of the menu bar.
func choose(h *widgettest.Harness, menu, item string) {
	h.Find(a11y.RoleMenuItem, menu).Click()
	h.Find(a11y.RoleCheckMenuItem, item).Click()
}

func TestAppearanceIsRemembered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	prefs := open(t, path)
	h := start(t, sample(), prefs)
	if h.Root().Theme().Scheme != widget.Light || !h.Root().FollowSystem {
		t.Fatal("a first run does not follow the system")
	}
	choose(h, "View", "Dark")
	if h.Root().Theme().Scheme != widget.Dark || h.Root().FollowSystem {
		t.Fatal("not dark")
	}
	h.Settle(100)
	h.Golden("testdata/window.png", tol)

	// The next start is dark too.
	if err := prefs.Save(); err != nil { // main's Close does it
		t.Fatal(err)
	}
	if h := start(t, sample(), open(t, path)); h.Root().Theme().Scheme != widget.Dark {
		t.Fatal("the choice was not saved")
	}
	choose(h, "View", "Light")
	if h.Root().Theme().Scheme != widget.Light {
		t.Fatal("not light")
	}
	choose(h, "View", "Follow the system")
	if !h.Root().FollowSystem {
		t.Fatal("not following the system")
	}
}
