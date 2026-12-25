package msix_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/msix"
)

// The tests run outside any package, as on GitHub's runners and from a
// terminal; TestLive reports what it finds wherever it is run.

func probes(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(os.Getenv("LOCALAPPDATA"), "radgo-msix-*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestUnpackaged(t *testing.T) {
	if family, ok := msix.PackageIdentity(); ok {
		t.Skip("running inside " + family)
	}
	redirected, err := msix.AppDataRedirected()
	if err != nil {
		t.Fatal(err)
	}
	if redirected {
		t.Skip("started by a packaged app")
	}
	if left := probes(t); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestFindPackage(t *testing.T) {
	p, found, err := msix.FindPackage("radgo.NotInstalled_8wekyb3d8bbwe")
	if err != nil || found || p.Family != "" {
		t.Error(p, found, err)
	}
	if _, _, err := msix.FindPackage(`..\x_abc`); err == nil {
		t.Error("a path was taken as a family name")
	}

	// An installed package's aliases are those of its folder.
	dirs, err := filepath.Glob(filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WindowsApps", "*_*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		exes, _ := filepath.Glob(filepath.Join(dir, "*.exe"))
		if len(exes) == 0 {
			continue
		}
		family := filepath.Base(dir)
		p, found, err := msix.FindPackage(family)
		// A folder can stay behind after its package was removed.
		if err == nil && !found {
			t.Logf("%s: not installed", family)
			continue
		}
		if err != nil || p.Family != family || len(p.Aliases) != len(exes) {
			t.Errorf("%s: %+v, %v, %v", family, p, found, err)
		}
		return
	}
	t.Skip("no package with an alias here")
}

// TestLive reports what the package sees: the families in MSIX_FAMILIES
// (separated by spaces) are looked up.
func TestLive(t *testing.T) {
	family, ok := msix.PackageIdentity()
	t.Logf("identity: %q %v", family, ok)
	redirected, err := msix.AppDataRedirected()
	t.Logf("redirected: %v %v", redirected, err)
	for _, f := range strings.Fields(os.Getenv("MSIX_FAMILIES")) {
		p, found, err := msix.FindPackage(f)
		t.Logf("%s: found=%v aliases=%q err=%v", f, found, p.Aliases, err)
	}
}
