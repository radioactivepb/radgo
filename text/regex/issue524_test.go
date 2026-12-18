package regex

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

// Issue #524: a search for an expression that begins with \G tried every
// position to the end of the input, though \G holds only where the
// search starts. TextMate grammars search such rules once per token, so
// a long line cost time quadratic in its length (text/highlight).
func TestIssue524SearchStartOnly(t *testing.T) {
	for _, c := range []struct {
		pat   string
		gOnly bool
	}{
		{`\Ga`, true},
		{`\G(?<=')`, true},
		{`(?<=')\Gb`, true},
		{`(?:\Ga|\Gb)c`, true},
		{`(\G)a`, true},
		{`(?i)\Ga`, true},
		{`(?>\Ga+)`, true},
		{`\b\G\w`, true},
		{`a|\Gb`, false},
		{`(?:\G)?a`, false},
		{`(?<!\G)a`, false},
		{`(?=\G)a`, false},
		{`a\G`, false},
		{`a`, false},
	} {
		re, err := CompileOniguruma(c.pat, OnigOptions{})
		if err != nil {
			t.Fatalf("%q: %v", c.pat, err)
		}
		if re.gOnly != c.gOnly {
			t.Errorf("%q: gOnly = %v, want %v", c.pat, re.gOnly, c.gOnly)
		}
		// The shortcut changes no result: the same search with every
		// position tried gives the same answer from every start.
		slow, _ := CompileOniguruma(c.pat, OnigOptions{})
		slow.gOnly = false
		for _, in := range []string{"", "a", "'a'b", "xab'bca", "aAa b''", "bc ac"} {
			u := utf16.Encode([]rune(in))
			for from := 0; from <= len(u); from++ {
				got, err1 := re.AppendExecUTF16(nil, u, from)
				want, err2 := slow.AppendExecUTF16(nil, u, from)
				if err1 != nil || err2 != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("%q on %q from %d: got %v (%v), want %v (%v)", c.pat, in, from, got, err1, want, err2)
				}
			}
		}
	}

	// A failed search tries one position whatever the length of the
	// input. Failed \G attempts cost no steps, so count the positions
	// tried (the hook sees them before the shortcut stops the loop, so
	// it counts the attempt the shortcut ends too).
	re := MustCompileOniguruma(`\G(?<=')`)
	tried := func(n int) int {
		count := 0
		attemptHook = func(int) { count++ }
		defer func() { attemptHook = nil }()
		in := utf16.Encode([]rune(strings.Repeat("x", n)))
		ok, _, err := re.exec(in, 0, 0, 0, func([]int) {})
		if ok || err != nil {
			t.Fatalf("exec on %d units: matched = %v, err = %v", n, ok, err)
		}
		return count
	}
	if a, b := tried(100), tried(100000); a != b || b > 2 {
		t.Errorf(`\G(?<=') with no match: %d positions tried on 100 units, %d on 100000; want the same, at most 2`, a, b)
	}
}
