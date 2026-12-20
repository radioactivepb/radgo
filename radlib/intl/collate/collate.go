// Package collate compares strings in language-sensitive order, as
// ECMA-402 Intl.Collator does: the Unicode Collation Algorithm with the
// CLDR root collation and CLDR/ICU locale tailorings.
//
// It is a port of ICU's collation (ICU 78.3, CLDR 48.2): the root table
// comes from CLDR's FractionalUCA.txt, tailorings are built at run time
// from the LDML rules in ICU's coll/*.txt (ported CollationBuilder,
// CollationRuleParser and CollationWeights), and comparison follows
// CollationCompare. Options and locale resolution follow V8. Input is
// always normalized to NFD first (Intl.Collator always sets
// normalization on), so ICU's canonical closure is not needed.
//
// Output was checked against the CLDR CollationTest files and against
// Node 22's Intl.Collator.
//
// # Quick start
//
//	c, _ := collate.New([]string{"sv"}, collate.Options{})
//	words := []string{"zebra", "ärlig", "apa"}
//	sort.Slice(words, func(i, j int) bool { return c.Compare(words[i], words[j]) < 0 })
//	// words is now [apa zebra ärlig]: Swedish sorts ä after z.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package collate

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/intl/locale"
)

// Options are the Intl.Collator options. Empty strings and nil pointers
// mean "not given".
type Options struct {
	Usage             string // "sort" (default) or "search"
	Sensitivity       string // "base", "accent", "case" or "variant"
	IgnorePunctuation *bool
	Numeric           *bool
	CaseFirst         string // "upper", "lower" or "false"
	Collation         string // a -u-co- type such as "phonebk"
}

// Bool returns a pointer to b, for Options.
func Bool(b bool) *bool { return &b }

// Resolved holds the options a Collator ended up with, as
// Intl.Collator.prototype.resolvedOptions reports them.
type Resolved struct {
	Locale            string
	Usage             string
	Sensitivity       string
	IgnorePunctuation bool
	Collation         string
	Numeric           bool
	CaseFirst         string
}

// ErrOption reports an invalid option value.
var ErrOption = errors.New("collate: invalid option")

// Collator compares strings. It is safe for concurrent use.
type Collator struct {
	t *table
	s settings
	r Resolved
}

// DefaultLocale is used when no requested locale is available, as
// Node's default locale "en-US".
const DefaultLocale = "en-US"

// available lists the locales of Node 22's Intl.Collator (ICU's
// collation locales, with V8's additions).
var available = func() map[string]bool {
	m := map[string]bool{}
	for _, l := range strings.Fields(`af am ar ar-SA as az be bg blo bn bo br bs bs-Cyrl ca ceb
		chr cs cy da de de-AT dsb dz ee el en en-US eo es et fa fa-AF ff ff-Adlm fi fil fo fr
		fr-CA fy ga gl gu ha haw he he-IL hi hr hsb hu hy id id-ID ig is it ja ka kk kk-Arab
		kl km kn ko kok ku ky lb lij lkt ln lo lt lv mk ml mn mr ms mt my nb nb-NO ne nl nn no
		nso om or pa pa-Guru pa-IN pl ps pt ro ru sa se si sk sl smn sq sr sr-BA sr-Cyrl
		sr-Cyrl-BA sr-Cyrl-ME sr-Latn sr-Latn-BA sr-Latn-RS sr-ME sr-RS st sv sw ta te th tk
		tn to tr ug uk ur uz vi wae wo xh yi yo zh zh-CN zh-HK zh-Hans zh-Hans-CN zh-Hans-SG
		zh-Hant zh-Hant-HK zh-Hant-MO zh-Hant-TW zh-MO zh-SG zh-TW zu`) {
		m[l] = true
	}
	return m
}()

// Available reports whether Intl.Collator has data for a canonical
// BCP 47 base name.
func Available(baseName string) bool { return available[baseName] }

func optErr(name, v string) error { return fmt.Errorf("%w: %s %q", ErrOption, name, v) }

// isTypeList reports whether s is a (3*8alphanum) *("-" (3*8alphanum)).
func isTypeList(s string) bool {
	for _, p := range strings.Split(s, "-") {
		if len(p) < 3 || len(p) > 8 {
			return false
		}
		for i := 0; i < len(p); i++ {
			c := p[i]
			if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9') {
				return false
			}
		}
	}
	return true
}

// validCollation is V8's IsValidCollation: a type the locale has, other
// than standard and search.
func validCollation(base, co string) bool {
	if co == "standard" || co == "search" || co == "" {
		return false
	}
	return collationTypes(icuID(base))[legacyType(co)]
}

