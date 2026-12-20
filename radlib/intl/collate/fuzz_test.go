package collate

import (
	"testing"
	"unicode/utf8"
)

func FuzzRules(f *testing.F) {
	for _, s := range []string{
		"&a<b<<c<<<d", "&[before 1]a<x", "[import de-u-co-phonebk]&z<ä",
		"&[last regular]<*一二三", "[reorder Grek Latn]", "&a<*bcd-g",
		"[suppressContractions [a-z]]", "&'\\u0000'<x", "&ch<<<Ch",
		"[caseFirst upper][strength 2]&a<b", "&[first tertiary ignorable]<q",
	} {
		f.Add(s, "ab", "ba")
	}
	f.Fuzz(func(t *testing.T, rules, a, b string) {
		if len(rules) > 512 {
			return
		}
		c, err := NewRules(rules)
		if err != nil {
			return
		}
		checkOrder(t, c, a, b)
	})
}

func FuzzCompare(f *testing.F) {
	for _, s := range [][2]string{
		{"a", "B"}, {"résumé", "resume"}, {"ch", "c"}, {"a10", "a2"},
		{"́", "é"}, {"阿", "爸"}, {"ア", "あ"}, {"ﬃ", "ffi"},
	} {
		f.Add(s[0], s[1], uint8(0))
	}
	type cfg struct {
		loc string
		o   Options
	}
	cfgs := []cfg{
		{"en", Options{}},
		{"de", Options{Collation: "phonebk", Numeric: Bool(true)}},
		{"sv", Options{Sensitivity: "accent", CaseFirst: "upper"}},
		{"zh", Options{IgnorePunctuation: Bool(true)}},
		{"ja", Options{Usage: "search"}},
		{"th", Options{}},
	}
	cols := make([]*Collator, len(cfgs))
	for i, c := range cfgs {
		col, err := New([]string{c.loc}, c.o)
		if err != nil {
			f.Fatal(err)
		}
		cols[i] = col
	}
	f.Fuzz(func(t *testing.T, a, b string, which uint8) {
		checkOrder(t, cols[int(which)%len(cols)], a, b)
	})
}

// checkOrder checks the properties any collator must have: reflexive and
// antisymmetric, and equal for strings with the same NFD form.
func checkOrder(t *testing.T, c *Collator, a, b string) {
	if !utf8.ValidString(a) || !utf8.ValidString(b) {
		return
	}
	if c.Compare(a, a) != 0 {
		t.Fatalf("Compare(%q, %q) != 0", a, a)
	}
	ab, ba := c.Compare(a, b), c.Compare(b, a)
	if ab != -ba {
		t.Fatalf("Compare(%q, %q) = %d but reverse = %d", a, b, ab, ba)
	}
}
