package glob

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf8"
)

func TestMatchTable(t *testing.T) {
	tests := []struct {
		pattern string
		opt     *Options
		yes, no []string
	}{
		{"*.go", nil, []string{"a.go", ".go", ".x.go"}, []string{"a/b.go", "a.goo"}},
		{"src/**/*.go", nil, []string{"src/a.go", "src/x/y/a.go"}, []string{"src.go", "src/a.c", "a/src/b.go"}},
		{"**", nil, []string{"", "a", "a/b/c", ".git"}, nil},
		{"x/**", nil, []string{"x/", "x/a", "x/a/b"}, []string{"x", "y/a"}},
		{"**/x", nil, []string{"x", "a/x", "a/b/x"}, []string{"ax", "x/a"}},
		{"x/**/y", nil, []string{"x/y", "x/a/y", "x/a/b/y"}, []string{"xy", "x/ay"}},
		{"a**b", nil, []string{"ab", "axxb"}, []string{"a/b", "ax/b"}},
		{"**\\/b", nil, []string{"a/b", "a/c/b"}, []string{"b", "ab"}},
		{"*.{jpg,png}", nil, []string{"a.jpg", "b.png"}, []string{"a.gif", "a.{jpg,png}"}},
		{"x{,y}", nil, []string{"x", "xy"}, []string{"y"}},
		{"{a}", nil, []string{"{a}"}, []string{"a"}},
		{"a}", nil, []string{"a}"}, nil},
		{"{a,b/**}/c", nil, []string{"a/c", "b/c", "b/x/y/c"}, []string{"a/x/c"}},
		{"[a-c-e]", nil, []string{"a", "c", "-", "e"}, []string{"d", "f"}},
		{"[]a]", nil, []string{"]", "a"}, []string{"b"}},
		{"[!a]", nil, []string{"b"}, []string{"a", "/"}},
		{"[^a]", nil, []string{"b"}, []string{"a", "/"}},
		{"[z-a]", nil, []string{"z"}, []string{"a", "m"}},
		{"[[:digit:]x]", nil, []string{"1", "x"}, []string{"a"}},
		{"\\*", nil, []string{"*"}, []string{"a"}},
		{"a?c", nil, []string{"abc", "aéc"}, []string{"a/c", "ac"}},
		{"*", &Options{ExplicitDot: true}, []string{"a"}, []string{".a", "a/b"}},
		{"**/*", &Options{ExplicitDot: true}, []string{"a/b"}, []string{".a/b", "a/.b"}},
		{".*", &Options{ExplicitDot: true}, []string{".a"}, []string{"a"}},
		{"*.GO", &Options{IgnoreCase: true}, []string{"a.go", "A.Go"}, []string{"a.gx"}},
		{"Straße", &Options{IgnoreCase: true}, []string{"STRAßE", "straße"}, []string{"strasse"}},
		{"{a,b}", &Options{NoBraces: true}, []string{"{a,b}"}, []string{"a"}},
	}
	for _, tc := range tests {
		p, err := Compile(tc.pattern, tc.opt)
		if err != nil {
			t.Errorf("Compile(%q): %v", tc.pattern, err)
			continue
		}
		for _, n := range tc.yes {
			if !p.Match(n) {
				t.Errorf("%q.Match(%q) = false, want true", tc.pattern, n)
			}
		}
		for _, n := range tc.no {
			if p.Match(n) {
				t.Errorf("%q.Match(%q) = true, want false", tc.pattern, n)
			}
		}
		if p.String() != tc.pattern {
			t.Errorf("String() = %q", p.String())
		}
	}
}

func TestSyntaxErrors(t *testing.T) {
	for _, s := range []string{"[", "[a", "a\\", "{a,b", "{a,[}", "[[:nope:]]", "{1..3}", "[]"} {
		_, err := Compile(s, nil)
		var se *SyntaxError
		if !errors.As(err, &se) || !errors.Is(err, ErrBadPattern) {
			t.Errorf("Compile(%q) = %v, want *SyntaxError matching ErrBadPattern", s, err)
			continue
		}
		if se.Pattern != s || se.Offset < 0 || se.Offset > len(s) || !strings.HasPrefix(err.Error(), "glob: ") {
			t.Errorf("Compile(%q): %#v %q", s, se, err)
		}
		if _, err2 := Expand(s, nil); err2 == nil {
			t.Errorf("Expand(%q) accepted a pattern Compile rejects", s)
		}
	}
}

