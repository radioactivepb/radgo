package term

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/encoding/terminfo"
)

// entry parses a compiled entry from encoding/terminfo's test data.
func entry(t *testing.T, name string) *terminfo.Entry {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "encoding", "terminfo", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	e, err := terminfo.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func colorsEntry(n int32) *terminfo.Entry {
	nums := make([]int32, terminfo.NumMaxColors+1)
	for i := range nums {
		nums[i] = terminfo.NumAbsent
	}
	nums[terminfo.NumMaxColors] = n
	return &terminfo.Entry{Names: []string{"x"}, Nums: nums}
}

func TestDetectColor(t *testing.T) {
	entries := map[string]*terminfo.Entry{
		"xterm-radterm": entry(t, "xterm-radterm.compiled"), // RGB, Tc, 256 colours
		"radlib-test":   entry(t, "radlib-test.compiled"),   // Tc, colors#0x1000000
		"xterm":         colorsEntry(8),
		"xterm-256":     colorsEntry(256),
		"xterm-direct2": colorsEntry(1 << 24),
		"vt100":         {Names: []string{"vt100"}},
		"mono":          colorsEntry(2),
	}
	lookup := func(name string) (*terminfo.Entry, error) {
		if e, ok := entries[name]; ok {
			return e, nil
		}
		return nil, terminfo.ErrNotFound
	}
	noConsole := func() (ColorLevel, bool) { return ColorNone, false }
	for _, c := range []struct {
		env     string // space-separated NAME=value pairs
		notTerm bool
		console ColorLevel // -1: not a Windows console
		want    ColorLevel
	}{
		{"TERM=xterm-radterm", false, -1, ColorTrue},
		{"TERM=radlib-test", false, -1, ColorTrue},
		{"TERM=xterm", false, -1, Color16},
		{"TERM=xterm-256", false, -1, Color256},
		{"TERM=xterm-direct2", false, -1, ColorTrue},
		{"TERM=vt100", false, -1, ColorNone},
		{"TERM=mono", false, -1, ColorNone},
		// No terminfo entry: by name.
		{"TERM=foo-256color", false, -1, Color256},
		{"TERM=foo-direct", false, -1, ColorTrue},
		{"TERM=foo", false, -1, Color16},
		{"TERM=../../etc/passwd", false, -1, Color16},
		{"", false, -1, ColorNone},
		{"TERM=dumb", false, -1, ColorNone},
		// COLORTERM raises any terminal but a dumb one... and wins over
		// the entry.
		{"TERM=xterm COLORTERM=truecolor", false, -1, ColorTrue},
		{"TERM=vt100 COLORTERM=24BIT", false, -1, ColorTrue},
		{"TERM=xterm COLORTERM=yes", false, -1, Color16},
		{"TERM=dumb COLORTERM=truecolor", false, -1, ColorNone},
		{"COLORTERM=truecolor", false, -1, ColorTrue},
		// Not a terminal.
		{"TERM=xterm-radterm COLORTERM=truecolor", true, -1, ColorNone},
		// NO_COLOR wins over everything.
		{"TERM=xterm-radterm NO_COLOR=1", false, -1, ColorNone},
		{"TERM=xterm NO_COLOR=1 FORCE_COLOR=3", false, -1, ColorNone},
		{"TERM=xterm NO_COLOR=", false, -1, Color16},
		// Forcing.
		{"TERM=xterm FORCE_COLOR=0", false, -1, ColorNone},
		{"TERM=xterm FORCE_COLOR=false", false, -1, ColorNone},
		{"FORCE_COLOR=1", true, -1, Color16},
		{"FORCE_COLOR=true", true, -1, Color16},
		{"FORCE_COLOR=yes", true, -1, Color16},
		{"FORCE_COLOR=2", true, -1, Color256},
		{"FORCE_COLOR=3", true, -1, ColorTrue},
		{"TERM=dumb FORCE_COLOR=1", true, -1, Color16},
		{"TERM=xterm-radterm FORCE_COLOR=1", true, -1, ColorTrue}, // a floor, not a cap
		{"CLICOLOR_FORCE=1", true, -1, Color16},
		{"CLICOLOR_FORCE=0", true, -1, ColorNone},
		{"TERM=xterm-256 CLICOLOR_FORCE=1", true, -1, Color256},
		{"FORCE_COLOR=3 CLICOLOR_FORCE=1", true, -1, ColorTrue},
		// A Windows console decides by its VT mode, whatever TERM says.
		{"TERM=xterm-radterm", false, ColorNone, ColorNone},
		{"", false, ColorTrue, ColorTrue},
		{"FORCE_COLOR=2", false, ColorNone, Color256},
	} {
		env := map[string]string{}
		for _, kv := range strings.Fields(c.env) {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		console := noConsole
		if c.console >= 0 {
			console = func() (ColorLevel, bool) { return c.console, true }
		}
		got := detectColor(!c.notTerm, console, func(k string) string { return env[k] }, lookup)
		if got != c.want {
			t.Errorf("%q (terminal %v, console %v): %v, want %v", c.env, !c.notTerm, c.console, got, c.want)
		}
	}
}

// DetectColor itself: a pipe is not a terminal, so with nothing forcing
// colour it gets none.
func TestDetectColorPipe(t *testing.T) {
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("CLICOLOR_FORCE", "")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	for _, f := range []*os.File{w, nil} {
		if l := DetectColor(f); l != ColorNone {
			t.Errorf("DetectColor(%v) = %v", f, l)
		}
	}
	t.Setenv("FORCE_COLOR", "2")
	t.Setenv("NO_COLOR", "")
	t.Setenv("COLORTERM", "")
	t.Setenv("TERM", "") // so no terminfo file is read
	if l := DetectColor(w); l != Color256 {
		t.Errorf("FORCE_COLOR=2 on a pipe: %v", l)
	}
}

func TestColorLevelString(t *testing.T) {
	for l, want := range map[ColorLevel]string{ColorNone: "none", Color16: "16", Color256: "256", ColorTrue: "truecolor", 7: "ColorLevel(7)", -1: "ColorLevel(-1)"} {
		if l.String() != want {
			t.Errorf("%d: %q, want %q", int(l), l.String(), want)
		}
	}
}
