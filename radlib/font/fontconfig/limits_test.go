package fontconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// These tests are the review's proofs of concept (0.3 review 2, #347):
// configuration files written by anyone who can write the user's home
// directory must not make Load, Substitute or Rejected slow or large.

// timed runs f and fails t if it takes longer than Scale(limit). It is a
// loose bound on the whole call, far above what a slow machine needs and
// below what the faults these tests are for took; the tests say what the
// budget cut off.
func timed(t *testing.T, what string, limit time.Duration, f func()) {
	t.Helper()
	start := time.Now()
	f()
	if d := time.Since(start); d > testutil.Scale(limit) {
		t.Errorf("%s took %v, want under %v", what, d, testutil.Scale(limit))
	}
}

// Long strings: the work budget counted values, not bytes, so a rule
// list compared 64 strings of 64 KiB per rule (11 s per Substitute).
func TestSubstituteLongStrings(t *testing.T) {
	var b strings.Builder
	b.WriteString(head + `<match><edit name="family" mode="assign">`)
	for range 64 {
		b.WriteString("<string>" + strings.Repeat("a", 64<<10) + "</string>")
	}
	b.WriteString("</edit></match>\n")
	for range 2000 {
		b.WriteString(`<match><test name="family" compare="contains"><string>zz</string></test><edit name="weight"><int>1</int></edit></match>` + "\n")
	}
	b.WriteString("</fontconfig>")
	c, err := Parse("long.conf", []byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	timed(t, "Substitute", 5*time.Second, func() { got = c.Substitute(Pattern{Families: []string{"x"}}) })
	if len(got) != 1 || got[0] != "x" {
		t.Errorf("Substitute = %d names, want the input: strings over %d bytes are not used", len(got), maxString)
	}
}

// At the string cap: 1024 values of 1000 bytes and 52,000 rules testing
// them, about 7.8 MB. Without a byte-based budget this is minutes per call.
func TestSubstituteWorkBudgetBytes(t *testing.T) {
	var b strings.Builder
	b.WriteString(head + `<match><edit name="family" mode="assign">`)
	for i := range maxValues {
		fmt.Fprintf(&b, "<string>%04d%s</string>", i, strings.Repeat("a", 996))
	}
	b.WriteString("</edit></match>\n")
	for i := range 52_000 {
		// Each of these rules reads a megabyte of values, so a budget that
		// counts bytes ends after about 30 of them. One that counts only
		// values would still reach this one, whatever the machine's speed.
		if i == 200 {
			b.WriteString(`<match><edit name="family" mode="prepend_first"><string>Late</string></edit></match>` + "\n")
		}
		b.WriteString(`<match><test name="family" compare="contains"><string>zz</string></test><edit name="weight"><int>1</int></edit></match>` + "\n")
	}
	b.WriteString("</fontconfig>")
	c, err := Parse("budget.conf", []byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d bytes, %d rules", b.Len(), len(c.rules))
	var got []string
	timed(t, "Substitute", 5*time.Second, func() { got = c.Substitute(Pattern{Families: []string{"x"}}) })
	if len(got) != maxValues || got[0] == "Late" {
		t.Errorf("Substitute = %d names, want %d and no rule past the work budget", len(got), maxValues)
	}
	timed(t, "Rendering", 5*time.Second, func() { c.Rendering(Pattern{Families: []string{"x"}}, "") })
}

// One rule that alternates tests and edits over long lists, or an alias
// with many families and <test>s, is many rules' work: the budget ends it.
func TestWorkBudgetWithinRule(t *testing.T) {
	const all = `<test name="family" qual="all" compare="not_contains"><string>zz</string></test>`
	var b strings.Builder
	b.WriteString(head + `<match><edit name="family" mode="assign">`)
	for i := range maxValues {
		fmt.Fprintf(&b, "<string>%04d%s</string>", i, strings.Repeat("a", 996))
	}
	b.WriteString("</edit>" + strings.Repeat(all+`<edit name="weight"><int>1</int></edit>`, 20_000))
	b.WriteString(`<edit name="family" mode="prepend_first"><string>Late</string></edit></match></fontconfig>`)
	alias := head + `<alias>` + strings.Repeat("<family>x</family>", 20_000) + strings.Repeat(all, 20_000) +
		`<prefer><family>Y</family></prefer></alias></fontconfig>`
	for _, data := range []string{b.String(), alias} {
		c, err := Parse("rule.conf", []byte(data))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		timed(t, "Substitute", 5*time.Second, func() { got = c.Substitute(Pattern{Families: []string{"x"}}) })
		if len(got) == 0 || got[0] == "Late" {
			t.Errorf("Substitute = %d names: a rule past the work budget went on", len(got))
		}
	}
}

// An edit with more values than a property holds was copied whole by
// every rule that ran it, but charged for maxValues (12 s for this one).
func TestSubstituteWideEdit(t *testing.T) {
	c, err := Parse("wide.conf", []byte(head+`<alias>`+strings.Repeat("<family>x</family>", 60_000)+
		`<default>`+strings.Repeat("<family>y</family>", 190_000)+`</default></alias></fontconfig>`))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	timed(t, "Substitute", 5*time.Second, func() { got = c.Substitute(Pattern{Families: []string{"x"}}) })
	if !slices.Equal(got, []string{"x", "y"}) {
		t.Errorf("Substitute = %d names, want x, y", len(got))
	}
}

// Including one directory over and over listed it every time (89 s for
// 20,000 includes of a directory of 9,999 files). Spellings of the same
// directory and links to it are read once too.
func TestLoadRepeatedDirectoryInclude(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, "d")
	if err := os.Mkdir(d, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 2000 {
		if err := os.WriteFile(filepath.Join(d, fmt.Sprintf("x%d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(d, "10-a.conf"), []byte(head+`<alias><family>sans-serif</family><prefer><family>A</family></prefer></alias></fontconfig>`), 0o644); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString(head)
	links := 0
	if runtime.GOOS != "windows" {
		for i := range 50 {
			if os.Symlink(d, filepath.Join(dir, fmt.Sprintf("link%d", i))) == nil {
				fmt.Fprintf(&b, "<include>link%d</include>\n", i)
				links++
			}
		}
	}
	for range 5000 {
		b.WriteString("<include>d</include><include>d/</include><include>d/.</include><include>" + d + "/../d</include>\n")
	}
	b.WriteString("</fontconfig>")
	top := filepath.Join(dir, "fonts.conf")
	if err := os.WriteFile(top, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	var c *Config
	var err error
	// Reading d for each of the 20000 includes runs into the entry budget,
	// or takes over 10 s; a slow runner needs 1.1 s to look them all up.
	timed(t, "Load", 5*time.Second, func() { c, err = Load(&Options{File: top, Getenv: env(nil)}) })
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.Files()); n != 2 {
		t.Errorf("%d files read, want 2 (links: %d): %v", n, links, c.Files())
	}
	if got := sub(c, "", "sans-serif"); got != "A,sans-serif" {
		t.Errorf("Substitute = %s", got)
	}
}

// Distinct directories share one budget of entries.
func TestLoadDirectoryEntryBudget(t *testing.T) {
	fsys := fstest.MapFS{}
	var b strings.Builder
	for i := range 12 {
		fmt.Fprintf(&b, "<include>/d%d</include>", i)
		for j := range 9000 {
			fsys[fmt.Sprintf("d%d/x%d", i, j)] = &fstest.MapFile{}
		}
	}
	fsys["fonts.conf"] = conf(b.String())
	_, err := Load(&Options{File: "/fonts.conf", FS: fsys, Getenv: env(nil)})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

// Many tiny elements: an 8 MiB file of "<a/>" allocated 960 MB and kept
// two million Skipped lines.
func TestParseManyElements(t *testing.T) {
	data := []byte(head + strings.Repeat("<a/>", (DefaultMaxBytes-len(head))/4-4) + "</fontconfig>")
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var err error
	timed(t, "Parse", time.Second, func() { _, err = Parse("many.conf", data) })
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 200<<20 {
		t.Errorf("Parse allocated %d MB, want under 200", alloc>>20)
	}

	c := mustParse(t, strings.Repeat("<a/>", 5000))
	s := c.Skipped()
	if len(s) != maxSkipped+1 || s[len(s)-1] != "... and 4000 more" {
		t.Errorf("Skipped has %d lines, last %q", len(s), s[len(s)-1])
	}
}

// Many star-heavy globs made each Rejected call take 3 ms.
func TestRejectedManyGlobs(t *testing.T) {
	var b strings.Builder
	b.WriteString(head + "<selectfont><rejectfont>")
	for i := 0; b.Len() < 7<<20; i++ {
		switch i % 3 {
		case 0:
			b.WriteString("<glob>*" + strings.Repeat("a*", 500) + "b</glob>")
		case 1:
			b.WriteString("<glob>*" + strings.Repeat("a", 100) + "b*</glob>")
		default:
			b.WriteString("<glob>*" + strings.Repeat("a?", 31) + "b*</glob>")
		}
	}
	b.WriteString("</rejectfont></selectfont></fontconfig>")
	c, err := Parse("globs.conf", []byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.rejects); n == 0 || n > maxGlobs {
		t.Errorf("%d globs kept", n)
	}
	path := "/home/u/.fonts/" + strings.Repeat("a", 200) + ".ttf"
	const calls = 1000
	timed(t, fmt.Sprintf("%d Rejected calls", calls), time.Second, func() {
		for range calls {
			if c.Rejected(path) {
				t.Fatal("rejected")
			}
		}
	})
	// Linear in the path's length (the old matcher was quadratic for
	// "*aaaa...ab*" on "aaaa...").
	testutil.CheckGrowth(t, 400, 3200, 1.6, func(n int) func() {
		p := "/" + strings.Repeat("a", n)
		return func() { c.Rejected(p) }
	})
}

// refGlob is the backtracking matcher the compiled globs replaced, the
// reference for FuzzGlob. It had a bug, fixed here: it compared a '*' in
// the glob with the path's byte before treating it as a star, so "*" did
// not match "*0".
func refGlob(g, s string) bool {
	gi, si := 0, 0
	star, mark := -1, 0
	for si < len(s) {
		switch {
		case gi < len(g) && g[gi] == '*':
			star, mark = gi, si
			gi++
		case gi < len(g) && (g[gi] == '?' || g[gi] == s[si]):
			gi++
			si++
		case star >= 0:
			gi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for gi < len(g) && g[gi] == '*' {
		gi++
	}
	return gi == len(g)
}

func FuzzGlob(f *testing.F) {
	for _, s := range [][2]string{
		{"*.pcf*", "/usr/share/fonts/x.pcf.gz"}, {"a*b?c*", "axxbycd"}, {"*a?a*", "aba"},
		{"?*?", "ab"}, {"**", ""}, {"a*a", "a"}, {"*ab*ab*", "abab"}, {"*a?b*", "aab"},
	} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, g, s string) {
		c, ok := compileGlob(g)
		if !ok {
			return
		}
		if got, want := c.match(s), refGlob(g, s); got != want {
			t.Fatalf("glob %q on %q = %v, want %v", g, s, got, want)
		}
	})
}

func TestFoldKey(t *testing.T) {
	for _, tc := range [][2]string{
		{"Noto Sans", "NOTO sans"}, {"k", "\u212a"}, {"s", "\u017f"}, {"ß", "ẞ"},
		{"Σίσυφος", "ΣΊΣΥΦΟΣ"}, {"\xff", "\xfe"}, {"\xff", "\ufffd"},
	} {
		if want, got := strings.EqualFold(tc[0], tc[1]), foldKey(tc[0]) == foldKey(tc[1]); got != want {
			t.Errorf("foldKey(%q) == foldKey(%q) is %v, EqualFold %v", tc[0], tc[1], got, want)
		}
	}
	if foldKey("a") == foldKey("b") {
		t.Error("a and b fold alike")
	}
}
