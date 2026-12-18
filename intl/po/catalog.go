package po

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radlib-go/v2/intl/message"
	"git.radon.win/radon/radlib-go/v2/intl/plural"
)

// DefaultPluralArg is the argument a plural entry's message counts by
// when LoadOptions.PluralArg is empty.
const DefaultPluralArg = "count"

// LoadOptions control how Messages and AddTo turn entries into ICU
// MessageFormat patterns. A nil *LoadOptions means all defaults.
type LoadOptions struct {
	// PluralArg names the argument plural entries select on. Empty means
	// DefaultPluralArg ("count").
	PluralArg string
	// Fuzzy includes entries flagged fuzzy. False leaves them out, as
	// msgfmt does.
	Fuzzy bool
	// ApproximatePlurals loads plural entries whose Plural-Forms would
	// need more than 32 exact "=N" cases (see File.Messages) instead of
	// failing with ErrPluralMismatch: the exact cases are left out and
	// each CLDR category takes the form Plural-Forms picks for most of
	// its integer samples, so some counts pick another form than gettext
	// would. Hebrew files with the four-form rule
	// "n==1 ? 0 : n==2 ? 1 : n>10 && n%10==0 ? 2 : 3" need it (it would
	// take 108 cases, for 20, 30, ... 1090): 20, 30 and so on then take
	// form 3, as CLDR's he rules (one, two, other) do. Without it, such
	// a file is reported, which is how a caller finds out.
	ApproximatePlurals bool
}

// maxExceptions bounds the "=N" cases a plural message gets for numbers
// where the file's Plural-Forms and the locale's CLDR rules disagree.
const maxExceptions = 32

// sampleTop: every integer below it is a sample, besides CLDR's own.
const sampleTop = 1100

// Messages returns the translated entries of f as ICU MessageFormat
// patterns for intl/message, keyed by Key(Context, ID). Untranslated,
// obsolete and (unless o.Fuzzy) fuzzy entries are left out, so a lookup
// falls back as it would in gettext.
//
// Translations are taken to be MessageFormat text already: {name}
// arguments and apostrophe quoting work as in intl/message, and a
// translation that is not a valid pattern makes Catalog.Add fail. A '}'
// outside any argument and outside quotes is quoted, in singular entries
// and in plural cases alike ("a } b" loads as the text a } b).
//
// printf-style placeholders are not converted: almost every gettext
// plural entry is flagged c-format or python-format and counts with %d
// or %(n)d, which stays literal text here, and a literal # in a plural
// case becomes the count. Convert such entries first (in a plural entry,
// %d becomes #; other placeholders become {name} arguments), or leave
// them out; Entry.Flags shows the format flags.
//
// A plural entry becomes {count, plural, ...} with one case per CLDR
// category of tag (intl/plural): each category takes the msgstr form the
// file's Plural-Forms picks for most of its integer samples (0 to 1099
// and CLDR's own), and integers among those samples where Plural-Forms
// picks another form get an exact "=N" case, so integer counts in that
// range choose the same form gettext would. In the plural cases, #
// formats the count for the locale. A category with no integer samples
// (other in ru, used for decimals) takes the form of the last other
// category CLDR lists before it, or form N-1 when there is none. If
// more than 32 exact cases would be needed (a file whose Plural-Forms
// is for another language, or one with an older rule than CLDR's, such
// as Hebrew's four-form rule), the error wraps ErrPluralMismatch unless
// o.ApproximatePlurals is set.
func (f *File) Messages(tag string, o *LoadOptions) (map[string]string, error) {
	arg := DefaultPluralArg
	fuzzy, approx := false, false
	if o != nil {
		if o.PluralArg != "" {
			arg = o.PluralArg
		}
		fuzzy, approx = o.Fuzzy, o.ApproximatePlurals
	}
	out := map[string]string{}
	var mapping *pluralMap
	for _, e := range f.Entries {
		if e.Obsolete || !e.Translated() || e.Fuzzy() && !fuzzy {
			continue
		}
		k := Key(e.Context, e.ID)
		if e.IDPlural == "" {
			out[k] = branch(e.Str[0])
			continue
		}
		if mapping == nil {
			pf, err := f.PluralForms()
			if err != nil {
				return nil, err
			}
			m, err := newPluralMap(pf, tag, approx)
			if err != nil {
				return nil, err
			}
			mapping = m
		}
		s, ok := mapping.pattern(arg, e.Str)
		if ok {
			out[k] = s
		}
	}
	return out, nil
}

// AddTo adds the messages of f (see Messages) to c for locale tag. On an
// error nothing is added.
func (f *File) AddTo(c *message.Catalog, tag string, o *LoadOptions) error {
	m, err := f.Messages(tag, o)
	if err != nil {
		return err
	}
	return c.Add(tag, m)
}

type exception struct {
	n    uint64
	form int
}

