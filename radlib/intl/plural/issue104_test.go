package plural

import (
	"strings"
	"testing"
)

// TestUnknownLocaleIssue104: a locale with no CLDR plural rules uses en's
// rules, as Intl.PluralRules does (Node 22.23.5, ICU 78.3: zz, und and
// agq resolve to en-US). Availability goes by cardinal rules: haw has
// cardinal rules and no ordinal ones, so its ordinals are root's, and jbo's
// own rules are "other" only.
func TestUnknownLocaleIssue104(t *testing.T) {
	cardN := []string{"0", "1", "2", "3", "5", "11", "21", "1.5"}
	ordN := []string{"1", "2", "3", "4", "11", "22"}
	sel := func(r *Rules, ns []string) string {
		var s []string
		for _, n := range ns {
			s = append(s, r.SelectString(n).String())
		}
		return strings.Join(s, ",")
	}
	const enCard = "other,one,other,other,other,other,other,other"
	const enOrd = "one,two,few,other,other,two"
	const allOther = "other,other,other,other,other,other,other,other"
	const allOtherOrd = "other,other,other,other,other,other"
	for _, c := range []struct{ tag, card, ord string }{
		{"zz", enCard, enOrd},
		{"zz-QQ", enCard, enOrd},
		{"zz-Latn", enCard, enOrd},
		{"und", enCard, enOrd},
		{"und-FR", enCard, enOrd},
		{"agq", enCard, enOrd},
		{"haw", enCard, allOtherOrd},
		{"jbo", allOther, allOtherOrd},
		{"art-lojban", allOther, allOtherOrd},
		{"en-GB", enCard, enOrd},
	} {
		if got := sel(Cardinal(c.tag), cardN); got != c.card {
			t.Errorf("Cardinal(%q) = %s, want %s", c.tag, got, c.card)
		}
		if got := sel(Ordinal(c.tag), ordN); got != c.ord {
			t.Errorf("Ordinal(%q) = %s, want %s", c.tag, got, c.ord)
		}
	}
	// en: one+other is other; few+one (an en ordinal pair) is not a
	// cardinal range in en and gives Other as in ICU.
	for _, tag := range []string{"zz", "agq", "und"} {
		if got := Range(tag, One, Other); got != Other {
			t.Errorf("Range(%q, one, other) = %v, want other", tag, got)
		}
	}
	// fr's one+one is one; a tag without rules must not pick it up.
	if got := Range("fr", One, One); got != One {
		t.Errorf("Range(fr, one, one) = %v, want one", got)
	}
}
