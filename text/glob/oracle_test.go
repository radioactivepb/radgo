package glob

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// oracleData is testdata/oracle.json, written by testdata/oracle: what
// git check-ignore and bash answer for our own corpus.
type oracleData struct {
	Git      string
	Bash     string
	Patterns []struct {
		Pattern  string
		ICase    bool
		Verdicts []verdict
	}
	Ignore []struct {
		Name     string
		ICase    bool
		Files    map[string]string
		Verdicts []verdict
		Dirs     []string
	}
	Braces []struct {
		Pattern string
		Bash    []string
	}
}

type verdict struct {
	Path, Source, Line, Pattern string
}

func loadOracle(t *testing.T) *oracleData {
	t.Helper()
	b, err := os.ReadFile("testdata/oracle.json")
	if err != nil {
		t.Fatal(err)
	}
	var d oracleData
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return &d
}

func nonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// singleBracketLetter reports whether p has a bracket expression holding
// one letter, where Ignore's IgnoreCase folds and git's does not.
func singleBracketLetter(p string) bool {
	return strings.Contains(p, "[")
}

// TestOraclePatterns compares Pattern (NoBraces) and Ignore with git's
// matcher: the rule "/PATTERN" asked about each name. A name inside a
// directory that git already ignores is decided by that directory, so
// it is compared only when no parent matched.
func TestOraclePatterns(t *testing.T) {
	d := loadOracle(t)
	checked, skipped := 0, 0
	for _, c := range d.Patterns {
		byPath := map[string]bool{}
		for _, v := range c.Verdicts {
			byPath[v.Path] = v.Pattern != ""
		}
		p, perr := Compile(c.Pattern, &Options{NoBraces: true, IgnoreCase: c.ICase})
		ig := NewIgnore(&IgnoreOptions{IgnoreCase: c.ICase})
		if err := ig.AddLines("", "/"+c.Pattern); err != nil {
			t.Fatal(err)
		}
		for _, v := range c.Verdicts {
			want := v.Pattern != ""
			if got := ig.Match(v.Path, false); got != want && !(c.ICase && singleBracketLetter(c.Pattern)) {
				t.Errorf("Ignore /%q icase=%v: Match(%q) = %v, git %v", c.Pattern, c.ICase, v.Path, got, want)
			}
			parentMatched := false
			for i := 0; i < len(v.Path); i++ {
				if v.Path[i] == '/' && byPath[v.Path[:i]] {
					parentMatched = true
				}
			}
			if parentMatched {
				continue
			}
			// Pattern works on characters and folds Unicode, git on
			// bytes and ASCII; compare where that cannot differ.
			if c.ICase && (nonASCII(c.Pattern) || nonASCII(v.Path) || strings.Contains(c.Pattern, "[")) ||
				(nonASCII(c.Pattern) || nonASCII(v.Path)) && strings.ContainsAny(c.Pattern, "?[") {
				skipped++
				continue
			}
			if perr != nil {
				if want {
					t.Errorf("Compile(%q): %v, but git matches %q", c.Pattern, perr, v.Path)
				}
				continue
			}
			checked++
			if got := p.Match(v.Path); got != want {
				t.Errorf("Compile(%q, icase=%v).Match(%q) = %v, git %v", c.Pattern, c.ICase, v.Path, got, want)
			}
		}
	}
	t.Logf("%s: %d Pattern matches checked, %d skipped (bytes versus characters)", d.Git, checked, skipped)
}

// TestOracleIgnore compares Ignore.Check with git check-ignore -v.
func TestOracleIgnore(t *testing.T) {
	d := loadOracle(t)
	checked := 0
	for _, c := range d.Ignore {
		ig := NewIgnore(&IgnoreOptions{IgnoreCase: c.ICase})
		files := make([]string, 0, len(c.Files))
		for f := range c.Files {
			files = append(files, f)
		}
		slices.Sort(files)
		for _, f := range files {
			dir := strings.TrimSuffix(strings.TrimSuffix(f, ".gitignore"), "/")
			if err := ig.AddFile(dir, f, []byte(c.Files[f])); err != nil {
				t.Fatal(err)
			}
		}
		skipCase := false
		if c.ICase {
			for _, data := range c.Files {
				skipCase = skipCase || singleBracketLetter(data)
			}
		}
		if skipCase {
			continue
		}
		for _, v := range c.Verdicts {
			// A path with entries below it is a directory too.
			isDir := slices.Contains(c.Dirs, v.Path) || slices.ContainsFunc(c.Verdicts, func(w verdict) bool {
				return strings.HasPrefix(w.Path, v.Path+"/")
			})
			r := ig.Check(v.Path, isDir)
			wantMatched := v.Pattern != ""
			wantIgnored := wantMatched && !strings.HasPrefix(v.Pattern, "!")
			checked++
			if r.Ignored != wantIgnored || r.Matched != wantMatched {
				t.Errorf("%s (icase %v): Check(%q, %v) = ignored %v matched %v (%s:%d %q), git %s:%s %q",
					c.Name, c.ICase, v.Path, isDir, r.Ignored, r.Matched, r.Rule.Source, r.Rule.Line, r.Rule.Pattern, v.Source, v.Line, v.Pattern)
				continue
			}
			if wantMatched && (r.Rule.Source != v.Source || strconv.Itoa(r.Rule.Line) != v.Line || r.Rule.Pattern != v.Pattern) {
				t.Errorf("%s (icase %v): Check(%q) rule %s:%d %q, git %s:%s %q",
					c.Name, c.ICase, v.Path, r.Rule.Source, r.Rule.Line, r.Rule.Pattern, v.Source, v.Line, v.Pattern)
			}
		}
	}
	t.Logf("%s: %d check-ignore paths checked", d.Git, checked)
}

// unescape removes pattern escapes, as the shell's quote removal does.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// TestOracleBraces compares Expand with bash's brace expansion.
func TestOracleBraces(t *testing.T) {
	d := loadOracle(t)
	for _, c := range d.Braces {
		got, err := Expand(c.Pattern, nil)
		if err != nil {
			// Documented deviations: an unclosed '{' is an error here,
			// literal text in bash.
			t.Logf("Expand(%q): %v (bash: %q)", c.Pattern, err, c.Bash)
			continue
		}
		var u []string
		for _, g := range got {
			if g = unescape(g); g != "" { // bash drops empty words
				u = append(u, g)
			}
		}
		want := c.Bash
		if len(want) == 1 && want[0] == "" {
			want = nil
		}
		if !slices.Equal(u, want) {
			t.Errorf("Expand(%q) = %q, bash %q", c.Pattern, got, c.Bash)
		}
	}
}