// pluralMap is how the gettext forms of a file fit a locale's categories.
type pluralMap struct {
	cats  []plural.Category
	forms []int // by cats index
	exc   []exception
	max   int // highest form used
}

// newPluralMap fits pf to the plural rules of tag. With approx set, a
// fit that needs more than maxExceptions exact cases keeps none instead
// of failing.
func newPluralMap(pf *PluralForms, tag string, approx bool) (*pluralMap, error) {
	rules := plural.Cardinal(tag)
	samples := map[uint64]bool{}
	for i := uint64(0); i < sampleTop; i++ {
		samples[i] = true
	}
	cats := rules.Categories()
	if len(cats) == 0 || cats[len(cats)-1] != plural.Other {
		cats = append(cats, plural.Other) // ICU needs an other case
	}
	for _, c := range cats {
		for _, n := range integerSamples(rules.Sample(c)) {
			samples[n] = true
		}
	}
	ns := make([]uint64, 0, len(samples))
	for n := range samples {
		ns = append(ns, n)
	}
	sort.Slice(ns, func(i, j int) bool { return ns[i] < ns[j] })

	counts := map[plural.Category][]int{}
	catOf := map[uint64]plural.Category{}
	for _, n := range ns {
		c := rules.Select(plural.FromInt(int64(n)))
		catOf[n] = c
		if counts[c] == nil {
			counts[c] = make([]int, pf.N)
		}
		counts[c][pf.Index(n)]++
	}
	m := &pluralMap{cats: cats, forms: make([]int, len(cats))}
	prev := -1
	for i, c := range cats {
		cnt := counts[c]
		if cnt == nil {
			if prev < 0 {
				prev = pf.N - 1
			}
			m.forms[i] = prev
			continue
		}
		best := 0
		for f, k := range cnt {
			if k > cnt[best] {
				best = f
			}
		}
		m.forms[i] = best
		prev = best
	}
	formOf := map[plural.Category]int{}
	for i, c := range cats {
		formOf[c] = m.forms[i]
		m.max = max(m.max, m.forms[i])
	}
	maxCat := m.max
	for _, n := range ns {
		if f := pf.Index(n); f != formOf[catOf[n]] {
			if len(m.exc) == maxExceptions {
				if approx {
					m.exc, m.max = nil, maxCat
					break
				}
				return nil, fmt.Errorf("po: %q: Plural-Forms %q: %w", tag, pf.Expr, ErrPluralMismatch)
			}
			m.exc = append(m.exc, exception{n, f})
			m.max = max(m.max, f)
		}
	}
	return m, nil
}

// integerSamples returns the integers of a CLDR sample string ("@integer
// 0, 2~16, 100, 1000, 10000, 100000, 1c6, …"): plain numbers and both
// ends of ranges, skipping compact forms and decimals.
func integerSamples(s string) []uint64 {
	s, _, _ = strings.Cut(strings.TrimPrefix(s, "@integer"), "@decimal")
	var out []uint64
	for _, tok := range strings.Split(s, ",") {
		for _, part := range strings.Split(strings.TrimSpace(tok), "~") {
			if n, err := strconv.ParseUint(part, 10, 63); err == nil {
				out = append(out, n)
			}
		}
	}
	return out
}

// pattern builds the plural pattern from the forms; ok is false when a
// form it needs is missing, so the entry counts as untranslated.
func (m *pluralMap) pattern(arg string, forms []string) (string, bool) {
	if m.max >= len(forms) {
		return "", false
	}
	var b strings.Builder
	b.WriteString("{" + arg + ", plural,")
	for _, x := range m.exc {
		fmt.Fprintf(&b, " =%d {%s}", x.n, branch(forms[x.form]))
	}
	for i, c := range m.cats {
		fmt.Fprintf(&b, " %s {%s}", c, branch(forms[m.forms[i]]))
	}
	b.WriteString("}")
	return b.String(), true
}

// branch prepares a translation for a message or a plural case: a '}'
// outside any argument and outside quotes would end the case (or make
// the pattern invalid), so it is quoted, and a quote left open at the
// end is closed. Quoting follows intl/message:
// two apostrophes make one, and one before {, } or # starts quoted text.
func branch(s string) string {
	var b strings.Builder
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' && i+1 < len(s) && s[i+1] == '\'':
			b.WriteString("''")
			i++
		case c == '\'' && i+1 < len(s) && (s[i+1] == '{' || s[i+1] == '}' || s[i+1] == '#'):
			j := i + 1
			for j < len(s) {
				if s[j] == '\'' {
					if j+1 < len(s) && s[j+1] == '\'' {
						j += 2
						continue
					}
					break
				}
				j++
			}
			b.WriteString(s[i:j])
			b.WriteByte('\'')
			i = j
		case c == '{':
			depth++
			b.WriteByte(c)
		case c == '}' && depth == 0:
			b.WriteString("'}'")
		case c == '}':
			depth--
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
