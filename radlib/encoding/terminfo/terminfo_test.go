package terminfo

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func readTestdata(t testing.TB, name string) []byte {
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func radterm(t testing.TB) []byte { return readTestdata(t, "xterm-radterm.compiled") }

// RadTerm's entry (tic -x of testdata/xterm-radterm.ti, classic format)
// reads back with the values its source gives.
func TestParseRadTerm(t *testing.T) {
	e, err := Parse(radterm(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Names) != 2 || e.Names[0] != "xterm-radterm" || e.Names[1] != "RadTerm terminal emulator" {
		t.Errorf("names %q", e.Names)
	}
	if len(e.Nums) <= NumMaxPairs || e.Nums[NumMaxColors] != 256 || e.Nums[NumMaxPairs] != 0x7fff || e.Nums[NumInitTabs] != 8 {
		t.Errorf("numbers %v: want 256 colours, 32767 pairs and tabs every 8", e.Nums)
	}
	if len(e.Bools) <= BoolBackColorErase || !e.Bools[BoolAutoRightMargin] || !e.Bools[BoolBackColorErase] {
		t.Errorf("am or bce missing from %v", e.Bools)
	}
	if e.Strings[StrClearScreen] != "\x1b[H\x1b[2J" {
		t.Errorf("clear = %q", e.Strings[StrClearScreen])
	}
	for _, name := range []string{"Tc", "RGB", "Su"} {
		if !e.ExtBools[name] {
			t.Errorf("extended boolean %s missing from %v", name, e.ExtBools)
		}
	}
	for name, want := range map[string]string{
		"Smulx":  "\x1b[4:%p1%dm",
		"Setulc": "\x1b[58:2::%p1%{65536}%/%d:%p1%{256}%/%{255}%&%d:%p1%{255}%&%dm",
		"Ss":     "\x1b[%p1%d q", "Se": "\x1b[2 q",
		"Sync": "\x1b[?2026%?%p1%{1}%-%tl%eh%;",
		"BE":   "\x1b[?2004h", "BD": "\x1b[?2004l", "PS": "\x1b[200~", "PE": "\x1b[201~",
		"Ms": "\x1b]52;%p1%s;%p2%s\x1b\\",
		"XM": "\x1b[?1006;1000%?%p1%{1}%=%th%el%;",
	} {
		if got, ok := e.ExtStrings[name]; !ok || got != want {
			t.Errorf("%s = %q (present %v), want %q", name, got, ok, want)
		}
	}
}

// The 32-bit format (testdata/radlib-test.ti), with cancelled and empty
// extended capabilities.
func TestParse32(t *testing.T) {
	b := readTestdata(t, "radlib-test.compiled")
	if b[0] != 0x1e || b[1] != 0x02 {
		t.Fatalf("testdata is not in the 32-bit format: magic % x", b[:2])
	}
	e, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"radlib-test", "rt-alias", "radlib test entry"}; len(e.Names) != 3 || e.Names[0] != want[0] || e.Names[1] != want[1] || e.Names[2] != want[2] {
		t.Errorf("names %q", e.Names)
	}
	for i, want := range map[int]int32{NumColumns: 80, NumInitTabs: 8, NumLines: 24, NumMaxColors: 0x1000000, NumMaxPairs: 0x10000, 3: NumAbsent} {
		if e.Nums[i] != want {
			t.Errorf("number %d = %d, want %d", i, e.Nums[i], want)
		}
	}
	if !e.Bools[BoolAutoRightMargin] || !e.Bools[BoolBackColorErase] || e.Bools[0] {
		t.Errorf("booleans %v", e.Bools)
	}
	if e.Strings[StrClearScreen] != "\x1b[H\x1b[2J" || e.Strings[1] != "\a" || len(e.Strings) != 3 {
		t.Errorf("strings %q", e.Strings)
	}
	if len(e.ExtBools) != 2 || !e.ExtBools["Tc"] || !e.ExtBools["AX"] {
		t.Errorf("extended booleans %v", e.ExtBools)
	}
	if len(e.ExtNums) != 2 || e.ExtNums["U8"] != 1 || e.ExtNums["Xn"] != 70000 {
		t.Errorf("extended numbers %v", e.ExtNums)
	}
	want := map[string]string{"Ss": "\x1b[%p1%d q", "Se": "\x1b[2 q", "Empty": ""}
	if len(e.ExtStrings) != len(want) {
		t.Errorf("extended strings %q, want %q", e.ExtStrings, want)
	}
	for k, v := range want {
		if got, ok := e.ExtStrings[k]; !ok || got != v {
			t.Errorf("%s = %q (present %v), want %q", k, got, ok, v)
		}
	}
}

// Entries installed on this machine parse, where there are any.
func TestParseSystem(t *testing.T) {
	n := 0
	for _, dir := range []string{"/usr/share/terminfo", "/lib/terminfo", "/etc/terminfo"} {
		for _, name := range []string{"x/xterm", "x/xterm-256color", "l/linux", "v/vt100", "d/dumb"} {
			b, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			n++
			e, err := Parse(b)
			if err != nil {
				t.Errorf("%s/%s: %v", dir, name, err)
				continue
			}
			if len(e.Names) == 0 || e.Names[0] != filepath.Base(name) {
				t.Errorf("%s/%s: names %q", dir, name, e.Names)
			}
		}
	}
	if n == 0 {
		t.Skip("no terminfo entries installed")
	}
}

// Every cut of a good entry, and a few hand-made bad ones, are errors.
func TestParseBad(t *testing.T) {
	for _, file := range []string{"xterm-radterm.compiled", "radlib-test.compiled"} {
		b := readTestdata(t, file)
		for i := range len(b) {
			if _, err := Parse(b[:i]); err != nil && !errors.Is(err, ErrFormat) {
				t.Fatalf("%s cut at %d: %v", file, i, err)
			}
		}
		if _, err := Parse(b[:len(b)-1]); !errors.Is(err, ErrFormat) {
			t.Errorf("%s less its last byte: %v", file, err)
		}
		if _, err := Parse(append(b[:len(b):len(b)], 0)); !errors.Is(err, ErrFormat) {
			t.Errorf("%s with a byte added: %v", file, err)
		}
	}
	if _, err := Parse(make([]byte, DefaultMaxSize+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge: %v", err)
	}
	if _, err := Parse([]byte{0x1f, 0x02, 0, 0}); !errors.Is(err, ErrMagic) || !errors.Is(err, ErrFormat) {
		t.Errorf("bad magic: %v", err)
	}
	// Counts far larger than the entry.
	if _, err := Parse([]byte{0x1a, 0x01, 2, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 0, 0, 'a', 0}); !errors.Is(err, ErrFormat) {
		t.Errorf("big counts: %v", err)
	}
	// A NUL inside the names.
	if _, err := Parse([]byte{0x1a, 0x01, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 'a', 0, 'b', 0}); !errors.Is(err, ErrFormat) {
		t.Errorf("NUL in names: %v", err)
	}
}

func TestInstall(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "made", "terminfo")
	b := radterm(t)
	for range 2 {
		if err := Install(dir, "xterm-radterm", b); err != nil {
			t.Fatal(err)
		}
	}
	for _, sub := range []string{"x", "78"} {
		got, err := os.ReadFile(filepath.Join(dir, sub, "xterm-radterm"))
		if err != nil || !bytes.Equal(got, b) {
			t.Errorf("%s: %v", sub, err)
		}
		ents, _ := os.ReadDir(filepath.Join(dir, sub))
		if len(ents) != 1 {
			t.Errorf("%s holds %d files, want 1 (no temporary files left)", sub, len(ents))
		}
	}
	// A changed file is put right; an alias is a valid name.
	os.WriteFile(filepath.Join(dir, "x", "xterm-radterm"), []byte("old"), 0o644)
	if err := Install(dir, "xterm-radterm", b); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "x", "xterm-radterm")); !bytes.Equal(got, b) {
		t.Error("changed file not replaced")
	}
	if err := Install(dir, "rt-alias", readTestdata(t, "radlib-test.compiled")); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", ".", "..", "a/b", `..\x`, "a\x00", "xterm-other", "RadTerm terminal emulator/", "RadTerm terminal emulator"} {
		if err := Install(dir, bad, b); !errors.Is(err, ErrName) {
			t.Errorf("name %q: %v", bad, err)
		}
	}
	if err := Install(dir, "xterm-radterm", b[:10]); !errors.Is(err, ErrFormat) {
		t.Errorf("bad entry: %v", err)
	}
}

// A letter directory that is a symbolic link is refused, so nothing is
// written outside dir.
func TestInstallSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	tmp := t.TempDir()
	dir, outside := filepath.Join(tmp, "terminfo"), filepath.Join(tmp, "outside")
	os.Mkdir(dir, 0o755)
	os.Mkdir(outside, 0o755)
	if err := os.Symlink(outside, filepath.Join(dir, "x")); err != nil {
		t.Skip(err)
	}
	if err := Install(dir, "xterm-radterm", radterm(t)); err == nil {
		t.Error("installed through a symbolic link")
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Errorf("wrote %d files outside dir", len(ents))
	}
}

func FuzzParse(f *testing.F) {
	f.Add(radterm(f))
	f.Add(readTestdata(f, "radlib-test.compiled"))
	f.Add([]byte{0x1a, 0x01, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 'a', 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		e, err := Parse(b)
		if err == nil && len(e.Names) == 0 {
			t.Error("no names")
		}
	})
}
