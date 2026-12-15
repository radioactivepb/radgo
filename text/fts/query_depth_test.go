package fts

import (
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// Deeply nested parentheses must not overflow the stack (#259); groups
// beyond maxQueryDepth are ignored with their ")".
func TestParseQueryDeepParens(t *testing.T) {
	n := 4_000_000
	if testutil.RaceEnabled {
		n = 200_000
	}
	q := ParseQuery(strings.Repeat("(", n) + "a")
	if got, want := q.String(), ParseQuery("a").String(); got != want {
		t.Errorf("deep parens: got %q, want %q", got, want)
	}
	deep := strings.Repeat("(", 3000) + "a OR b" + strings.Repeat(")", 3000) + " c"
	if got, want := ParseQuery(deep).String(), ParseQuery("(a OR b) c").String(); got != want {
		t.Errorf("deep balanced group: got %q, want %q", got, want)
	}
	ix := New(nil)
	ix.Add("1", Field{"body", "a c"})
	if hits := ix.Search(ParseQuery(deep), nil); len(hits) != 1 {
		t.Errorf("deep balanced group: %d hits, want 1", len(hits))
	}
}