func TestLimits(t *testing.T) {
	long := strings.Repeat("a", DefaultMaxPatternLength+1)
	if _, err := Compile(long, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("long pattern: %v", err)
	}
	if _, err := Compile("abc", &Options{MaxPatternLength: 2}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxPatternLength: %v", err)
	}
	many := strings.Repeat("{a,b}", 11) // 2048 expansions
	if _, err := Compile(many, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("expansions: %v", err)
	}
	if _, err := Compile(many, &Options{NoBraces: true}); err != nil {
		t.Errorf("NoBraces: %v", err)
	}
	deep := strings.Repeat("{a,", DefaultMaxBraceDepth+1) + strings.Repeat("}", DefaultMaxBraceDepth+1)
	if _, err := Compile(deep, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("depth: %v", err)
	}
	if _, err := Expand("{a,b}{c,d}", &Options{MaxBraceExpansions: 3}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Expand limit: %v", err)
	}
}

func TestExpand(t *testing.T) {
	got, err := Expand("a{b,c}d{e,f}", nil)
	want := []string{"abde", "abdf", "acde", "acdf"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Expand = %q, %v", got, err)
	}
	got, _ = Expand(`x\{a,b}[{,]`, nil)
	if !slices.Equal(got, []string{`x\{a,b}[{,]`}) {
		t.Errorf("Expand escaped = %q", got)
	}
}

func TestLiteralPrefix(t *testing.T) {
	tests := []struct {
		pattern, prefix string
		complete        bool
		opt             *Options
	}{
		{"src/a.go", "src/a.go", true, nil},
		{"src/*.go", "src/", false, nil},
		{`a\*b*`, "a*b", false, nil},
		{"{a,b}", "", false, nil},
		{"12ab", "12", false, &Options{IgnoreCase: true}},
	}
	for _, tc := range tests {
		p := MustCompile(tc.pattern, tc.opt)
		if pre, c := p.LiteralPrefix(); pre != tc.prefix || c != tc.complete {
			t.Errorf("%q.LiteralPrefix() = %q, %v", tc.pattern, pre, c)
		}
	}
}

func TestCouldMatchUnder(t *testing.T) {
	tests := []struct {
		pattern string
		yes, no []string
	}{
		{"src/**/*.go", []string{"", ".", "src", "src/a/b"}, []string{"lib", "srcx"}},
		{"a/b", []string{"a"}, []string{"a/b", "b"}},
		{"*.go", []string{""}, []string{"a"}},
		{"{a,b/c}/d", []string{"a", "b", "b/c"}, []string{"c", "a/d"}},
	}
	for _, tc := range tests {
		p := MustCompile(tc.pattern, nil)
		for _, d := range tc.yes {
			if !p.CouldMatchUnder(d) {
				t.Errorf("%q.CouldMatchUnder(%q) = false", tc.pattern, d)
			}
		}
		for _, d := range tc.no {
			if p.CouldMatchUnder(d) {
				t.Errorf("%q.CouldMatchUnder(%q) = true", tc.pattern, d)
			}
		}
	}
}

func TestQuoteMeta(t *testing.T) {
	for _, s := range []string{"a*b?[c]{d,e}\\", "plain", "", "é{"} {
		for _, opt := range []*Options{nil, {NoBraces: true}, {IgnoreCase: true}} {
			p, err := Compile(QuoteMeta(s), opt)
			if err != nil || !p.Match(s) {
				t.Errorf("QuoteMeta(%q) = %q: %v", s, QuoteMeta(s), err)
			}
		}
	}
}

func TestQuoteIgnore(t *testing.T) {
	for _, s := range []string{"#a", "!b", "c*d", "e ", "f\\g", "sub/h?"} {
		for _, dir := range []bool{false, true} {
			ig := NewIgnore(nil)
			line := QuoteIgnore(s, dir)
			if err := ig.AddLines("", line); err != nil {
				t.Fatal(err)
			}
			if !ig.Match(s, dir) {
				t.Errorf("QuoteIgnore(%q, %v) = %q does not match", s, dir, line)
			}
			if dir && ig.Match(s, false) {
				t.Errorf("QuoteIgnore(%q, true) = %q matches a file", s, line)
			}
			if ig.Match(s+"x", false) {
				t.Errorf("QuoteIgnore(%q) = %q matches %q", s, line, s+"x")
			}
		}
	}
}

