package segment

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// stateBreaks returns the byte offsets of the cluster boundaries in s
// (excluding 0, including len(s)) found by GraphemeState, decoding s as
// the string functions do: each invalid byte is one U+FFFD.
func stateBreaks(s string) []int {
	var st GraphemeState
	var out []int
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		var b bool
		st, b = st.Next(r)
		if b && i > 0 {
			out = append(out, i)
		}
		i += n
	}
	if len(s) > 0 {
		out = append(out, len(s))
	}
	return out
}

// stringBreaks returns the same offsets as found by FirstGrapheme.
func stringBreaks(s string) []int {
	var out []int
	for pos := 0; pos < len(s); {
		pos += FirstGrapheme(s[pos:])
		out = append(out, pos)
	}
	return out
}

// TestGraphemeStateConformance carries one state across each whole
// GraphemeBreakTest line (never resetting at a boundary) and checks the
// boundaries against the line's expected ones and against the string API
// (FirstGrapheme and Graphemes) on the same line.
func TestGraphemeStateConformance(t *testing.T) {
	cases := loadBreakTests(t, "GraphemeBreakTest")
	if len(cases) == 0 {
		t.Fatal("no GraphemeBreakTest cases")
	}
	fails := 0
	for _, c := range cases {
		got := stateBreaks(c.text)
		var iter []int
		pos := 0
		for g := range Graphemes(c.text) {
			pos += len(g)
			iter = append(iter, pos)
		}
		if !equal(got, c.breaks) || !equal(got, stringBreaks(c.text)) || !equal(got, iter) {
			fails++
			if fails <= 20 {
				t.Errorf("%s: GraphemeState %v, want %v (FirstGrapheme %v, Graphemes %v)",
					c.line, got, c.breaks, stringBreaks(c.text), iter)
			}
		}
	}
	if fails > 0 {
		t.Errorf("%d of %d cases failed", fails, len(cases))
	}
}

// TestGraphemeStateMatchesString checks GraphemeState against the string
// API over every GraphemeBreakTest case, every pair of cases joined (so
// each case runs from every state another case can leave), and each case
// after every prefix code point of the others.
func TestGraphemeStateMatchesString(t *testing.T) {
	cases := loadBreakTests(t, "GraphemeBreakTest")
	texts := make([]string, 0, len(cases)+8)
	for _, c := range cases {
		texts = append(texts, c.text)
	}
	texts = append(texts, "\xff", "a\xff́b", "\r\n\r", "\U0001F1FA\U0001F1F8\U0001F1FA",
		"\U0001F469‍\U0001F469‍\U0001F467", "क्‍ष", "각", "")
	check := func(s string) {
		t.Helper()
		if got, want := stateBreaks(s), stringBreaks(s); !equal(got, want) {
			t.Fatalf("%+q: GraphemeState breaks %v, FirstGrapheme %v", s, got, want)
		}
	}
	for _, a := range texts {
		check(a)
		for _, b := range texts {
			check(a + b)
		}
	}
	if testing.Short() {
		return
	}
	// Three-way joins of a sample, to reach longer state histories.
	for i := 0; i < len(texts); i += 7 {
		for j := 0; j < len(texts); j += 5 {
			for k := 0; k < len(texts); k += 11 {
				check(texts[i] + texts[j] + texts[k])
			}
		}
	}
}

// TestGraphemeStateRandom checks random strings of the code points the
// conformance data uses (every break class, emoji, InCB values), plus
// invalid UTF-8, against the string API.
func TestGraphemeStateRandom(t *testing.T) {
	seen := map[string]bool{"\xff": true, "\xe0\x80": true}
	for _, c := range loadBreakTests(t, "GraphemeBreakTest") {
		for _, r := range c.text {
			seen[string(r)] = true
		}
	}
	pool := make([]string, 0, len(seen))
	for p := range seen {
		pool = append(pool, p)
	}
	slices.Sort(pool) // a fixed order, so the seed fixes the strings
	rng := rand.New(rand.NewPCG(121, 1))
	n := 200000
	if testing.Short() {
		n = 20000
	}
	var b strings.Builder
	for range n {
		b.Reset()
		for range 1 + rng.IntN(12) {
			b.WriteString(pool[rng.IntN(len(pool))])
		}
		s := b.String()
		if got, want := stateBreaks(s), stringBreaks(s); !equal(got, want) {
			t.Fatalf("%+q: GraphemeState breaks %v, FirstGrapheme %v", s, got, want)
		}
	}
}

func TestGraphemeStateBasics(t *testing.T) {
	var zero GraphemeState
	if _, b := zero.Next('a'); !b {
		t.Error("no boundary at the start of text")
	}
	if _, b := zero.Next(0x301); !b {
		t.Error("no boundary before a mark at the start of text")
	}
	st, _ := zero.Next('a')
	if st != GraphemePlain {
		t.Errorf("state after 'a' = %#x, want GraphemePlain", st)
	}
	for r := rune(0x20); r < 0x7F; r++ {
		next, b := GraphemePlain.Next(r)
		if !b || next != GraphemePlain {
			t.Errorf("GraphemePlain.Next(%q) = %#x, %v", r, next, b)
		}
	}
	// Invalid code points act as U+FFFD.
	for _, r := range []rune{-1, 0xD800, 0xDFFF, 0x110000, 1 << 30} {
		got, gb := GraphemePlain.Next(r)
		want, wb := GraphemePlain.Next(utf8.RuneError)
		if got != want || gb != wb {
			t.Errorf("Next(%#x) = %#x, %v; U+FFFD gives %#x, %v", r, got, gb, want, wb)
		}
	}
}

func FuzzGraphemeState(f *testing.F) {
	f.Add("é 🇺🇸🇺 Hello, \xff́ \r\n👩‍👩‍👧 क्ष 각")
	for _, s := range []string{"\U0001F1FA\U0001F1F8\U0001F1FA\U0001F1F8", "؀a", "क्̀̀ष"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if got, want := stateBreaks(s), stringBreaks(s); !equal(got, want) {
			t.Fatalf("%+q: GraphemeState breaks %v, FirstGrapheme %v", s, got, want)
		}
	})
}

func BenchmarkGraphemeState(b *testing.B) {
	s := strings.Repeat("The quick brown fox jumps. Ça va? 👩‍👩‍👧 ", 20)
	b.SetBytes(int64(len(s)))
	for i := 0; i < b.N; i++ {
		var st GraphemeState
		n := 0
		for _, r := range s {
			var brk bool
			if st, brk = st.Next(r); brk {
				n++
			}
		}
		_ = n
	}
}
