// Package list formats lists for a locale as ECMA-402 Intl.ListFormat
// does ("a, b, and c"), from CLDR 48.2 listPatterns, including ICU's
// Spanish and Hebrew conjunction adjustments.
//
// A locale is available only when ICU ships it and has list patterns for
// it, as V8 decides for Intl.ListFormat. Any other locale formats as
// "en-US" and drops its -u- keywords, as Intl does when it falls back to
// its default locale (en-US in Node with no LANG set): one CLDR does not
// know ("zz-QQ", "und"), one ICU does not ship ("jbo", "la"), and one ICU
// ships without list patterns ("agq", "bo", "haw"). A partial match
// ("fr-QQ", or "az-Arab", which ICU does not ship, for "az") uses its
// language's data and keeps its own tag.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package list

import (
	_ "embed"
	"fmt"
	"strings"
	"unicode"

	"git.radon.win/radon/radlib-go/v2/intl/internal/cldrdata"
	"git.radon.win/radon/radlib-go/v2/intl/internal/icuhook"
	"git.radon.win/radon/radlib-go/v2/intl/locale"
)

//go:generate go run gen.go -cldr /tmp/cldr

//go:embed data/lists.txt.gz
var listsGz []byte

var data = cldrdata.NewService(listsGz, cldrdata.ListPatterns)

// Options mirror Intl.ListFormat's.
type Options struct {
	Type  string // "conjunction" (default), "disjunction", "unit"
	Style string // "long" (default), "short", "narrow"
}

// Part is one piece of output: Type is "element" or "literal".
type Part struct{ Type, Value string }

// Formatter formats lists with fixed options. It is not changed after
// New, so it is safe for concurrent use.
type Formatter struct {
	loc, lang   string
	typ, style  string
	start, mid  pattern
	end, two    pattern
	resolvedTag string
}

type pattern struct{ before, between, after string } // before{0}between{1}after

func parse(p string) pattern {
	i := strings.Index(p, "{0}")
	j := strings.Index(p, "{1}")
	if i < 0 || j < i {
		return pattern{between: " "}
	}
	return pattern{p[:i], p[i+3 : j], p[j+3:]}
}

// New returns a Formatter for a BCP 47 locale tag. A malformed tag gives
// the error of locale.Parse (matching locale.ErrSyntax); an unknown Type
// or Style is an error too.
func New(tag string, o Options) (*Formatter, error) {
	return newFormatter(tag, o, false)
}

func init() {
	icuhook.NewList = func(tag, typ, style string) (func([]string) []icuhook.Part, error) {
		f, err := newFormatter(tag, Options{Type: typ, Style: style}, true)
		if err != nil {
			return nil, err
		}
		return func(elems []string) []icuhook.Part {
			ps := f.FormatToParts(elems)
			out := make([]icuhook.Part, len(ps))
			for i, p := range ps {
				out[i] = icuhook.Part(p)
			}
			return out
		}, nil
	}
}

// newFormatter is New; with icu set, it resolves tag as ICU's
// ListFormatter does, without Intl.ListFormat's fallback to en-US.
func newFormatter(tag string, o Options, icu bool) (*Formatter, error) {
	t, err := locale.Parse(tag)
	if err != nil {
		return nil, err
	}
	f := &Formatter{typ: o.Type, style: o.Style}
	if f.typ == "" {
		f.typ = "conjunction"
	}
	if f.style == "" {
		f.style = "long"
	}
	key := map[string]string{"conjunction": "standard", "disjunction": "or", "unit": "unit"}[f.typ]
	if key == "" {
		return nil, fmt.Errorf("list: invalid type %q", o.Type)
	}
	switch f.style {
	case "long":
	case "short", "narrow":
		key += "-" + f.style
	default:
		return nil, fmt.Errorf("list: invalid style %q", o.Style)
	}
	if icu {
		f.loc = data.ResolveAny(t)
	} else {
		t, _ = data.Fallback(t)
		f.loc = data.Resolve(t)
	}
	f.lang = t.Canonical().Language
	f.resolvedTag = locale.Tag{Language: t.Language, Script: t.Script, Region: t.Region, Variants: t.Variants}.Canonical().String()
	get := func(part string) pattern {
		v, ok := data.Get(f.loc, key+"."+part)
		if !ok {
			v, _ = data.Get(f.loc, "standard."+part)
		}
		return parse(v)
	}
	f.start, f.mid, f.end, f.two = get("start"), get("middle"), get("end"), get("2")
	return f, nil
}

