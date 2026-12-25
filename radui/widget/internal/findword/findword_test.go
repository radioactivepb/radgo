package findword

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAll(t *testing.T) {
	for _, c := range []struct {
		query, line string
		want        []string
	}{
		{"été", "été, l'été étés", []string{"été", "été"}},
		{"привет", "(привет) приветы", []string{"привет"}},
		{"שלום", "a שלום b", []string{"שלום"}},
		{"caf", "café caf", []string{"caf"}},
		{"cafe", "cafe\u0301 cafe", []string{"cafe"}},
		{"foo", "foo_bar foo é", []string{"foo"}},
		// Scripts written without spaces do not hide a word.
		{"Go", "用Go写 Gopher é", []string{"Go"}},
		{"中", "中文 中", []string{"中", "中"}},
		// A refused match does not hide one that overlaps it.
		{"é é", "xé é é", []string{"é é"}},
		{"cat|category", "é category cat", []string{"category", "cat"}},
		{`\w+`, "été and so", []string{"and", "so"}},
		{`^on`, "onée on", nil},
		// The part of a match that ends a word, as in an ASCII line.
		{`foo.*bar`, "foo bar été barn", []string{"foo bar"}},
		{`.*a`, "la table était", []string{"la"}},
		{`\S+`, "né en l'an\xff 1", []string{"né", "en", "l'an", "1"}},
		{`.\bé`, "a,é", []string{",é"}},
		{`a\b.é\b`, "a,é b", []string{"a,é"}},
		{`x|é$`, "é x é", []string{"x", "é"}},
		{`x|\)$`, "é x)", []string{"x"}},
		{"k", "\u212a é K", []string{"\u212a", "K"}},
		{`é\S*`, "éa éb", []string{"éa", "éb"}},
	} {
		re := regexp.MustCompile(Pattern("(?i)", c.query))
		var got []string
		for _, m := range All(re, []byte(c.line), -1) {
			got = append(got, c.line[m[0]:m[1]])
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q in %q: %q, want %q", c.query, c.line, got, c.want)
		}
		if len(c.want) > 0 && !Match(re, []byte(c.line)) {
			t.Errorf("Match(%q, %q) = false", c.query, c.line)
		}
	}
}

// The groups keep their numbers, so replacements expand as before.
func TestAllSubmatchExpand(t *testing.T) {
	re := regexp.MustCompile(Pattern("", `(é)(t+)`))
	line := []byte("ét étté")
	m := AllSubmatch(re, line)
	if len(m) != 1 {
		t.Fatalf("matches %v", m)
	}
	if got := string(re.Expand(nil, []byte("$2$1"), line, m[0])); got != "té" {
		t.Errorf("expanded %q", got)
	}
}

// A regexp that Pattern did not make runs as regexp runs it.
func TestUnmarked(t *testing.T) {
	re := regexp.MustCompile(`\bt`)
	if got := All(re, []byte("ét"), -1); len(got) != 1 {
		t.Errorf("matches %v", got)
	}
}

// A letter that is not ASCII changes nothing but the offsets: the same
// matches and groups as with an ASCII letter the queries do not name.
func TestSameAsASCII(t *testing.T) {
	queries := []string{
		`.*a`, `a.*?b`, `a|ab`, `(a|ab)(b.|ba)`, `[^ ]+`, `(a+)|(b+)`, `^.a`, `a.$`, `(a )*b`, `\bb.*a\b`,
		`a{2,3}`, `(?:.b)+`, `a*`, `\Aa|b\z`, `[^a]b`, `(?s:.)a`, `[[:space:]]b`, `a\Bb`,
	}
	const letters = "ab Q-"
	for _, q := range queries {
		re := regexp.MustCompile(Pattern("(?i)", q))
		for i := range 5 * 5 * 5 * 5 * 5 * 5 {
			var sb strings.Builder
			for range 6 {
				sb.WriteByte(letters[i%5])
				i /= 5
			}
			plain := "Q" + sb.String()
			line := strings.ReplaceAll(plain, "Q", "é")
			var want, got string
			for _, m := range re.FindAllStringSubmatchIndex(plain, -1) {
				if m[0] == m[1] {
					continue
				}
				for i, v := range m {
					if v >= 0 {
						m[i] = v + strings.Count(plain[:v], "Q")
					}
				}
				want += fmt.Sprint(m)
			}
			for _, m := range AllSubmatch(re, []byte(line)) {
				got += fmt.Sprint(m)
			}
			if got != want {
				t.Fatalf("%q in %q: %s, want %s", q, line, got, want)
			}
		}
	}
}

// A long line where every word starts a match that is refused took time
// in the square of its length: minutes for this one.
func TestLongLine(t *testing.T) {
	line := []byte("é " + strings.Repeat("wordy foobar ", 8000))
	re := regexp.MustCompile(Pattern("(?i)", `.*foo`))
	start := time.Now()
	if got := All(re, line, -1); len(got) != 0 {
		t.Errorf("matches %v", got)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %v", d)
	}
}
