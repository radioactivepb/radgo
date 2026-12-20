package locale

import "testing"

// SetKeyword on a copy of a Tag must not change the original (#292).
func TestSetKeywordCopy(t *testing.T) {
	a, err := Parse("en-u-ca-gregory-nu-arab")
	if err != nil {
		t.Fatal(err)
	}
	a.Keywords = append(make([]Keyword, 0, 8), a.Keywords...) // spare capacity
	for _, tc := range []struct{ key, value, want string }{
		{"nu", "latn", "en-u-ca-gregory-nu-latn"},               // replace
		{"co", "phonebk", "en-u-ca-gregory-co-phonebk-nu-arab"}, // add (sorts)
		{"ca", "-", "en-u-nu-arab"},                             // remove
	} {
		b := a
		b.SetKeyword(tc.key, tc.value)
		if got := b.String(); got != tc.want {
			t.Errorf("SetKeyword(%q, %q) = %s, want %s", tc.key, tc.value, got, tc.want)
		}
		if got := a.String(); got != "en-u-ca-gregory-nu-arab" {
			t.Fatalf("SetKeyword(%q, %q) on a copy changed the original to %s", tc.key, tc.value, got)
		}
	}
}