// A line break in the path must not split the line into several rules
// (#566): "notes\nsrc" gave "/notes" and an unanchored "src".
func TestQuoteIgnoreLineBreak(t *testing.T) {
	for _, s := range []string{"notes\nsrc", "a\r", "x\r\n!y", "\nq", "d/e\n*"} {
		for _, dir := range []bool{false, true} {
			line := QuoteIgnore(s, dir)
			if strings.ContainsAny(line, "\n\r") {
				t.Errorf("QuoteIgnore(%q, %v) = %q has a line break", s, dir, line)
			}
			ig := NewIgnore(nil)
			if err := ig.AddLines("", line); err != nil {
				t.Fatal(err)
			}
			if !ig.Match(s, dir) {
				t.Errorf("QuoteIgnore(%q, %v) = %q does not match", s, dir, line)
			}
			for _, other := range []string{"src", "lib/src", "y", "q", "e", "a"} {
				if ig.Match(other, dir) {
					t.Errorf("QuoteIgnore(%q, %v) = %q also ignores %q", s, dir, line, other)
				}
			}
		}
	}
}

func testFS() fstest.MapFS {
	return fstest.MapFS{
		".gitignore":       {Data: []byte("*.o\n/build/\n!keep.o\n")},
		"a.go":             {},
		"a.o":              {},
		"keep.o":           {},
		"build/x.go":       {},
		"src/b.go":         {},
		"src/c.o":          {},
		"src/.gitignore":   {Data: []byte("gen/\n!c.o\n")},
		"src/gen/d.go":     {},
		"src/deep/e/f.go":  {},
		"docs/readme.md":   {},
		"docs/.gitignore":  {Data: []byte("*.md\n")},
		"other/.gitignore": {Mode: fs.ModeSymlink, Data: []byte("*")},
		"other/g.go":       {},
	}
}

func TestGlob(t *testing.T) {
	got, err := Glob(testFS(), "**/*.go")
	want := []string{"a.go", "build/x.go", "other/g.go", "src/b.go", "src/deep/e/f.go", "src/gen/d.go"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Glob = %q, %v", got, err)
	}
	got, _ = Glob(testFS(), "src/*/")
	if !slices.Equal(got, []string{"src/deep", "src/gen"}) {
		t.Errorf("Glob dirs = %q", got)
	}
	got, _ = Glob(testFS(), "../*")
	if got != nil {
		t.Errorf("Glob ../* = %q", got)
	}
	if _, err := Glob(testFS(), "["); !errors.Is(err, ErrBadPattern) {
		t.Errorf("Glob [: %v", err)
	}
	var walked []string
	err = MustCompile("src/**/*.go", nil).WalkDir(testFS(), "src", func(p string, d fs.DirEntry, err error) error {
		walked = append(walked, p)
		return err
	})
	if err != nil || !slices.Equal(walked, []string{"src/b.go", "src/deep/e/f.go", "src/gen/d.go"}) {
		t.Errorf("WalkDir = %q, %v", walked, err)
	}
}

func TestIgnoreTree(t *testing.T) {
	ig, err := LoadIgnore(testFS(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path    string
		dir     bool
		ignored bool
	}{
		{"a.o", false, true},
		{"keep.o", false, false},
		{"build", true, true},
		{"build/x.go", false, true},
		{"src/c.o", false, false},
		{"src/gen/d.go", false, true},
		{"docs/readme.md", false, true},
		{"other/g.go", false, false}, // the ignore file is a symlink
		{"a.go", false, false},
	}
	for _, c := range cases {
		if got := ig.Match(c.path, c.dir); got != c.ignored {
			t.Errorf("Match(%q) = %v", c.path, got)
		}
	}
	r := ig.Check("build/x.go", false)
	if !r.Ignored || r.ExcludedDir != "build" || r.Rule.Pattern != "/build/" || r.Rule.Source != ".gitignore" || r.Rule.Line != 2 {
		t.Errorf("Check = %+v", r)
	}
	r = ig.Check("src/c.o", false)
	if r.Ignored || !r.Matched || !r.Rule.Negate || r.Rule.Dir != "src" {
		t.Errorf("Check(src/c.o) = %+v", r)
	}
	rules := ig.Rules()
	if len(rules) != 6 || rules[0].Dir != "" {
		t.Errorf("Rules = %+v", rules)
	}
	var walked []string
	err = ig.WalkDir(testFS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			walked = append(walked, p)
		}
		return nil
	})
	want := []string{".gitignore", "a.go", "docs/.gitignore", "keep.o", "other/.gitignore", "other/g.go", "src/.gitignore", "src/b.go", "src/c.o", "src/deep/e/f.go"}
	if err != nil || !slices.Equal(walked, want) {
		t.Errorf("WalkDir = %q, %v", walked, err)
	}
}

