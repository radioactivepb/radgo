//go:build unix && !darwin

package install

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

// fakeDesktopDatabase puts a stand-in update-desktop-database in PATH,
// which lists the desktop files with types in mimeinfo.cache, and returns
// a function that reads the cache.
func fakeDesktopDatabase(t *testing.T, f *fixture) func() string {
	t.Helper()
	bin := t.TempDir()
	const script = `#!/bin/sh
{
	echo "[MIME Cache]"
	for f in "$1"/*.desktop; do
		[ -f "$f" ] || continue
		while IFS= read -r l; do
			case $l in MimeType=*) echo "${l#MimeType=} ${f##*/}" ;; esac
		done < "$f"
	done
} > "$1/mimeinfo.cache"
`
	if err := os.WriteFile(filepath.Join(bin, "update-desktop-database"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return func() string {
		b, err := os.ReadFile(filepath.Join(f.data, "applications", "mimeinfo.cache"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

// The desktop database is rebuilt after the menu entry is gone (#178).
func TestUninstallRefreshesDesktopDatabase(t *testing.T) {
	f := setup(t, true)
	cache := fakeDesktopDatabase(t, f)
	ctx := context.Background()
	if _, err := Install(ctx, &Options{App: f.app()}); err != nil {
		t.Fatal(err)
	}
	if c := cache(); !strings.Contains(c, testID+".desktop") {
		t.Fatalf("after Install the cache is %q", c)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
	if c := cache(); strings.Contains(c, testID) {
		t.Errorf("after Uninstall the cache is %q", c)
	}
}

// A reinstall without the types takes the program out of the cache.
func TestReinstallRefreshesDesktopDatabase(t *testing.T) {
	f := setup(t, false)
	cache := fakeDesktopDatabase(t, f)
	ctx := context.Background()
	inst, err := Install(ctx, &Options{App: f.app()})
	if err != nil {
		t.Fatal(err)
	}
	f.src = inst.Target
	app := f.app()
	app.Version, app.Types = "2.0", assoc.Types{}
	if _, err := Install(ctx, &Options{App: app}); err != nil {
		t.Fatal(err)
	}
	if c := cache(); strings.Contains(c, testID) {
		t.Errorf("after a reinstall without types the cache is %q", c)
	}
}
