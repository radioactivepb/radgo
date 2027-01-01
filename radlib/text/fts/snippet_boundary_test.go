package fts

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSnippetKeepsChosenHits(t *testing.T) {
	ix := New(nil)
	for _, body := range []string{"alpha middle beta", "alpha middle 東京"} {
		text := body + " continuous"
		spans := ix.Highlight(ParseQuery("alpha beta 東京"), "body", text)
		excerpt, marked := Snippet(text, spans, len(body))
		if !utf8.ValidString(excerpt) || len(marked) != len(spans) || !strings.HasPrefix(excerpt, body) {
			t.Errorf("Snippet %q returned %q %v for %v", text, excerpt, marked, spans)
		}
	}
}