// New returns a Collator for a BCP 47 language tag (or a priority list
// of them; the first available one wins, as with Intl.Collator's
// "lookup" matcher).
func New(tags []string, o Options) (*Collator, error) {
	usage := o.Usage
	switch usage {
	case "":
		usage = "sort"
	case "sort", "search":
	default:
		return nil, optErr("usage", o.Usage)
	}
	if o.Collation != "" && !isTypeList(o.Collation) {
		return nil, optErr("collation", o.Collation)
	}
	co := strings.ToLower(o.Collation)
	switch o.CaseFirst {
	case "", "upper", "lower", "false":
	default:
		return nil, optErr("caseFirst", o.CaseFirst)
	}
	switch o.Sensitivity {
	case "", "base", "accent", "case", "variant":
	default:
		return nil, optErr("sensitivity", o.Sensitivity)
	}

	// ResolveLocale (V8's LookupMatcher).
	var requested []locale.Tag
	for _, s := range tags {
		t, err := locale.Parse(s)
		if err != nil {
			return nil, err
		}
		requested = append(requested, t.Canonical())
	}
	var t locale.Tag
	found := false
	for _, rt := range requested {
		if l := locale.Lookup([]string{rt.BaseName()}, Available); l != "" {
			t, _ = locale.Parse(l)
			t.Attributes, t.Keywords = rt.Attributes, rt.Keywords
			found = true
			break
		}
	}
	if !found {
		t, _ = locale.Parse(DefaultLocale)
	}
	base := t.BaseName()
	ext := map[string]string{}
	rt := locale.Tag{Language: t.Language, Script: t.Script, Region: t.Region, Variants: t.Variants}
	for _, k := range t.Keywords {
		v := k.Value
		valid := false
		switch k.Key {
		case "co":
			valid = validCollation(base, v)
		case "kn":
			if v == "" || v == "yes" {
				v = "true"
			}
			valid = v == "true" || v == "false"
		case "kf":
			valid = v == "upper" || v == "lower" || v == "false"
		}
		if valid {
			ext[k.Key] = v
			if v == "true" {
				v = ""
			}
			rt.SetKeyword(k.Key, v)
		}
	}
	rLocale := rt.String()

	// The ICU locale: r's keywords, then the collation option.
	icuCo := ext["co"]
	if co != "" && icuCo != "" && icuCo != co {
		icuCo = ""
	}
	if usage == "search" {
		icuCo = "search"
	} else if co != "" && validCollation(base, co) {
		icuCo = co
	}
	typ := ""
	if icuCo != "" {
		typ = legacyType(icuCo)
	}
	l := loadTailoring(icuID(base), typ)
	tl, err := buildTailoring(l)
	if err != nil {
		return nil, err
	}
	c := &Collator{t: tl.t, s: tl.set}
	s := &c.s

	if o.Numeric != nil {
		s.numeric = *o.Numeric
	} else if v, ok := ext["kn"]; ok {
		s.numeric = v == "true"
	}
	cf := o.CaseFirst
	if cf == "" {
		cf = ext["kf"]
	}
	switch cf {
	case "upper":
		s.caseFirst = CaseFirstUpper
	case "lower":
		s.caseFirst = CaseFirstLower
	case "false":
		s.caseFirst = CaseFirstOff
	}
	sens := o.Sensitivity
	if sens == "" && usage == "sort" {
		sens = "variant"
	}
	switch sens {
	case "base":
		s.strength = Primary
	case "accent":
		s.strength = Secondary
	case "case":
		s.strength = Primary
		s.caseLevel = true
	case "variant":
		s.strength = Tertiary
	}
	if o.IgnorePunctuation != nil {
		s.shifted = *o.IgnorePunctuation
	}

	// resolvedOptions.
	r := &c.r
	r.Usage = "sort"
	switch s.strength {
	case Primary:
		r.Sensitivity = "base"
		if s.caseLevel {
			r.Sensitivity = "case"
		}
	case Secondary:
		r.Sensitivity = "accent"
	default:
		r.Sensitivity = "variant"
	}
	r.IgnorePunctuation = s.shifted
	r.Numeric = s.numeric
	r.CaseFirst = [...]string{"false", "lower", "upper"}[s.caseFirst]
	r.Collation = "default"
	validCo := bcp47Type(l.validTyp)
	if validCo == "search" {
		r.Usage = "search"
	} else if validCo != "" && validCo != "standard" {
		r.Collation = validCo
	}
	// V8 reports the ICU valid locale when it equals the locale it
	// asked ICU for, and r.[[locale]] otherwise.
	icuBase := icuID(base)
	if l.valid == icuBase && validCo == icuCo && ext["kn"] == "" && ext["kf"] == "" {
		vt := locale.Tag{Language: rt.Language, Script: rt.Script, Region: rt.Region, Variants: rt.Variants}
		if validCo != "" && validCo != "search" {
			vt.SetKeyword("co", validCo)
		}
		r.Locale = vt.String()
	} else {
		r.Locale = rLocale
	}
	return c, nil
}

// NewRules returns a Collator for LDML collation rules
// (https://www.unicode.org/reports/tr35/tr35-collation.html#Rules), on
// top of the CLDR root collation. Settings in the rules ([strength 2],
// [alternate shifted], [caseFirst upper], [numericOrdering on], ...)
// apply; [import] can name any locale's collation, such as
// "[import de-u-co-phonebk]".
func NewRules(rules string) (*Collator, error) {
	tl, err := buildRules(rules)
	if err != nil {
		return nil, err
	}
	c := &Collator{t: tl.t, s: tl.set}
	c.r = Resolved{Locale: "und", Usage: "sort", Collation: "default"}
	switch c.s.strength {
	case Primary:
		c.r.Sensitivity = "base"
		if c.s.caseLevel {
			c.r.Sensitivity = "case"
		}
	case Secondary:
		c.r.Sensitivity = "accent"
	default:
		c.r.Sensitivity = "variant"
	}
	c.r.IgnorePunctuation = c.s.shifted
	c.r.Numeric = c.s.numeric
	c.r.CaseFirst = [...]string{"false", "lower", "upper"}[c.s.caseFirst]
	return c, nil
}

// Resolved returns the resolved options.
func (c *Collator) Resolved() Resolved { return c.r }

// Compare returns -1, 0 or +1 as a sorts before, equal to or after b.
func (c *Collator) Compare(a, b string) int {
	if a == b {
		return 0
	}
	return c.compareRunes([]rune(a), []rune(b))
}

// CompareRunes is Compare for rune slices; lone surrogates (as from
// UTF-16 text) are allowed.
func (c *Collator) CompareRunes(a, b []rune) int {
	if slices.Equal(a, b) {
		return 0
	}
	return c.compareRunes(a, b)
}

func (c *Collator) compareRunes(a, b []rune) int {
	return c.t.compareNFD(&c.s, nfd(a), nfd(b))
}