// Locale returns the requested locale without extensions, canonicalized
// ("de-CH" for "de-CH-u-ca-buddhist"), or "en-US" when it is not
// available ("zz-QQ", "agq"; see the package doc), as
// resolvedOptions().locale does. A partial match keeps its own tag:
// "fr-QQ" reports "fr-QQ" and formats with fr data.
func (f *Formatter) Locale() string { return f.resolvedTag }

// Format joins the elements.
func (f *Formatter) Format(elems []string) string {
	var b strings.Builder
	for _, p := range f.FormatToParts(elems) {
		b.WriteString(p.Value)
	}
	return b.String()
}

// FormatToParts joins the elements into typed parts.
func (f *Formatter) FormatToParts(elems []string) []Part {
	n := len(elems)
	switch n {
	case 0:
		return nil
	case 1:
		return []Part{{"element", elems[0]}}
	case 2:
		return f.apply(f.two, []Part{{"element", elems[0]}}, elems[1], nil)
	}
	// end(list[n-2], list[n-1]), then middle from the right, then start.
	tail := f.apply(f.end, []Part{{"element", elems[n-2]}}, elems[n-1], nil)
	for i := n - 3; i >= 1; i-- {
		tail = f.apply(f.mid, []Part{{"element", elems[i]}}, "", tail)
	}
	return f.apply(f.start, []Part{{"element", elems[0]}}, "", tail)
}

// apply substitutes first and (second element or rest parts) into p.
func (f *Formatter) apply(p pattern, first []Part, second string, rest []Part) []Part {
	if rest == nil {
		rest = []Part{{"element", second}}
	}
	between := f.adjust(p.between, rest[0].Value)
	var out []Part
	if p.before != "" {
		out = append(out, Part{"literal", p.before})
	}
	out = append(out, first...)
	if between != "" {
		out = append(out, Part{"literal", between})
	}
	out = append(out, rest...)
	if p.after != "" {
		out = append(out, Part{"literal", p.after})
	}
	return out
}

// adjust applies ICU's contextual conjunctions: Spanish "y"→"e" before
// an /i/ sound and "o"→"u" before an /o/ sound; Hebrew "ו"→"ו-" before
// a non-Hebrew word.
func (f *Formatter) adjust(between, next string) string {
	switch f.lang {
	case "es":
		low := strings.ToLower(next)
		if strings.HasSuffix(between, " y ") && spanishI(low) {
			return between[:len(between)-3] + " e "
		}
		if strings.HasSuffix(between, " o ") && spanishO(low) {
			return between[:len(between)-3] + " u "
		}
	case "he":
		if strings.HasSuffix(between, "ו") && next != "" {
			if r := []rune(next)[0]; !unicode.Is(unicode.Hebrew, r) {
				return between + "-"
			}
		}
	}
	return between
}

// spanishI matches ICU's i.*, "hi" and hi[^ae].*.
func spanishI(s string) bool {
	switch {
	case strings.HasPrefix(s, "i"):
		return true
	case s == "hi":
		return true
	case strings.HasPrefix(s, "hi") && len(s) > 2:
		return s[2] != 'a' && s[2] != 'e'
	}
	return false
}

// spanishO matches ICU's o.*, ho.*, 8.*, "11" and "11 .*".
func spanishO(s string) bool {
	return strings.HasPrefix(s, "o") || strings.HasPrefix(s, "ho") || strings.HasPrefix(s, "8") ||
		s == "11" || strings.HasPrefix(s, "11 ")
}