func TestIgnoreLimits(t *testing.T) {
	fsys := testFS()
	if _, err := LoadIgnore(fsys, &IgnoreOptions{MaxFileSize: 5}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxFileSize: %v", err)
	}
	if _, err := LoadIgnore(fsys, &IgnoreOptions{MaxRules: 3}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxRules: %v", err)
	}
	if _, err := LoadIgnore(fsys, &IgnoreOptions{MaxFiles: 1}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxFiles: %v", err)
	}
	ig := NewIgnore(&IgnoreOptions{MaxRules: 2})
	if err := ig.AddLines("", "a"); err != nil {
		t.Fatal(err)
	}
	if err := ig.AddFS(fsys); !errors.Is(err, ErrTooLarge) {
		t.Errorf("AddFS: %v", err)
	}
	if len(ig.Rules()) != 1 { // a failed AddFS adds nothing
		t.Errorf("Rules after failed AddFS = %+v", ig.Rules())
	}
	if err := ig.AddFile("../x", "", nil); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("AddFile bad dir: %v", err)
	}
	// WalkDir fails closed: a directory whose ignore file is over a
	// limit is reported and not entered.
	ig = NewIgnore(&IgnoreOptions{MaxFileSize: 15})
	var errs []string
	ig.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			errs = append(errs, p)
			if !errors.Is(err, ErrTooLarge) {
				t.Errorf("WalkDir error %v", err)
			}
		}
		return nil
	})
	if !slices.Equal(errs, []string{"."}) {
		t.Errorf("WalkDir errors at %q", errs)
	}
}

func TestIgnoreSyntax(t *testing.T) {
	ig := NewIgnore(nil)
	data := "\ufeff# comment\n\\#hash\n\\!bang\ntrail  \nesc\\ \r\nsub/x\n[\n"
	if err := ig.AddFile("", "f", []byte(data)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"#hash", "!bang", "trail", "esc ", "sub/x"} {
		if !ig.Match(p, false) {
			t.Errorf("Match(%q) = false", p)
		}
	}
	for _, p := range []string{"# comment", "a/sub/x", "["} {
		if ig.Match(p, false) {
			t.Errorf("Match(%q) = true", p)
		}
	}
	if ig.Match(".", true) || ig.Match("/abs", false) {
		t.Error("invalid paths are never ignored")
	}
}

// FuzzCompileMatch checks that Compile and Expand agree on validity,
// that Match never panics, and that brace matching is the union of the
// expansions (the definition in Expand's documentation).
func FuzzCompileMatch(f *testing.F) {
	for _, s := range []string{"*.go", "src/**/*.{go,s}", "{a,b/**}/c", "[!a-z]?", "x{,y}", "**\\/b", "[[:alpha:]]", "{{a,b},c}*"} {
		f.Add(s, "src/a.go", false)
	}
	f.Fuzz(func(t *testing.T, pattern, name string, icase bool) {
		opt := &Options{IgnoreCase: icase, MaxBraceExpansions: 16, MaxPatternLength: 64}
		p, err := Compile(pattern, opt)
		exp, err2 := Expand(pattern, opt)
		if (err == nil) != (err2 == nil) {
			t.Fatalf("Compile err %v, Expand err %v", err, err2)
		}
		if err != nil {
			return
		}
		got := p.Match(name)
		want := false
		for _, e := range exp {
			o := *opt
			o.NoBraces = true
			q, err := Compile(e, &o)
			if err != nil {
				t.Fatalf("expansion %q: %v", e, err)
			}
			want = want || q.Match(name)
		}
		if got != want {
			t.Fatalf("%q.Match(%q) = %v, expansions %q say %v", pattern, name, got, exp, want)
		}
		if pre, complete := p.LiteralPrefix(); got && !icase && !strings.HasPrefix(name, pre) || complete && got != (name == pre) && !icase {
			t.Fatalf("LiteralPrefix %q %v for match %v of %q", pre, complete, got, name)
		}
		if got {
			for i := 0; i < len(name); i++ {
				if name[i] == '/' && i+1 < len(name) && !p.CouldMatchUnder(name[:i]) {
					t.Fatalf("CouldMatchUnder(%q) = false, but %q matches", name[:i], name)
				}
			}
		}
	})
}

