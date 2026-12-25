package vt

import "testing"

func TestLinkURICharacters(t *testing.T) {
	for uri, want := range map[string]bool{
		"https://example.com/a?b=c#d":       true,
		"https://example.com/%E2%80%AE":     true,
		"file://host/home/me/\u00fcber.txt": true,
		"https://example.com/\u65e5\u672c":  true,
		"https://example.com/a b":           false,
		"https://example.com/a\u007fb":      false,
		"https://example.com/a\u009bb":      false,
		"https://example.com/a\u202eb":      false,
		"https://example.com/a\u2066b":      false,
		"https://example.com/a\u200fb":      false,
		"https://example.com/a\u2028b":      false,
		"https://example.com/a\xffb":        false,
	} {
		s := NewScreen(20, 4, nil)
		feed(s, "\x1b]8;;"+uri+"\x1b\\x")
		if got := s.LinkURI(s.Cell(0, 0).Link); (got == uri) != want || !want && got != "" {
			t.Errorf("%+q: link %+q, want accepted: %v", uri, got, want)
		}
	}
}
