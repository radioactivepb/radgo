package hyphen

import (
	"bufio"
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// raw runs the engine exactly like hnj_hyphen_hyphenate2 and formats the
// result like testdata/horacle.c: hword, hyphens, then index:rep:pos:cut.
func (d *Dict) raw(word []byte) string {
	t := d.top
	res, ok := t.hyphenate(word, t.lhmin, t.rhmin, t.clhmin, t.crhmin)
	if !ok {
		return "ERR"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\t%s\t", res.hword, res.hyphens)
	if res.reps.have() {
		for i := 0; i < len(word); i++ {
			if res.reps.rep[i] != nil {
				fmt.Fprintf(&b, "%d:%s:%d:%d ", i, *res.reps.rep[i], res.reps.pos[i], res.reps.cut[i])
			}
		}
	}
	return b.String()
}

// TestLibhyphenSuite runs libhyphen's own tests (HYPHEN_TESTS=dir with
// the .pat, .word and .hyph files) and compares the hyphenated words.
func TestLibhyphenSuite(t *testing.T) {
	dir := os.Getenv("HYPHEN_TESTS")
	if dir == "" {
		t.Skip("set HYPHEN_TESTS to libhyphen's tests directory")
	}
	pats, _ := filepath.Glob(filepath.Join(dir, "*.pat"))
	if len(pats) == 0 {
		t.Fatal("no .pat files")
	}
	for _, pat := range pats {
		name := strings.TrimSuffix(pat, ".pat")
		words, err1 := os.ReadFile(name + ".word")
		want, err2 := os.ReadFile(name + ".hyph")
		if err1 != nil || err2 != nil {
			continue
		}
		t.Run(filepath.Base(name), func(t *testing.T) {
			data, _ := os.ReadFile(pat)
			d, err := Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			var got strings.Builder
			for _, w := range strings.Split(strings.TrimSuffix(string(words), "\n"), "\n") {
				w = strings.TrimSuffix(w, "\r")
				if w == "" {
					got.WriteString("\n")
					continue
				}
				got.WriteString(strings.SplitN(d.raw([]byte(w)), "\t", 2)[0] + "\n")
			}
			if got.String() != string(want) {
				t.Errorf("got\n%s\nwant\n%s", got.String(), want)
			}
		})
	}
}

// TestOracle compares the engine with libhyphen on real dictionaries:
// HYPHEN_ORACLE=horacle binary (testdata/horacle.c), HYPHEN_DICS=comma
// separated .dic files (or directories of hyph_*.dic). Words come from
// HYPHEN_WORDS (one per line, UTF-8) if set, plus random strings over each
// dictionary's alphabet (HYPHEN_N per dictionary, default 2000).
func TestOracle(t *testing.T) {
	oracle, dics := os.Getenv("HYPHEN_ORACLE"), os.Getenv("HYPHEN_DICS")
	if oracle == "" || dics == "" {
		t.Skip("set HYPHEN_ORACLE and HYPHEN_DICS")
	}
	var files []string
	for _, p := range strings.Split(dics, ",") {
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			m, _ := filepath.Glob(filepath.Join(p, "hyph_*.dic"))
			files = append(files, m...)
		} else {
			files = append(files, p)
		}
	}
	var extra []string
	if f := os.Getenv("HYPHEN_WORDS"); f != "" {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		extra = strings.Fields(string(data))
	}
	n := 2000
	fmt.Sscan(os.Getenv("HYPHEN_N"), &n)
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			d, err := Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			words := oracleWords(d, data, extra, n)
			cmd := exec.Command(oracle, file)
			cmd.Stdin = bytes.NewReader([]byte(strings.Join(words, "\n") + "\n"))
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
			if len(lines) != len(words) {
				t.Fatalf("oracle gave %d lines for %d words", len(lines), len(words))
			}
			bad := 0
			for i, w := range words {
				if got := d.raw([]byte(w)); got != lines[i] {
					if bad++; bad <= 10 {
						t.Errorf("%q:\n got  %q\n want %q", w, got, lines[i])
					}
				}
			}
			if bad > 0 {
				t.Errorf("%d of %d words differ", bad, len(words))
			}
		})
	}
}

// oracleWords returns test words in the dictionary's encoding: extra words
// that encode, pattern letter strings, and random strings over the
// dictionary's alphabet.
func oracleWords(d *Dict, data []byte, extra []string, n int) []string {
	seen := map[string]bool{}
	var words []string
	add := func(w string) {
		if w != "" && !seen[w] && !strings.ContainsAny(w, "\n\r") {
			seen[w] = true
			words = append(words, w)
		}
	}
	for _, w := range extra {
		w = strings.ToLower(w)
		if d.codec != nil {
			b, ok := d.codec.encode([]rune(w))
			if !ok {
				continue
			}
			w = string(b)
		}
		add(w)
	}
	// Alphabet: the units (runes, or bytes for 8-bit) of the patterns.
	units := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	line := 0
	for sc.Scan() {
		line++
		s := sc.Text()
		if line == 1 || strings.HasPrefix(s, "%") || strings.HasPrefix(s, "#") ||
			strings.ContainsAny(s, "/ ") || strings.ToUpper(s) == s && strings.ContainsAny(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			continue
		}
		var lettersOnly strings.Builder
		for _, c := range []byte(s) {
			if c != '.' && (c < '0' || c > '9') {
				lettersOnly.WriteByte(c)
			}
		}
		l := lettersOnly.String()
		if line%7 == 0 {
			add(l)
		}
		if d.top.utf8 {
			for _, r := range l {
				units[string(r)] = true
			}
		} else {
			for i := 0; i < len(l); i++ {
				units[l[i:i+1]] = true
			}
		}
	}
	alpha := make([]string, 0, len(units))
	for u := range units {
		alpha = append(alpha, u)
	}
	sort.Strings(alpha)
	if len(alpha) == 0 {
		return words
	}
	rng := rand.New(rand.NewSource(int64(len(data))))
	for i := 0; i < n; i++ {
		var b strings.Builder
		for j := 1 + rng.Intn(18); j > 0; j-- {
			b.WriteString(alpha[rng.Intn(len(alpha))])
		}
		add(b.String())
	}
	return words
}
