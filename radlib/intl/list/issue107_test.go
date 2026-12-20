package list

import "testing"

// TestServiceFallbackIssue107: a locale is available to ListFormat only
// when ICU has list patterns for it, as V8 decides (Node 22.23.5, ICU
// 78.3): agq, haw and bo have ICU bundles without listPattern and give
// en-US; jbo and la are CLDR locales ICU does not ship. ff has no
// listPattern itself but stays available through ff-Adlm, so it keeps
// root's patterns as in Node; az-Arab, a CLDR locale ICU lacks, falls to az.
func TestServiceFallbackIssue107(t *testing.T) {
	for _, c := range []struct{ tag, want, loc string }{
		{"agq", "a, b, and c", "en-US"},
		{"agq-CM", "a, b, and c", "en-US"},
		{"haw", "a, b, and c", "en-US"},
		{"bo", "a, b, and c", "en-US"},
		{"ckb", "a, b, and c", "en-US"},
		{"jbo", "a, b, and c", "en-US"},
		{"art-lojban", "a, b, and c", "en-US"},
		{"la", "a, b, and c", "en-US"},
		{"bgn", "a, b, and c", "en-US"},
		{"ff", "a, b, c", "ff"},
		{"ii", "a、bꌋꆀc", "ii"},
		{"az-Arab", "a, b və c", "az-Arab"},
		{"fr", "a, b et c", "fr"},
	} {
		f, err := New(c.tag, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Format([]string{"a", "b", "c"}); got != c.want {
			t.Errorf("%s: Format = %q, want %q", c.tag, got, c.want)
		}
		if got := f.Locale(); got != c.loc {
			t.Errorf("%s: Locale = %q, want %q", c.tag, got, c.loc)
		}
	}
}
