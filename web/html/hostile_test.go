package html

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Hostile-input tests: each input is sized so that a quadratic algorithm
// takes many seconds while a linear one takes milliseconds, and must
// finish within a generous limit even on a loaded machine.

const hostileLimit = 3 * time.Second

func mustBeFast(t *testing.T, name string, f func()) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		t0 := time.Now()
		f()
		if d := time.Since(t0); d > hostileLimit {
			t.Errorf("took %v (limit %v): not linear", d, hostileLimit)
		}
	})
}

func TestHostileTokenizer(t *testing.T) {
	const n = 200000
	for name, in := range map[string]string{
		"comment dashes":   "<!--" + strings.Repeat("-a", n),
		"comment bang":     "<!--" + strings.Repeat("--!a", n),
		"comment lt":       "<!--" + strings.Repeat("<!-", n),
		"doctype name":     "<!DOCTYPE " + strings.Repeat("a", n*4),
		"doctype public":   "<!DOCTYPE html PUBLIC \"" + strings.Repeat("a", n*4),
		"doctype system":   "<!DOCTYPE html SYSTEM \"" + strings.Repeat("a", n*4),
		"processing instr": "<?" + strings.Repeat("a ", n),
		"rcdata end tag":   "<title></title" + strings.Repeat("a", n*4),
		"script end tag":   "<script></script" + strings.Repeat("a", n*4),
	} {
		mustBeFast(t, name, func() { ParseString(in) })
	}
}

// The comment, DOCTYPE and processing instruction text must not change.
func TestTokenizerAccumulatedText(t *testing.T) {
	z := NewTokenizerString("<!--a-b--c--!d<!-e<!--x--><!DOCTYPE Ab PUBLIC \"p\" 'q'><?t d?e?><!x\x00y>")
	var got []string
	for {
		tok := z.Next()
		if tok.Type == EOFToken {
			break
		}
		got = append(got, fmt.Sprintf("%v %q %q %q %q", tok.Type, tok.Data, tok.PublicID, tok.SystemID, tok.Value))
	}
	want := []string{
		`Comment "a-b--c--!d<!-e<!--x" "" "" ""`,
		`Doctype "ab" "p" "q" ""`,
		`ProcessingInstruction "t" "" "" "d?e"`,
		"Comment \"x\uFFFDy\" \"\" \"\" \"\"",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q\nwant %q", got, want)
	}
}
