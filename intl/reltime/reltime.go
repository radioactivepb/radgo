// Package reltime formats relative times for a locale as ECMA-402
// Intl.RelativeTimeFormat does ("in 3 days", "yesterday"), from CLDR
// 48.2 dateFields.
//
// A locale is available when ICU ships it, as V8 decides for
// Intl.RelativeTimeFormat (it takes DateTimeFormat's locales). Any other
// locale formats as "en-US" and drops its -u- keywords, as Intl does when
// it falls back to its default locale (en-US in Node with no LANG set):
// one CLDR does not know ("zz-QQ", "und") or one ICU does not ship
// ("jbo", "la"). A partial match ("fr-QQ", or "az-Arab" for "az") uses its
// language's data.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package reltime

import (
	_ "embed"
	"fmt"
	"math"
	"strings"

	"git.radon.win/radon/radlib-go/v2/intl/internal/cldrdata"
	"git.radon.win/radon/radlib-go/v2/intl/internal/icuhook"
	"git.radon.win/radon/radlib-go/v2/intl/locale"
	"git.radon.win/radon/radlib-go/v2/intl/number"
	"git.radon.win/radon/radlib-go/v2/intl/plural"
)

//go:generate go run gen.go -cldr /tmp/cldr

//go:embed data/reltime.txt.gz
var reltimeGz []byte

var data = cldrdata.NewService(reltimeGz, cldrdata.AnyService)

// Options mirror Intl.RelativeTimeFormat's.
type Options struct {
	Style           string // "long" (default), "short", "narrow"
	Numeric         string // "always" (default), "auto"
	NumberingSystem string
}

// Part is one piece of output: Type is "literal" or a number part type
// ("integer", "group", "decimal", "fraction", ...), and Unit is set (to
// the singular unit) on number parts.
type Part struct{ Type, Value, Unit string }

// Formatter formats relative times with fixed options. It is not changed
// after New, so it is safe for concurrent use.
type Formatter struct {
	loc    string
	suffix string // "", "-short", "-narrow"
	auto   bool
	nf     *number.Formatter
	rules  *plural.Rules
}

// New returns a Formatter for a BCP 47 locale tag. A malformed tag gives
// the error of locale.Parse (matching locale.ErrSyntax); an unknown Style
// or Numeric is an error too.
func New(tag string, o Options) (*Formatter, error) {
	t, err := locale.Parse(tag)
	if err != nil {
		return nil, err
	}
	t, ok := data.Fallback(t)
	if !ok {
		tag = cldrdata.DefaultLocale
	}
	f := &Formatter{loc: data.Resolve(t)}
	switch o.Style {
	case "", "long":
	case "short", "narrow":
		f.suffix = "-" + o.Style
	default:
		return nil, fmt.Errorf("reltime: invalid style %q", o.Style)
	}
	switch o.Numeric {
	case "", "always":
	case "auto":
		f.auto = true
	default:
		return nil, fmt.Errorf("reltime: invalid numeric %q", o.Numeric)
	}
	if f.nf, err = icuNumber(tag, number.Options{NumberingSystem: o.NumberingSystem}); err != nil {
		return nil, err
	}
	// ICU's RelativeTimeFormat uses root's rules ("other" only) for a
	// locale without CLDR plural rules (yrl), not en's as
	// plural.Cardinal gives (#104).
	f.rules = &plural.Rules{}
	if icuhook.HasPluralRules(f.loc) {
		f.rules = plural.Cardinal(f.loc)
	}
	return f, nil
}

var units = map[string]string{}

func init() {
	for _, u := range []string{"year", "quarter", "month", "week", "day", "hour", "minute", "second"} {
		units[u], units[u+"s"] = u, u
	}
}

// Format formats value units from now: Format(-1, "day") is "1 day ago",
// or "yesterday" with Numeric "auto". unit is year, quarter, month, week,
// day, hour, minute or second, singular or plural. An unknown unit, or a
// NaN or infinite value, gives "" and an error.
func (f *Formatter) Format(value float64, unit string) (string, error) {
	ps, err := f.FormatToParts(value, unit)
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(p.Value)
	}
	return b.String(), err
}

// FormatToParts is Format returning typed parts.
func (f *Formatter) FormatToParts(value float64, unit string) ([]Part, error) {
	u, ok := units[unit]
	if !ok {
		return nil, fmt.Errorf("reltime: invalid unit %q", unit)
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil, fmt.Errorf("reltime: value %v is not finite", value)
	}
	field := u + f.suffix
	if f.auto {
		s := fmt.Sprint(value)
		if value == 0 {
			s = "0"
		}
		if v, ok := f.get(field, "rel."+s); ok {
			return []Part{{Type: "literal", Value: v}}, nil
		}
	}
	tl := "future"
	if value < 0 || (value == 0 && math.Signbit(value)) {
		tl = "past"
	}
	abs := math.Abs(value)
	cat := f.rules.SelectString(f.nf.PluralOperand(abs)).String()
	pat, ok := f.get(field, tl+"."+cat)
	if !ok {
		pat, _ = f.get(field, tl+".other")
	}
	before, after, hasNum := strings.Cut(pat, "{0}")
	var out []Part
	if before != "" {
		out = append(out, Part{Type: "literal", Value: before})
	}
	if hasNum { // some patterns spell the number out (ar "يومين")
		for _, p := range f.nf.FormatToParts(abs) {
			out = append(out, Part{Type: p.Type, Value: p.Value, Unit: u})
		}
	}
	if after != "" {
		out = append(out, Part{Type: "literal", Value: after})
	}
	return out, nil
}

// get looks a key up for the field, falling back from narrow to short to
// long as CLDR does.
func (f *Formatter) get(field, key string) (string, bool) {
	for {
		if v, ok := data.Get(f.loc, field+"."+key); ok {
			return v, true
		}
		switch {
		case strings.HasSuffix(field, "-narrow"):
			field = strings.TrimSuffix(field, "-narrow") + "-short"
		case strings.HasSuffix(field, "-short"):
			field = strings.TrimSuffix(field, "-short")
		default:
			return "", false
		}
	}
}

// icuNumber is icuhook.NewNumber with number's types: the digits ICU's
// NumberFormat gives for the locale, not number.New's, which falls back
// to en-US for a locale without ICU number data (lag) and so would drop
// its -u-nu- keyword (#107, review comment 2398).
func icuNumber(tag string, o number.Options) (*number.Formatter, error) {
	nf, err := icuhook.NewNumber(tag, o)
	if err != nil {
		return nil, err
	}
	return nf.(*number.Formatter), nil
}
