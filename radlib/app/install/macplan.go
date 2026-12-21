package install

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radgo/radlib/encoding/plist"
)

// This file holds the macOS install's decisions as pure functions, so
// they are tested on every system.

// bundleOf returns the .app bundle that holds the executable exe
// (.../Name.app/Contents/MacOS/name), or "" when there is none.
func bundleOf(exe string) string {
	dir := filepath.Dir(exe)
	if filepath.Base(dir) != "MacOS" {
		return ""
	}
	contents := filepath.Dir(dir)
	bundle := filepath.Dir(contents)
	if filepath.Base(contents) != "Contents" || !strings.HasSuffix(bundle, ".app") {
		return ""
	}
	return bundle
}

// bundleID reads CFBundleIdentifier from the bundle's Info.plist. The
// bundle and the plist must be a folder and a regular file, not links.
func bundleID(bundle string) (string, error) {
	fi, err := os.Lstat(bundle)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("install: %s is not a folder", bundle)
	}
	p := filepath.Join(bundle, "Contents", "Info.plist")
	if fi, err := os.Lstat(p); err != nil {
		return "", err
	} else if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("install: %s is not a regular file", p)
	}
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxRecord+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxRecord {
		return "", fmt.Errorf("install: %s is too large", p)
	}
	var v any
	if _, err := plist.Unmarshal(b, &v); err != nil {
		return "", fmt.Errorf("install: %s: %v", p, err)
	}
	m, _ := v.(map[string]any)
	id, _ := m["CFBundleIdentifier"].(string)
	if id == "" {
		return "", fmt.Errorf("install: %s has no CFBundleIdentifier", p)
	}
	return id, nil
}

// errNotBundle is Install's error on macOS when the program does not
// run from an app bundle.
var errNotBundle = errors.New("install: the program is not running from an app bundle (.app)")

// macFolders lays out the macOS folders: the bundle goes to
// /Applications/<Name>.app, or ~/Applications/<Name>.app when
// /Applications is not writable. There are no menu or shortcut folders.
func macFolders(system, user, name string) (*folders, error) {
	if system == "" || user == "" || !filepath.IsAbs(system) || !filepath.IsAbs(user) {
		return nil, errors.New("install: no Applications folder")
	}
	return &folders{def: filepath.Join(system, name+".app"), alt: []string{filepath.Join(user, name+".app")}}, nil
}

// translocated reports whether macOS runs the bundle from a randomized
// read-only copy (App Translocation, for a quarantined app opened where
// it was downloaded).
func translocated(path string) bool {
	return strings.Contains(path, "/AppTranslocation/")
}
