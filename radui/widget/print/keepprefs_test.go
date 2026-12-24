package print

// The macOS print panel writes what the user last used to the user's
// preferences, also when a test prints to a file, so the end-to-end tests
// save those settings and put them back. It builds everywhere so that it
// can be tested without a Mac.

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// defaultsTool runs macOS's defaults tool and returns what it writes.
type defaultsTool func(args ...string) ([]byte, error)

// printDomains are the preference domains of printing: AppKit's presets
// and last used settings, and CUPS's.
func printDomains(run defaultsTool) ([]string, error) {
	out, err := run("domains")
	if err != nil {
		return nil, err
	}
	var domains []string
	for _, d := range strings.Split(strings.TrimSpace(string(out)), ", ") {
		if strings.HasPrefix(d, "com.apple.print.") || strings.HasPrefix(d, "org.cups.") {
			domains = append(domains, d)
		}
	}
	return domains, nil
}

// keepPrintSettings saves the print settings to files in dir and returns
// what puts them back as they were.
func keepPrintSettings(run defaultsTool, dir string) (restore func() error, err error) {
	domains, err := printDomains(run)
	if err != nil {
		return nil, err
	}
	was := map[string][]byte{}
	for _, d := range domains {
		b, err := run("export", d, "-")
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, d+".plist"), b, 0o600); err != nil {
			return nil, err
		}
		was[d] = b
	}
	return func() error {
		now, err := printDomains(run)
		if err != nil {
			return err
		}
		var errs []error
		for _, d := range now {
			if _, ok := was[d]; !ok { // the tests made it
				_, err := run("delete", d)
				errs = append(errs, err)
			}
		}
		for _, d := range slices.Sorted(maps.Keys(was)) {
			if b, err := run("export", d, "-"); err == nil && bytes.Equal(b, was[d]) {
				continue
			}
			// import adds to what is there, so that goes first. There may
			// be nothing to delete.
			run("delete", d)
			_, err := run("import", d, filepath.Join(dir, d+".plist"))
			errs = append(errs, err)
		}
		return errors.Join(errs...)
	}, nil
}

func TestKeepPrintSettings(t *testing.T) {
	const last, printer, cups, other = "com.apple.print.custompresets",
		"com.apple.print.custompresets.forprinter.My Printer", "org.cups.PrintingPrefs", "com.apple.finder"
	prefs := map[string]string{last: "portrait", cups: "printers", other: "x"}
	var imported []string
	run := func(args ...string) ([]byte, error) {
		switch args[0] {
		case "domains":
			return []byte(strings.Join(slices.Sorted(maps.Keys(prefs)), ", ") + "\n"), nil
		case "export":
			v, ok := prefs[args[1]]
			if !ok {
				return nil, fmt.Errorf("no domain %s", args[1])
			}
			return []byte(v), nil
		case "delete":
			delete(prefs, args[1])
		case "import":
			b, err := os.ReadFile(args[2])
			if err != nil {
				return nil, err
			}
			prefs[args[1]] = string(b)
			imported = append(imported, args[1])
		}
		return nil, nil
	}
	restore, err := keepPrintSettings(run, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// What a test run does: it changes one, makes one, and another
	// program changes its own.
	prefs[last], prefs[printer], prefs[other] = "landscape", "a5", "y"
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{last: "portrait", cups: "printers", other: "y"}
	if !maps.Equal(prefs, want) {
		t.Errorf("settings %v, want %v", prefs, want)
	}
	if !slices.Equal(imported, []string{last}) {
		t.Errorf("imported %v, want only what changed", imported)
	}
}
