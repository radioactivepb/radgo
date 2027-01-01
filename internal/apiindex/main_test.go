package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The committed index is what the source says now.
func TestFresh(t *testing.T) {
	if err := run([]string{"-dir", "../..", "-check"}, nil); err != nil {
		t.Fatal(err)
	}
}

// module writes a small module with one package that differs by platform.
func module(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod": "module example.invalid/m\n\ngo 1.24\n\ntoolchain go1.26.12\n",
		"radlib/sys/beep/doc.go": `// Package beep plays a sound. It has more to say.
//
// # Status
//
// Stable: a test.
package beep
`,
		"radlib/sys/beep/beep.go": `package beep

import "io"

// Volumes.
const (
	Quiet Level = iota
	Loud
	hidden
)

// Level is how loud.
type Level int

// Play plays r.
//
// Experimental: new.
func Play(r io.Reader, l Level) error { return nil }

// A Player plays.
type Player struct {
	io.Closer
	// Rate is in hertz.
	Rate, depth int
}

// Stop stops.
func (p *Player) Stop() {}

type quiet struct{}

func (quiet) Hush() {}
`,
		"radlib/sys/beep/bell_linux.go": `package beep

// Bell rings.
func Bell(times int) {}
`,
		"radlib/sys/beep/bell_windows.go": `package beep

func Bell(n int) {}

// Chime is here only with a new Go.
func Chime() {}
`,
		"radlib/sys/beep/new.go": `//go:build darwin && go1.27

package beep

func TooNew() {}
`,
		"radlib/sys/beep/beep_test.go":     "package beep\n\nfunc InATest() {}\n",
		"radlib/sys/beep/internal/x/x.go":  "package x\n\nfunc Internal() {}\n",
		"radlib/sys/beep/testdata/y.go":    "package y\n\nfunc Data() {}\n",
		"radui/demo/main.go":               "package main\n\nfunc Command() {}\n",
		"radui/only/only_darwin.go":        "// Package only is for Macs.\npackage only\n",
		"docs/api/symbols/radlib-gone.txt": "old\n",
		"radlib/nested/go.mod":             "module nested\n",
		"radlib/nested/nested.go":          "package nested\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestIndex(t *testing.T) {
	dir := module(t)
	if err := run([]string{"-dir", dir, "-check"}, nil); err == nil || !strings.Contains(err.Error(), "radlib-gone.txt") {
		t.Fatalf("check before writing: %v", err)
	}
	if err := run([]string{"-dir", dir}, nil); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-dir", dir, "-check"}, nil); err != nil {
		t.Fatal("check after writing:", err)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	want := `
== radlib/sys/beep
const Loud Level
const Quiet Level = iota
`
	got := read("docs/api/symbols/radlib-sys.txt")
	want = strings.Replace(want, " = iota", "", 1)
	want += `func Bell(times int)  [linux windows]
func Chime()  [windows]
func Play(r io.Reader, l Level) error  (experimental)
type Level int
type Player struct
embedded Player.Closer io.Closer
field Player.Rate int
func (p *Player) Stop()
`
	if !strings.HasSuffix(got, want) {
		t.Errorf("symbols:\n%s\nwant the end:%s", got, want)
	}
	index := read("docs/api/packages.md")
	for _, line := range []string{"- `radlib/sys/beep`: Package beep plays a sound.\n", "- `radui/only` (darwin only): Package only is for Macs.\n"} {
		if !strings.Contains(index, line) {
			t.Errorf("index lacks %q:\n%s", line, index)
		}
	}
	if llms := read("llms.txt"); !strings.Contains(llms, "2 public packages") || !strings.Contains(llms, "docs/api/symbols/radui-only.txt") {
		t.Errorf("llms.txt:\n%s", llms)
	}
	if _, err := os.Stat(filepath.Join(dir, "docs", "api", "symbols", "radlib-gone.txt")); !os.IsNotExist(err) {
		t.Errorf("old symbol file still there: %v", err)
	}

	// CRLF line ends are not a change; a new doc sentence in the package is.
	path := filepath.Join(dir, "llms.txt")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(read("llms.txt"), "\n", "\r\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-dir", dir, "-check"}, nil); err != nil {
		t.Error("CRLF:", err)
	}
	src := filepath.Join(dir, "radlib", "sys", "beep", "doc.go")
	if err := os.WriteFile(src, []byte("// Package beep beeps.\npackage beep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-dir", dir, "-check"}, nil); err == nil || !strings.Contains(err.Error(), indexFile) {
		t.Errorf("check after a doc change: %v", err)
	}
}

func TestSearch(t *testing.T) {
	dir := module(t)
	find := func(q string) string {
		var b strings.Builder
		if err := run([]string{"-dir", dir, "-q", q}, &b); err != nil {
			return err.Error()
		}
		return b.String()
	}
	if got := find("play sound"); !strings.HasPrefix(got, "package radlib/sys/beep\n    Package beep plays a sound.\n") ||
		!strings.Contains(got, "radlib/sys/beep: func Play(r io.Reader, l Level) error  (experimental)\n    Play plays r.\n") {
		t.Errorf("play sound:\n%s", got)
	}
	// Every word has to match.
	if got := find("play xylophone"); !strings.HasPrefix(got, "nothing matches") {
		t.Errorf("no match: %q", got)
	}
	if got := find("bell"); !strings.Contains(got, "func Bell(times int)  [linux windows]") {
		t.Errorf("platforms: %q", got)
	}
}

func TestWords(t *testing.T) {
	got := strings.Join(words("NewHTTPServer radlib/sys"), " ")
	if want := "newhttpserver new http server radlib sys"; got != want {
		t.Errorf("words = %q, want %q", got, want)
	}
}
