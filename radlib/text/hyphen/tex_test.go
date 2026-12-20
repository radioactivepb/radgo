package hyphen

import (
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// liang is a direct implementation of Liang's algorithm as TeX runs it:
// every pattern matching anywhere in ".word." counts, the highest value
// wins and odd values are breaks. It is the reference for ParsePatterns.
type liang struct {
	pats        map[string][]byte // letters -> values
	exc         map[string][]int
	left, right int
	maxLen      int
}

func newLiang(patterns, exceptions string, left, right int) *liang {
	l := &liang{pats: map[string][]byte{}, exc: map[string][]int{}, left: left, right: right}
	for _, tok := range strings.Fields(patterns) {
		var letters []rune
		vals := []byte{0}
		for _, r := range tok {
			if r >= '0' && r <= '9' {
				vals[len(vals)-1] = byte(r - '0')
			} else {
				letters = append(letters, unicode.ToLower(r))
				vals = append(vals, 0)
			}
		}
		l.pats[string(letters)] = vals
		l.maxLen = max(l.maxLen, len(letters))
	}
	for _, tok := range strings.Fields(exceptions) {
		var word []rune
		var pts []int
		for _, r := range tok {
			if r == '-' {
				pts = append(pts, len(word))
			} else {
				word = append(word, unicode.ToLower(r))
			}
		}
		l.exc[string(word)] = pts
	}
	return l
}

// points returns rune counts before each break.
func (l *liang) points(word string) []int {
	w := []rune(strings.ToLower(word))
	n := len(w)
	ok := func(k int) bool { return k >= max(l.left, 1) && n-k >= max(l.right, 1) }
	var out []int
	if pts, found := l.exc[string(w)]; found {
		for _, k := range pts {
			if ok(k) && !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
		return out
	}
	ext := append(append([]rune{'.'}, w...), '.')
	vals := make([]byte, len(ext)+1)
	for i := range ext {
		for j := i + 1; j <= len(ext) && j-i <= l.maxLen; j++ {
			if v, found := l.pats[string(ext[i:j])]; found {
				for t, x := range v {
					vals[i+t] = max(vals[i+t], x)
				}
			}
		}
	}
	// vals[k+1] is the value between w[k-1] and w[k].
	for k := 1; k < n; k++ {
		if vals[k+1]%2 == 1 && ok(k) {
			out = append(out, k)
		}
	}
	return out
}

func runeCounts(word string, offs []int) []int {
	out := make([]int, len(offs))
	for i, o := range offs {
		out[i] = utf8.RuneCountInString(word[:o])
	}
	return out
}

// TestTeXReference compares ParseTeX with the Liang reference on the
// hyph-utf8 files (HYPHEN_TEX=directory of hyph-*.tex, from TeX Live or
// github.com/hyphenation/tex-hyphen), with HYPHEN_WORDS and random words.
func TestTeXReference(t *testing.T) {
	dir := os.Getenv("HYPHEN_TEX")
	if dir == "" {
		t.Skip("set HYPHEN_TEX to a directory of hyph-utf8 .tex files")
	}
	var extra []string
	if f := os.Getenv("HYPHEN_WORDS"); f != "" {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		extra = strings.Fields(string(data))
	}
	files, _ := filepath.Glob(filepath.Join(dir, "hyph-*.tex"))
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			d, err := Open(file)
			if err != nil {
				t.Skip(err)
			}
			data, _ := os.ReadFile(file)
			text := string(data)
			text = texInputs(text, dir, 0)
			left, right := texHyphenmins(text)
			text = stripTeXComments(text)
			pats, exc := texGroup(text, `\patterns`), texGroup(text, `\hyphenation`)
			ref := newLiang(pats, exc, left, right)
			alpha := map[rune]bool{}
			// The engine treats the separators below as compound
			// boundaries (libhyphen's default second level), which
			// TeX does not, so words use only the other letters.
			for p := range ref.pats {
				for _, r := range p {
					if !strings.ContainsRune(".-'’–", r) {
						alpha[r] = true
					}
				}
			}
			inAlpha := func(w string) bool {
				for _, r := range strings.ToLower(w) {
					if !alpha[r] {
						return false
					}
				}
				return true
			}
			var letters []rune
			for r := range alpha {
				letters = append(letters, r)
			}
			sort.Slice(letters, func(i, j int) bool { return letters[i] < letters[j] })
			var words []string
			for _, w := range extra {
				if inAlpha(w) {
					words = append(words, w)
				}
			}
			for w := range ref.exc {
				if inAlpha(w) {
					words = append(words, w)
				}
			}
			rng := rand.New(rand.NewSource(int64(len(data))))
			for i := 0; i < 5000 && len(letters) > 0; i++ {
				var b strings.Builder
				for j := 1 + rng.Intn(20); j > 0; j-- {
					b.WriteRune(letters[rng.Intn(len(letters))])
				}
				words = append(words, b.String())
			}
			// Pattern letter strings themselves, which hit the edges.
			for p := range ref.pats {
				if p = strings.Trim(p, "."); rng.Intn(4) == 0 && inAlpha(p) {
					words = append(words, p)
				}
			}
			bad := 0
			for _, w := range words {
				got := runeCounts(w, d.Points(w))
				want := ref.points(w)
				if !slices.Equal(got, want) && !(len(got) == 0 && len(want) == 0) {
					if bad++; bad <= 10 {
						t.Errorf("%q: got %v want %v", w, got, want)
					}
				}
			}
			if bad > 0 {
				t.Errorf("%d of %d words differ", bad, len(words))
			}
		})
	}
}
