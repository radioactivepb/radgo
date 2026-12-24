package lsp

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// shown is a snippet as text: its text, then each stop with the text and
// place of each range, and its choices.
func shown(s Snippet) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q", s.Text)
	for _, st := range s.Stops {
		fmt.Fprintf(&b, " %d", st.Number)
		for _, r := range st.Ranges {
			fmt.Fprintf(&b, "[%d:%s]", r.Start, s.Text[r.Start:r.End])
		}
		if st.Choices != nil {
			fmt.Fprintf(&b, "%q", st.Choices)
		}
	}
	return b.String()
}

func testVars(name string) (string, bool) {
	switch name {
	case "TM_FILENAME":
		return "a.go", true
	case "EMPTY":
		return "", true
	}
	return "", false
}

func TestParseSnippet(t *testing.T) {
	for in, want := range map[string]string{
		"":                                       `"" 0[0:]`,
		"plain":                                  `"plain" 0[5:]`,
		"f($1, ${2})$0;":                         `"f(, );" 1[2:] 2[4:] 0[5:]`,
		"$2 $1":                                  `" " 1[1:] 2[0:] 0[1:]`,
		"$10$9":                                  `"" 9[0:] 10[0:] 0[0:]`,
		"Move(${1:dx int})":                      `"Move(dx int)" 1[5:dx int] 0[12:]`,
		"${1:a ${2:b}} c":                        `"a b c" 1[0:a b] 2[2:b] 0[5:]`,
		"${1:foo} = $1;":                         `"foo = foo;" 1[0:foo][6:foo] 0[10:]`,
		"$1 := ${1:n}":                           `"n := n" 1[0:n][5:n] 0[6:]`,
		"${1:a} ${1:b}":                          `"a b" 1[0:a][2:b] 0[3:]`,
		"${1:é ${2:x}}+$1":                       `"é x+é x" 1[0:é x][5:é x] 2[3:x][8:x] 0[9:]`,
		"${1|one,two|} $1":                       `"one one" 1[0:one][4:one]["one" "two"] 0[7:]`,
		`${1|a\,b,c\|d,\\|}`:                     `"a,b" 1[0:a,b]["a,b" "c|d" "\\"] 0[3:]`,
		`\$1 \} \\ \n a\`:                        `"$1 } \\ \\n a\\" 0[12:]`,
		`${1:a\}b}`:                              `"a}b" 1[0:a}b] 0[3:]`,
		"a } b":                                  `"a } b" 0[5:]`,
		"$TM_FILENAME:$EMPTY.":                   `"a.go:." 0[6:]`,
		"${TM_FILENAME:x}":                       `"a.go" 0[4:]`,
		"${EMPTY:x} ${NONE:y}":                   `"x y" 0[3:]`,
		"${EMPTY:${1:z}}":                        `"z" 1[0:z] 0[1:]`,
		"$NONE $3 ${NONE} $OTHER":                `"NONE  NONE OTHER" 3[5:] 4[0:NONE][6:NONE] 5[11:OTHER] 0[16:]`,
		"${TM_FILENAME/(.*)\\..+$/$1/}|":         `"a.go|" 0[5:]`,
		"${TM_FILENAME/a\\/b/${1:/upcase}x/gi}|": `"a.go|" 0[5:]`,
		"${1/.*/${0:/upcase}/}x":                 `"x" 1[0:] 0[1:]`,
		// Cycles end.
		"${1:$1}":           `"" 1[0:] 0[0:]`,
		"${1:a$2} ${2:b$1}": `"ab ba" 1[0:ab][4:a] 2[1:b][3:ba] 0[5:]`,
		// Not snippet syntax: taken as it is.
		"$":              `"$" 0[1:]`,
		"a$ $- ${} ${-}": `"a$ $- ${} ${-}" 0[14:]`,
		"${1":            `"${1" 0[3:]`,
		"${1x}":          `"${1x}" 0[5:]`,
		"${1:ab":         `"${1:ab" 0[6:]`,
		"${1:ab $2":      `"${1:ab " 2[7:] 0[7:]`,
		"${a:${b:":       `"${a:${b:" 0[8:]`,
		"${1|a,b":        `"${1|a,b" 0[7:]`,
		"${1|a|b}":       `"${1|a|b}" 0[8:]`,
		"${name|a|}":     `"${name|a|}" 0[10:]`,
		"${x/a/b}":       `"${x/a/b}" 0[8:]`,
		"${x/a/b/!}":     `"${x/a/b/!}" 0[10:]`,
		"$1234567890":    `"$1234567890" 0[11:]`,
	} {
		s, err := ParseSnippet(in, testVars)
		if got := shown(s); err != nil || got != want {
			t.Errorf("%q: %s %v, want %s", in, got, err, want)
		}
		checkSnippet(t, in, s)
	}
	s, err := ParseSnippet("$HOME ${X:d}", nil)
	if got := shown(s); err != nil || got != `" d" 0[2:]` {
		t.Errorf("nil vars: %s %v", got, err)
	}
}

// Snippets that would use too much are refused, quickly.
func TestParseSnippetLimits(t *testing.T) {
	var bomb, silent strings.Builder
	bomb.WriteString("${30:xxxxxxxxxxxxxxxx}")
	silent.WriteString("${40:}")
	for i := 29; i > 0; i-- {
		fmt.Fprintf(&bomb, "${%d:$%d$%d}", i, i+1, i+1)
	}
	for i := 39; i > 0; i-- {
		fmt.Fprintf(&silent, "${%d:$%d$%d}", i, i+1, i+1)
	}
	for name, in := range map[string]string{
		"long":   strings.Repeat("a", maxSnippetSource+1),
		"deep":   strings.Repeat("${1:", maxSnippetDepth+2),
		"deep2":  strings.Repeat("${a:", maxSnippetDepth+2) + strings.Repeat("}", maxSnippetDepth+2),
		"stops":  strings.Repeat("$1", maxSnippetRanges+1),
		"text":   "${1:" + strings.Repeat("a", 30000) + "}" + strings.Repeat("$1", 100),
		"bomb":   bomb.String(),
		"silent": silent.String(),
		"values": strings.Repeat("$BIG", 100),
	} {
		_, err := ParseSnippet(in, func(string) (string, bool) { return strings.Repeat("v", 20000), true })
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Openings that are never closed cost no more than their length.
	for _, open := range []string{"${1|", "${a/", "${1|a,", "${a/x/${", "${1:x}${", "\\"} {
		s, err := ParseSnippet(strings.Repeat(open, maxSnippetSource/len(open)), nil)
		if err != nil && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%q: %v", open, err)
		}
		checkSnippet(t, open, s)
	}
}

// checkSnippet checks what every parsed snippet holds to.
func checkSnippet(t *testing.T, in string, s Snippet) {
	t.Helper()
	if s.Stops == nil {
		return // an error
	}
	if len(s.Text) > maxSnippetText || s.Stops[len(s.Stops)-1].Number != 0 {
		t.Errorf("%.80q: %d bytes, stops %d", in, len(s.Text), len(s.Stops))
	}
	for i, st := range s.Stops {
		if len(st.Ranges) == 0 || i > 0 && st.Number != 0 && st.Number <= s.Stops[i-1].Number {
			t.Errorf("%.80q: stop %+v", in, st)
		}
		for _, r := range st.Ranges {
			if r.Start < 0 || r.End < r.Start || r.End > len(s.Text) ||
				utf8.ValidString(in) && !utf8.ValidString(s.Text[r.Start:r.End]) {
				t.Errorf("%.80q: range %v of %q", in, r, s.Text)
			}
		}
	}
}

func FuzzParseSnippet(f *testing.F) {
	for _, s := range []string{"f(${1:a ${2:b}}, $1)$0", "${1|a,b\\,|}", "${TM_FILENAME/(.*)/${1:/upcase}/g}", "${x:${1:$x}}", "$$\\}${", "é${1:😀}$UNKNOWN"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		s, err := ParseSnippet(in, testVars)
		if err != nil {
			if !errors.Is(err, ErrTooLarge) {
				t.Errorf("%q: %v", in, err)
			}
			return
		}
		checkSnippet(t, in, s)
		// An item's text never fails either.
		(&CompletionItem{InsertText: in, InsertTextFormat: 2}).Text()
	})
}
