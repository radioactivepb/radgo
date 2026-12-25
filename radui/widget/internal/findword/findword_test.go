package findword

import (
	"regexp"
	"slices"
	"testing"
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
