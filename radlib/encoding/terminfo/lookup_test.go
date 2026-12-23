package terminfo

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// lookupEnv points every search location at fresh temporary directories
// and returns them: $TERMINFO, $HOME, two $TERMINFO_DIRS entries and the
// system directory.
func lookupEnv(t *testing.T) (terminfo, home, dirs1, dirs2, system string) {
	t.Helper()
	root := t.TempDir()
	terminfo = filepath.Join(root, "terminfo")
	home = filepath.Join(root, "home")
	dirs1 = filepath.Join(root, "dirs1")
	dirs2 = filepath.Join(root, "dirs2")
	system = filepath.Join(root, "system")
	t.Setenv("TERMINFO", terminfo)
	t.Setenv("HOME", home)
	t.Setenv("TERMINFO_DIRS", dirs1+string(filepath.ListSeparator)+dirs2)
	old := systemDirs
	systemDirs = []string{system}
	t.Cleanup(func() { systemDirs = old })
	return
}

func put(t *testing.T, dir, sub, name string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sub, name), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLookupOrder(t *testing.T) {
	ti, home, d1, d2, sys := lookupEnv(t)
	rt := radterm(t)
	small := readTestdata(t, "radlib-test.compiled")
	// The file name is what Lookup goes by; the entry's own names tell
	// the copies apart.
	const name = "zz-lookup"
	locs := []struct{ dir, sub string }{
		{ti, "z"}, {filepath.Join(home, ".terminfo"), "7a"}, {d1, "z"}, {d2, "7a"}, {sys, "z"},
	}
	// Fill every location, alternating the two entries, then remove them
	// from the front: each time the next location must win.
	for i, l := range locs {
		b := rt
		if i%2 == 1 {
			b = small
		}
		put(t, l.dir, l.sub, name, b)
	}
	for i, l := range locs {
		e, err := Lookup(name)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		want := "xterm-radterm"
		if i%2 == 1 {
			want = "radlib-test"
		}
		if e.Names[0] != want {
			t.Errorf("step %d (%s): got entry %q, want %q", i, l.dir, e.Names[0], want)
		}
		if err := os.Remove(filepath.Join(l.dir, l.sub, name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Lookup(name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after removing every copy: %v, want ErrNotFound", err)
	}
}

// An empty element of TERMINFO_DIRS stands for the system directories, at
// that place in the list.
func TestLookupDirsEmptyElement(t *testing.T) {
	_, _, d1, _, sys := lookupEnv(t)
	t.Setenv("TERMINFO_DIRS", string(filepath.ListSeparator)+d1)
	put(t, sys, "x", "xterm-radterm", radterm(t))
	put(t, d1, "x", "xterm-radterm", readTestdata(t, "radlib-test.compiled"))
	e, err := Lookup("xterm-radterm")
	if err != nil {
		t.Fatal(err)
	}
	if e.Names[0] != "xterm-radterm" {
		t.Errorf("got %q: the system directory should come before %s", e.Names[0], d1)
	}
}

func TestLookupErrors(t *testing.T) {
	ti, _, _, _, _ := lookupEnv(t)
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "a\x00b", string(make([]byte, 256))} {
		if _, err := Lookup(name); !errors.Is(err, ErrName) {
			t.Errorf("Lookup(%q) = %v, want ErrName", name, err)
		}
	}
	put(t, ti, "b", "bad", []byte("not an entry"))
	if _, err := Lookup("bad"); !errors.Is(err, ErrFormat) {
		t.Errorf("malformed: %v, want ErrFormat", err)
	}
	put(t, ti, "h", "huge", make([]byte, DefaultMaxSize+100))
	if _, err := Lookup("huge"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge: %v, want ErrTooLarge", err)
	}
}

// A directory, or anything else that is not a regular file, in the place
// of an entry is skipped, and the search goes on.
func TestLookupSkipsNonRegular(t *testing.T) {
	ti, _, _, _, sys := lookupEnv(t)
	if err := os.MkdirAll(filepath.Join(ti, "x", "xterm-radterm"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Lookup("xterm-radterm"); !errors.Is(err, ErrNotFound) {
		t.Errorf("only a directory: %v, want ErrNotFound", err)
	}
	put(t, sys, "x", "xterm-radterm", radterm(t))
	e, err := Lookup("xterm-radterm")
	if err != nil || e.Names[0] != "xterm-radterm" {
		t.Errorf("directory before the entry: %v, %v", e, err)
	}
}
