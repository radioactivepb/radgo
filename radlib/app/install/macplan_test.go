package install

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// makeBundle writes a minimal .app bundle with an Info.plist naming id.
func makeBundle(t *testing.T, bundle, id string) string {
	t.Helper()
	exe := filepath.Join(bundle, "Contents", "MacOS", "pad")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>` + id + `</string><key>CFBundleExecutable</key><string>pad</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestBundleOf(t *testing.T) {
	for exe, want := range map[string]string{
		"/Applications/Pad.app/Contents/MacOS/pad": "/Applications/Pad.app",
		"/Applications/Pad.app/Contents/pad":       "",
		"/x/Pad/Contents/MacOS/pad":                "",
		"/usr/bin/pad":                             "",
	} {
		if got := bundleOf(filepath.FromSlash(exe)); got != filepath.FromSlash(want) {
			t.Errorf("bundleOf(%q) = %q", exe, got)
		}
	}
}

func TestBundleID(t *testing.T) {
	dir := t.TempDir()
	b := filepath.Join(dir, "Pad.app")
	makeBundle(t, b, "org.example.Pad")
	if id, err := bundleID(b); err != nil || id != "org.example.Pad" {
		t.Errorf("bundleID = %q, %v", id, err)
	}
	link := filepath.Join(dir, "Link.app")
	if os.Symlink(b, link) == nil {
		if _, err := bundleID(link); err == nil {
			t.Error("bundleID followed a symlinked bundle")
		}
	}
	empty := filepath.Join(dir, "Empty.app")
	os.MkdirAll(filepath.Join(empty, "Contents"), 0o755)
	os.WriteFile(filepath.Join(empty, "Contents", "Info.plist"), []byte(`<plist version="1.0"><dict/></plist>`), 0o644)
	if _, err := bundleID(empty); err == nil {
		t.Error("bundleID accepted a plist without CFBundleIdentifier")
	}
}

func TestMacFolders(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix-style absolute paths")
	}
	f, err := macFolders("/Applications", "/Users/a/Applications", "Pad")
	if err != nil || f.def != filepath.FromSlash("/Applications/Pad.app") || len(f.alt) != 1 || f.alt[0] != filepath.FromSlash("/Users/a/Applications/Pad.app") {
		t.Errorf("macFolders = %+v, %v", f, err)
	}
	if _, err := macFolders("/Applications", "", "Pad"); err == nil {
		t.Error("no home accepted")
	}
	if !translocated("/private/var/folders/x/T/AppTranslocation/1234/d/Pad.app") || translocated("/Applications/Pad.app") {
		t.Error("translocated")
	}
}
