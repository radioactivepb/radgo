package fts

import "testing"

func TestMinusUnicodeSpace(t *testing.T) {
	for _, space := range []string{"\u00a0", "\u2003", "\u3000"} {
		got := ParseQuery("-" + space + "editor").String()
		if want := ParseQuery("- editor").String(); got != want {
			t.Errorf("space %q: got %s, want %s", space, got, want)
		}
	}
	if ParseQuery("-東京").String() == ParseQuery("- 東京").String() {
		t.Fatal("non-ASCII exclusion lost")
	}
}
func TestPrefixLastCompletedToken(t *testing.T) {
	for _, s := range []string{"code OR", "code AND", "code NOT", "code |", "(code)", "code (", "-(type code)", "name:code)"} {
		q := ParseQuery(s)
		if got := q.PrefixLast(s).String(); got != q.String() {
			t.Errorf("%s: got %s, want %s", s, got, q)
		}
	}
	for _, s := range []string{"(code", "code OR code", "name:code", "東京"} {
		q := ParseQuery(s)
		if q.PrefixLast(s).String() == q.String() {
			t.Errorf("missing prefix: %s", s)
		}
	}
}