// FuzzPathMatch compares Match with path.Match on the patterns where
// the package documentation says they agree.
func FuzzPathMatch(f *testing.F) {
	for _, s := range []string{"*.go", "a?c", "[a-c]x", "\\*", "[^a]"} {
		f.Add(s, "abc")
	}
	f.Fuzz(func(t *testing.T, pattern, name string) {
		if strings.Contains(pattern, "**") || strings.ContainsAny(pattern, "{}") ||
			strings.Contains(pattern, "[!") || strings.Contains(pattern, "[:") || strings.Contains(pattern, "[]") ||
			strings.Contains(pattern, "-]") || strings.Contains(pattern, "[^]") || strings.Contains(name, "/") ||
			!utf8.ValidString(pattern) { // a byte of its own is one character here, part of a rune to path
			return
		}
		// After a "*", path.Match also tries from the middle of a
		// character, so that "*??" matches a single one of three bytes.
		if strings.Contains(pattern, "*") && (strings.Contains(pattern, "?") || strings.Contains(pattern, "[^")) &&
			strings.IndexFunc(name, func(r rune) bool { return r >= utf8.RuneSelf }) >= 0 {
			return
		}
		want, perr := path.Match(pattern, name)
		got, err := Match(pattern, name)
		if perr != nil || err != nil {
			return
		}
		if got != want && !reversedRange(pattern) {
			t.Fatalf("Match(%q, %q) = %v, path.Match %v", pattern, name, got, want)
		}
	})
}

// reversedRange reports whether pattern may hold a range like "z-a",
// or an escape in a bracket, which path.Match reads differently.
func reversedRange(p string) bool {
	return strings.Contains(p, "[") && (strings.Contains(p, "-") || strings.Contains(p, "\\"))
}

// FuzzIgnore checks that adding rules never fails for short input and
// that Check and Match agree.
func FuzzIgnore(f *testing.F) {
	f.Add("*.o\n!keep.o\n/build/\n", "build/keep.o", false)
	f.Add("a/**/b\n\\#c\n", "a/x/b", true)
	f.Fuzz(func(t *testing.T, data, p string, isDir bool) {
		for _, icase := range []bool{false, true} {
			ig := NewIgnore(&IgnoreOptions{IgnoreCase: icase})
			if err := ig.AddFile("", "f", []byte(data)); err != nil {
				if len(data) <= DefaultMaxIgnoreFileSize && !errors.Is(err, ErrTooLarge) {
					t.Fatal(err)
				}
				return
			}
			r := ig.Check(p, isDir)
			if r.Ignored != ig.Match(p, isDir) {
				t.Fatalf("Check %+v, Match disagrees", r)
			}
			if r.Ignored && !r.Matched || !r.Matched && r.Rule != (Rule{}) {
				t.Fatalf("Check = %+v", r)
			}
			if r.ExcludedDir != "" && (!r.Ignored || !strings.HasPrefix(p, r.ExcludedDir+"/")) {
				t.Fatalf("Check = %+v", r)
			}
		}
	})
}

// TestWorstCase runs patterns that make backtracking matchers take
// exponential time; the automaton takes O(states x name).
func TestWorstCase(t *testing.T) {
	name := strings.Repeat("a", 4000)
	for _, pat := range []string{
		strings.Repeat("*a", 1000) + "b",
		strings.Repeat("**/a", 500) + "b",
		strings.Repeat("{a,*}", 10) + "b",
	} {
		if MustCompile(pat, nil).Match(name) {
			t.Errorf("%.20q... matched", pat)
		}
	}
	slashy := strings.Repeat("a/", 2000)
	if MustCompile(strings.Repeat("**/", 300)+"b", nil).Match(slashy) {
		t.Error("**/ chain matched")
	}
}
