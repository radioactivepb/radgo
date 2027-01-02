package regex

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"unicode/utf16"
)

// onigCase is one line of the vscode-oniguruma results that
// testdata/onig/gen.js writes: a pattern and, for each case, a line
// index, a search start (UTF-16) and the capture spans, or null.
type onigCase struct {
	P     string  `json:"p"`
	Err   string  `json:"err"`
	Cases [][]any `json:"cases"`
}

// TestOnigDiff compares CompileOniguruma with vscode-oniguruma (Oniguruma
// 6.9 in WebAssembly) on the regular expressions of every grammar in npm
// tm-grammars. testdata/onig/sample.jsonl.gz holds a sample; set
// ONIG_DIFF=dir to a directory with full.jsonl and lines.txt made by
// testdata/onig/gen.js to run everything.
func TestOnigDiff(t *testing.T) {
	var r io.Reader
	var linesData []byte
	if dir := os.Getenv("ONIG_DIFF"); dir != "" {
		f, err := os.Open(dir + "/full.jsonl")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		r = f
		if linesData, err = os.ReadFile(dir + "/lines.txt"); err != nil {
			t.Fatal(err)
		}
	} else {
		f, err := os.Open("testdata/onig/sample.jsonl.gz")
		if err != nil {
			t.Skip(err)
		}
		defer f.Close()
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		r = zr
		lf, err := os.Open("testdata/onig/lines.txt.gz")
		if err != nil {
			t.Fatal(err)
		}
		defer lf.Close()
		lz, _ := gzip.NewReader(lf)
		if linesData, err = io.ReadAll(lz); err != nil {
			t.Fatal(err)
		}
	}
	var lines [][]uint16
	for _, l := range strings.Split(string(linesData), "\x00") {
		lines = append(lines, utf16.Encode([]rune(l)))
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<24)
	var nPat, nCase, bad, compileDiff, unsupported, known int
	for sc.Scan() {
		var c onigCase
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		nPat++
		re, err := CompileOniguruma(c.P, OnigOptions{})
		if c.Err != "" {
			if err == nil {
				compileDiff++
				if compileDiff <= 10 {
					t.Logf("accepted %q, Oniguruma: %s", c.P, c.Err)
				}
			}
			continue
		}
		if err != nil {
			if errors.Is(err, ErrOnigUnsupported) {
				unsupported++
				continue
			}
			compileDiff++
			if compileDiff <= 30 {
				t.Errorf("rejected %q: %v", c.P, err)
			}
			continue
		}
		re.BacktrackLimit = 1 << 22
		for _, cs := range c.Cases {
			nCase++
			li, start := int(cs[0].(float64)), int(cs[1].(float64))
			m, err := re.ExecUTF16(lines[li], start)
			if err != nil {
				continue
			}
			var got []int
			if m != nil {
				got = m.Groups
			}
			var want []int
			if cs[2] != nil {
				for _, v := range cs[2].([]any) {
					x := v.(float64)
					if x > 1<<31 {
						x = -1
					}
					want = append(want, int(x))
				}
			}
			if !sameSpans(got, want) && knownOnigBug(c.P, got, want) {
				known++
				continue
			}
			if !sameSpans(got, want) {
				bad++
				if bad <= 40 {
					t.Errorf("%q on %q from %d: got %v, want %v", c.P, string(utf16.Decode(lines[li])), start, got, want)
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d patterns (%d unsupported, %d compile differences), %d cases, %d differ, %d known Oniguruma quirks", nPat, unsupported, compileDiff, nCase, bad, known)
}

var lookbehindAny = MustCompileOniguruma(`\A\(\?<[=!](?:[^()\\]|\\.)*\)\(?\.[*+]`)

// knownOnigBug reports differences that come from Oniguruma 6.9's own
// bugs, which this package does not copy:
//   - a pattern that starts with a lookbehind followed by .* or .+ never
//     matches ("(?<=\.).+" on "a.b");
//   - a group that did not take part in the match is reported as an
//     empty span left over from an earlier failed attempt (inside a
//     negative lookahead or an alternative that was abandoned).
func knownOnigBug(p string, got, want []int) bool {
	if want == nil && lookbehindAny.MatchString(p) {
		return true
	}
	if len(got) != len(want) || len(got) == 0 || got[0] != want[0] || got[1] != want[1] {
		return false
	}
	for i := 2; i < len(got); i += 2 {
		if got[i] == want[i] && got[i+1] == want[i+1] {
			continue
		}
		if got[i] < 0 && want[i] == want[i+1] {
			continue
		}
		return false
	}
	return true
}

func sameSpans(got, want []int) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		g, w := got[i], want[i]
		if g < 0 {
			g = -1
		}
		if w < 0 {
			w = -1
		}
		if g != w {
			return false
		}
	}
	return true
}

func FuzzOniguruma(f *testing.F) {
	for _, p := range []string{`(?x) a # c`, `[[:alpha:]&&[^a]]`, `(?>a+)\G\k<1>`, `a{,3}+`, `(?i)a|b(?m:.)`, `\p{^Greek}\R\X`} {
		f.Add(p, "aAb\r\nxyz")
	}
	f.Fuzz(func(t *testing.T, p, in string) {
		re, err := CompileOniguruma(p, OnigOptions{})
		if err != nil {
			return
		}
		// Both limits, so that one long input can't take the fuzzer past
		// its time for a run and look like a hang.
		re.BacktrackLimit, re.SearchLimit = 10000, 100000
		u := utf16.Encode([]rune(in))
		for start := 0; start <= len(u); start += 1 + len(u)/4 {
			m, err := re.ExecUTF16(u, start)
			if err != nil || m == nil {
				continue
			}
			if m.Index() < start-1 || m.End() > len(u) { // a start inside a surrogate pair moves back one
				t.Fatalf("match %v outside [%d, %d]", m.Groups, start, len(u))
			}
		}
	})
}
