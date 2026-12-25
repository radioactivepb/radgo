package xcursor

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// writeTheme creates dir/theme/cursors/<name> for each cursor, with a
// one-image file whose nominal size is size, and an index.theme
// inheriting from inherits when it is not "".
func writeTheme(t *testing.T, dir, theme, inherits string, size uint32, cursors ...string) {
	t.Helper()
	cd := filepath.Join(dir, theme, "cursors")
	if err := os.MkdirAll(cd, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range cursors {
		data := build(testImage{size: size, w: 2, h: 2})
		if err := os.WriteFile(filepath.Join(cd, c), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if inherits != "" {
		idx := "[Icon Theme]\nName=" + theme + "\nInherits=" + inherits + "\n"
		if err := os.WriteFile(filepath.Join(dir, theme, "index.theme"), []byte(idx), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestThemeFind(t *testing.T) {
	user, sys := t.TempDir(), t.TempDir()
	// Mine (user) overrides "text" and inherits Base and Other; Base is
	// installed system-wide and inherits Mine back (a cycle).
	writeTheme(t, user, "Mine", "Base, Other;Missing", 1, "text")
	writeTheme(t, sys, "Mine", "", 2, "text", "wait")
	writeTheme(t, sys, "Base", "Mine", 3, "left_ptr", "wait")
	writeTheme(t, sys, "Other", "", 4, "help", "left_ptr")
	writeTheme(t, sys, "default", "Fallback", 5, "default-only")
	writeTheme(t, sys, "Fallback", "", 6, "deep")

	th := &Theme{Name: "Mine", Path: []string{user, sys}}
	for _, c := range []struct {
		name string
		size int // identifies the theme the file came from
	}{
		{"text", 1},         // first directory on the path wins
		{"wait", 2},         // same theme, later directory
		{"left_ptr", 3},     // first inherited theme wins
		{"help", 4},         // second inherited theme
		{"default-only", 5}, // the "default" theme
		{"deep", 6},         // what "default" inherits
	} {
		f, err := th.Load(c.name)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if f.Images[0].Size != c.size {
			t.Errorf("%s: from theme with size %d, want %d", c.name, f.Images[0].Size, c.size)
		}
	}
	for _, name := range []string{"nope", "", ".", "..", "../Base/cursors/wait", "a\x00b"} {
		if _, err := th.Find(name); !errors.Is(err, ErrNotFound) {
			t.Errorf("Find(%q): err = %v, want ErrNotFound", name, err)
		}
	}
	// A theme that is not installed still reaches "default".
	if _, err := (&Theme{Name: "Absent", Path: []string{sys}}).Find("default-only"); err != nil {
		t.Errorf("absent theme: %v", err)
	}
	// The zero Name is "default".
	if p, err := (&Theme{Path: []string{sys}}).Find("deep"); err != nil || !strings.Contains(p, "Fallback") {
		t.Errorf("zero Theme: %q, %v", p, err)
	}
}

// With several names the theme goes before the name: the user's theme
// with an old name wins over a new name in what it inherits, and that
// over the "default" theme (#251).
func TestThemeFindAny(t *testing.T) {
	user, sys := t.TempDir(), t.TempDir()
	writeTheme(t, user, "Mine", "Base", 1, "xterm")
	writeTheme(t, sys, "Mine", "", 2, "ibeam", "wait")
	writeTheme(t, sys, "Base", "", 3, "text", "watch")
	writeTheme(t, sys, "default", "", 4, "text", "progress", "hand2")

	th := &Theme{Name: "Mine", Path: []string{user, sys}}
	for _, c := range []struct {
		names string
		size  int // identifies the theme the file came from
	}{
		{"text xterm", 1},     // not Base's or default's "text"
		{"ibeam xterm", 2},    // in one theme the first name wins, in any directory
		{"xterm ibeam", 1},    //
		{"progress watch", 3}, // an inherited theme before "default"
		{"pointer hand2", 4},  // only "default" has one
		{"../x . text", 3},    // names that can't be a file are skipped
		{"text", 3},           // one name: as Find
	} {
		names := strings.Fields(c.names)
		f, err := th.LoadAny(names...)
		if err != nil {
			t.Errorf("%s: %v", c.names, err)
			continue
		}
		if f.Images[0].Size != c.size {
			t.Errorf("%s: from theme with size %d, want %d", c.names, f.Images[0].Size, c.size)
		}
	}
	for _, names := range [][]string{nil, {""}, {"nope", "none"}, {"..", "a/b"}} {
		if _, err := th.FindAny(names...); !errors.Is(err, ErrNotFound) {
			t.Errorf("FindAny(%q): err = %v, want ErrNotFound", names, err)
		}
		if _, err := th.LoadAny(names...); !errors.Is(err, ErrNotFound) {
			t.Errorf("LoadAny(%q): err = %v, want ErrNotFound", names, err)
		}
	}
}

func TestThemeLoadBadFile(t *testing.T) {
	dir := t.TempDir()
	writeTheme(t, dir, "T", "", 1)
	p := filepath.Join(dir, "T", "cursors", "bad")
	if err := os.WriteFile(p, []byte("not a cursor"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := (&Theme{Name: "T", Path: []string{dir}}).Load("bad")
	if !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), p) {
		t.Errorf("err = %v", err)
	}
	// A directory with the cursor's name is not a cursor.
	if err := os.Mkdir(filepath.Join(dir, "T", "cursors", "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Theme{Name: "T", Path: []string{dir}}).Find("dir"); !errors.Is(err, ErrNotFound) {
		t.Errorf("directory: err = %v", err)
	}
}

func TestThemeInheritDepth(t *testing.T) {
	dir := t.TempDir()
	// t0 inherits t1 ... t(MaxInheritDepth+1); only the last has the cursor.
	last := MaxInheritDepth + 1
	for i := 0; i < last; i++ {
		writeTheme(t, dir, "t"+itoa(i), "t"+itoa(i+1), 1)
	}
	writeTheme(t, dir, "t"+itoa(last), "", 1, "c")
	if _, err := (&Theme{Name: "t" + itoa(0), Path: []string{dir}}).Find("c"); !errors.Is(err, ErrNotFound) {
		t.Errorf("past the depth limit: err = %v", err)
	}
	if _, err := (&Theme{Name: "t" + itoa(1), Path: []string{dir}}).Find("c"); err != nil {
		t.Errorf("at the depth limit: %v", err)
	}
}

func itoa(i int) string { return string(rune('a'+i/26)) + string(rune('a'+i%26)) }

// The cases are read as libXcursor 1.2.1 reads them.
func TestParseInherits(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
		ok   bool
	}{
		{"[Icon Theme]\nInherits=a,b\n", []string{"a", "b"}, true},
		{"[Icon Theme]\nInherits = a ; b,, c \n", []string{"a", "b", "c"}, true},
		{"[Icon Theme]\nInherits=a b:c\td\r\n", []string{"a", "b", "c", "d"}, true},
		{"[icon theme]\nInherits=x\n", []string{"x"}, true},
		{"[Other]\nInherits=x\n[Icon Theme]\nName=y\n", []string{"x"}, true},
		{"Inherits=x", []string{"x"}, true},
		{"Inherits\nInherits=y\n", []string{"y"}, true},
		{"Inherits=\nInherits=y\n", nil, true},
		{"[Icon Theme]\n  Inherits=x\n", nil, false},
		{"[Icon Theme]\nInheritsX=x\n#Inherits=y\ninherits=z\n", nil, false},
		{"[Icon Theme]\n" + strings.Repeat("x", maxIndexSize*2) + "\nInherits=z\n", nil, false},
	} {
		got, ok := parseInherits(strings.NewReader(c.in))
		if !slices.Equal(got, c.want) || ok != c.ok {
			t.Errorf("%.40q: %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// An index.theme with no Inherits line, such as a user's own for a system
// theme, does not hide a later one that has it.
func TestInheritsFromLaterDirectory(t *testing.T) {
	user, sys := t.TempDir(), t.TempDir()
	writeTheme(t, user, "Mine", "", 1)
	if err := os.WriteFile(filepath.Join(user, "Mine", "index.theme"), []byte("[Icon Theme]\nName=Mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTheme(t, sys, "Mine", "Base", 2)
	writeTheme(t, sys, "Base", "", 3, "wait")
	if _, err := (&Theme{Name: "Mine", Path: []string{user, sys}}).Find("wait"); err != nil {
		t.Error(err)
	}
}

func TestSearchPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("XCursor search paths are Unix paths")
	}
	t.Setenv("HOME", "/h")
	t.Setenv("XCURSOR_PATH", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_DATA_DIRS", "")
	want := []string{"/h/.local/share/icons", "/h/.icons", "/usr/local/share/icons", "/usr/share/icons", "/usr/share/pixmaps"}
	if got := SearchPath(); !slices.Equal(got, want) {
		t.Errorf("default: %q", got)
	}
	t.Setenv("XDG_DATA_HOME", "/d")
	t.Setenv("XDG_DATA_DIRS", "/x:/y")
	want = []string{"/d/icons", "/h/.icons", "/x/icons", "/y/icons", "/usr/share/pixmaps"}
	if got := SearchPath(); !slices.Equal(got, want) {
		t.Errorf("XDG: %q", got)
	}
	t.Setenv("XCURSOR_PATH", "~/a:/b:~:~x")
	want = []string{"/h/a", "/b", "/h", "~x"}
	if got := SearchPath(); !slices.Equal(got, want) {
		t.Errorf("XCURSOR_PATH: %q", got)
	}
	t.Setenv("HOME", "")
	want = []string{"/b", "~x"}
	if got := SearchPath(); !slices.Equal(got, want) {
		t.Errorf("no HOME: %q", got)
	}
}

func TestDefaultTheme(t *testing.T) {
	for _, c := range []struct {
		theme, size string
		name        string
		px          int
	}{
		{"", "", "default", DefaultSize},
		{"Adwaita", "48", "Adwaita", 48},
		{"x", " 32 ", "x", 32},
		{"x", "0", "x", DefaultSize},
		{"x", "-4", "x", DefaultSize},
		{"x", "99999", "x", DefaultSize},
		{"x", "big", "x", DefaultSize},
	} {
		t.Setenv("XCURSOR_THEME", c.theme)
		t.Setenv("XCURSOR_SIZE", c.size)
		if n, s := DefaultTheme(); n != c.name || s != c.px {
			t.Errorf("%q %q: %q %d", c.theme, c.size, n, s)
		}
	}
}
