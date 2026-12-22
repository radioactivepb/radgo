package dict

import (
	"bufio"
	"compress/gzip"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The golden files hold, per script, lines of text and the word breaks
// ICU 78 finds in them (Node 22's Intl.Segmenter, word granularity,
// which uses the same word lists and engines). To remake them:
//
//	go test -run TestWriteCorpus -corpus /tmp/sea
//	node testdata/golden.mjs /tmp/sea testdata
var corpusDir = flag.String("corpus", "", "write the golden test corpus to this directory")

// corpus returns the test lines for one engine: runs of its characters
// from the CLDR emoji annotations in radlib/unicode/emoji/annotations
// (Unicode License V3), then synthetic lines of random dictionary words
// with unknown syllables and Thai suffix signs mixed in, and some noise
// (n of them).
func corpus(t *testing.T, e *engine, locale string, n int) []string {
	f, err := os.Open(filepath.Join("..", "..", "emoji", "annotations", "data", locale+".txt.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var lines []string
	// A line is what linebreak passes for a run: it starts with a base
	// character, not a mark.
	add := func(rs []rune) {
		for len(rs) > 0 && e.isMark(rs[0]) {
			rs = rs[1:]
		}
		if s := string(rs); len(rs) >= 2 && !seen[s] {
			seen[s] = true
			lines = append(lines, s)
		}
	}
	sc := bufio.NewScanner(z)
	for sc.Scan() {
		var run []rune
		for _, r := range sc.Text() {
			if e.word.has(r) {
				run = append(run, r)
				continue
			}
			add(run)
			run = run[:0]
		}
		add(run)
	}
	// Only words made of the engine's characters: a few Myanmar words
	// hold punctuation (U+104A...), which is not SA and so never in a
	// run.
	_, all := list(t, e.s)
	var words []string
	for _, w := range all {
		if !strings.ContainsFunc(w, func(r rune) bool { return !e.word.has(r) }) {
			words = append(words, w)
		}
	}
	var alphabet []rune
	for _, w := range words {
		for _, r := range w {
			if !slices.Contains(alphabet, r) {
				alphabet = append(alphabet, r)
			}
		}
	}
	rng := rand.New(rand.NewPCG(uint64(e.s.base), 78))
	for target := len(lines) + n; len(lines) < target; {
		var rs []rune
		if rng.IntN(10) == 0 { // noise, to exercise the resync
			for range 5 + rng.IntN(40) {
				rs = append(rs, alphabet[rng.IntN(len(alphabet))])
			}
			add(rs)
			continue
		}
		for range 1 + rng.IntN(8) {
			switch k := rng.IntN(20); {
			case k < 3: // an unknown syllable
				for range 1 + rng.IntN(4) {
					rs = append(rs, alphabet[rng.IntN(len(alphabet))])
				}
			case k == 3 && e.thai:
				rs = append(rs, []rune{thaiPaiyannoi, thaiMaiyamok}[rng.IntN(2)])
			default:
				rs = append(rs, []rune(words[rng.IntN(len(words))])...)
			}
		}
		add(rs)
	}
	return lines
}

var corpusLocales = [numberOfEngines]string{"th", "lo", "km", "my"}

func TestWriteCorpus(t *testing.T) {
	if *corpusDir == "" {
		t.Skip("no -corpus")
	}
	for i, e := range engines {
		lines := corpus(t, e, corpusLocales[i], 2000)
		path := filepath.Join(*corpusDir, e.s.code+".txt")
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d lines", path, len(lines))
	}
}

// golden reads testdata/golden-<code>.txt.gz: lines of text, a tab, and
// the break indexes (in runes) separated by spaces.
func golden(t *testing.T, code string) (texts []string, breaks [][]int) {
	f, err := os.Open(filepath.Join("testdata", "golden-"+code+".txt.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(z)
	for sc.Scan() {
		text, bs, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			t.Fatalf("bad golden line %q", sc.Text())
		}
		var b []int
		for _, f := range strings.Fields(bs) {
			n, err := strconv.Atoi(f)
			if err != nil {
				t.Fatal(err)
			}
			b = append(b, n)
		}
		texts = append(texts, text)
		breaks = append(breaks, b)
	}
	return texts, breaks
}

// knownDiffs reads testdata/known-diffs.txt: lines "<code>\t<text>\t<reason>"
// for golden lines where this port and ICU differ on purpose.
func knownDiffs(t *testing.T) map[string]string {
	b, err := os.ReadFile(filepath.Join("testdata", "known-diffs.txt"))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		parts := strings.SplitN(l, "\t", 3)
		if len(parts) != 3 {
			t.Fatalf("bad known-diffs line %q", l)
		}
		m[parts[0]+"\t"+parts[1]] = parts[2]
	}
	return m
}

func show(rs []rune, b []int) string {
	var s strings.Builder
	last := 0
	for _, i := range b {
		if i > last && i <= len(rs) {
			s.WriteString(string(rs[last:i]) + "|")
			last = i
		}
	}
	s.WriteString(string(rs[last:]))
	return s.String()
}

// TestGolden compares WordBreaks with ICU 78 on the golden corpus.
func TestGolden(t *testing.T) {
	known := knownDiffs(t)
	for _, e := range engines {
		texts, want := golden(t, e.s.code)
		if len(texts) < 1000 {
			t.Errorf("%s: only %d golden lines", e.s.code, len(texts))
		}
		diffs := 0
		for i, text := range texts {
			rs := []rune(text)
			got := Default().WordBreaks(nil, rs)
			if slices.Equal(got, want[i]) {
				if _, ok := known[e.s.code+"\t"+text]; ok {
					t.Errorf("%s: %q is listed in known-diffs.txt but now matches ICU", e.s.code, text)
				}
				continue
			}
			if _, ok := known[e.s.code+"\t"+text]; ok {
				continue
			}
			diffs++
			if diffs <= 10 {
				t.Errorf("%s line %d:\n got  %s\n want %s", e.s.code, i+1, show(rs, got), show(rs, want[i]))
			}
		}
		if diffs > 0 {
			t.Errorf("%s: %d of %d lines differ from ICU", e.s.code, diffs, len(texts))
		}
	}
	_ = fmt.Sprint
}
