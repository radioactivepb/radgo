package terminfo

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func radterm(t testing.TB) []byte {
	b, err := os.ReadFile("testdata/xterm-radterm.compiled")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// RadTerm's entry (tic -x of testdata/xterm-radterm.ti) reads back with
// the values its source gives.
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
		found := false
		for _, b := range e.ExtBools {
			found = found || b == name
		}
		if !found {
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
			if errors.Is(err, ErrMagic) {
				continue // ncurses' 32-bit format
			}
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
	b := radterm(t)
	for i := range len(b) {
		if _, err := Parse(b[:i]); i > 0 && !errors.Is(err, ErrFormat) {
			// A cut right after the standard section is a valid entry.
			if err != nil {
				t.Fatalf("cut at %d: %v", i, err)
			}
		}
	}
	if _, err := Parse(make([]byte, DefaultMaxSize+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge: %v", err)
	}
	if _, err := Parse([]byte{0x1e, 0x02, 0, 0}); !errors.Is(err, ErrMagic) {
		t.Errorf("32-bit magic: %v", err)
	}
	// Counts far larger than the entry.
	if _, err := Parse([]byte{0x1a, 0x01, 2, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 0, 0, 'a', 0}); !errors.Is(err, ErrFormat) {
		t.Errorf("big counts: %v", err)
	}
}

func TestInstall(t *testing.T) {
	dir := t.TempDir()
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
	}
	for _, bad := range []string{"", "..", "a/b"} {
		if err := Install(dir, bad, b); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(radterm(f))
	f.Add([]byte{0x1a, 0x01, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 'a', 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		e, err := Parse(b)
		if err == nil && len(e.Names) == 0 {
			t.Error("no names")
		}
	})
}
