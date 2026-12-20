// Package displaynames returns localized names of languages, regions,
// scripts, currencies, calendars and date-time fields as ECMA-402
// Intl.DisplayNames does in V8 (Node, Chrome): ICU's LocaleDisplayNames
// name composition ("Chinese (Traditional, Hong Kong SAR China)"), its
// dialect names ("Canadian French"), short forms and substitution, over
// CLDR 48.2 data.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package displaynames

import (
	_ "embed"
	"errors"
	"fmt"
	"sort"
	"strings"

	"git.radon.win/radon/radlib-go/v2/intl/internal/cldrdata"
	"git.radon.win/radon/radlib-go/v2/intl/locale"
)

//go:generate go run gen.go -cldr /tmp/cldr

//go:embed data/names.txt.gz
var namesGz []byte

var data = cldrdata.New(namesGz)

// Options mirror Intl.DisplayNames's. Type is required.
type Options struct {
	Style           string // "long" (default), "short", "narrow"
	Type            string // "language", "region", "script", "currency", "calendar", "dateTimeField"
	Fallback        string // "code" (default), "none"
	LanguageDisplay string // "dialect" (default), "standard"; only for type language
}

// Resolved reports the options in effect, as resolvedOptions() does.
type Resolved struct {
	Locale, Style, Type, Fallback string
	LanguageDisplay               string // "" unless Type is "language"
}

// ErrOption reports an invalid option value or a missing type.
var ErrOption = errors.New("displaynames: invalid option")

// ErrCode reports a code that is not valid for the type (a RangeError
// in ECMAScript).
var ErrCode = errors.New("displaynames: invalid code")

// DisplayNames returns names for one type and locale.
type DisplayNames struct {
	loc      string // data locale
	short    bool
	subst    bool // fallback "code"
	dialect  bool
	typ      string
	r        Resolved
	pattern  string // "{0} ({1})"
	sepPat   string // "{0}, {1}"
	openRep  [2]string
	closeRep [2]string
}

func opt(name, v string, def string, allowed ...string) (string, error) {
	if v == "" {
		return def, nil
	}
	for _, a := range allowed {
		if v == a {
			return v, nil
		}
	}
	return "", fmt.Errorf("%w: %s %q", ErrOption, name, v)
}

// available reports whether ICU ships a locale bundle for l (the set
// V8 resolves Intl.DisplayNames locales against).
func available(l string) bool {
	_, ok := data.Get("und", "avail."+l)
	return ok
}

// New returns a DisplayNames for a BCP 47 locale tag.
func New(tag string, o Options) (*DisplayNames, error) {
	t, err := locale.Parse(tag)
	if err != nil {
		return nil, err
	}
	style, err := opt("style", o.Style, "long", "long", "short", "narrow")
	if err != nil {
		return nil, err
	}
	if o.Type == "" {
		return nil, fmt.Errorf("%w: type is required", ErrOption)
	}
	typ, err := opt("type", o.Type, "", "language", "region", "script", "currency", "calendar", "dateTimeField")
	if err != nil {
		return nil, err
	}
	fb, err := opt("fallback", o.Fallback, "code", "code", "none")
	if err != nil {
		return nil, err
	}
	ld, err := opt("languageDisplay", o.LanguageDisplay, "dialect", "dialect", "standard")
	if err != nil {
		return nil, err
	}
	d := &DisplayNames{short: style != "long", subst: fb == "code", dialect: ld == "dialect", typ: typ}
	d.loc = locale.Lookup([]string{tag}, available)
	if d.loc == "" {
		d.loc = "en-US"
	}
	_ = t
	d.r = Resolved{Locale: d.loc, Style: style, Type: typ, Fallback: fb}
	if typ == "language" {
		d.r.LanguageDisplay = ld
	}
	d.pattern, d.sepPat = "{0} ({1})", "{0}, {1}"
	if v, ok := data.Get(d.loc, "p.Pattern"); ok {
		d.pattern = v
	}
	if v, ok := data.Get(d.loc, "p.Separator"); ok {
		d.sepPat = v
	}
	d.openRep, d.closeRep = [2]string{"(", "["}, [2]string{")", "]"}
	if strings.Contains(d.pattern, "（") {
		d.openRep, d.closeRep = [2]string{"（", "［"}, [2]string{"）", "］"}
	}
	return d, nil
}

// Resolved returns the options in effect.
func (d *DisplayNames) Resolved() Resolved { return d.r }

// Of returns the name for code. ok is false where ECMAScript returns
// undefined (fallback "none" and no name). A code that is not valid for
// the type gives ErrCode.
func (d *DisplayNames) Of(code string) (name string, ok bool, err error) {
	switch d.typ {
	case "language":
		return d.language(code)
	case "region":
		if !isRegion(code) {
			return "", false, ErrCode
		}
		return d.region(code)
	case "script":
		if !isScript(code) {
			return "", false, ErrCode
		}
		return d.script(code)
	case "currency":
		if len(code) != 3 || !isAlpha(code) {
			return "", false, ErrCode
		}
		return d.currency(code)
	case "calendar":
		if !isType(code) {
			return "", false, ErrCode
		}
		switch code {
		case "gregory":
			code = "gregorian"
		case "ethioaa":
			code = "ethiopic-amete-alem"
		}
		return d.keyValue("calendar", code)
	case "dateTimeField":
		return d.dateTimeField(code)
	}
	return "", false, ErrOption
}

func isAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i] | 0x20; c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

func isRegion(s string) bool {
	if len(s) == 2 {
		return isAlpha(s)
	}
	if len(s) == 3 {
		for i := 0; i < 3; i++ {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
		return true
	}
	return false
}

func isScript(s string) bool { return len(s) == 4 && isAlpha(s) }

// isType checks the Unicode "type" production (alphanum{3,8} groups).
func isType(s string) bool {
	for _, p := range strings.Split(s, "-") {
		if len(p) < 3 || len(p) > 8 {
			return false
		}
		for i := 0; i < len(p); i++ {
			c := p[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
				return false
			}
		}
	}
	return true
}

// get is ICUDataTable::getNoFallback over key: ok is false for a missing
// entry.
func (d *DisplayNames) get(key string) (string, bool) {
	return data.Get(d.loc, key)
}

// getSub is ICUDataTable::get: the entry, or the item itself when the
// table has none (or an empty one).
func (d *DisplayNames) getSub(key, item string) string {
	if v, ok := d.get(key); ok && v != "" {
		return v
	}
	return item
}

var deprecatedRegions = map[string]string{
	"AN": "CW", "BU": "MM", "CS": "RS", "DD": "DE", "DY": "BJ", "FX": "FR", "HV": "BF", "NH": "VU",
	"RH": "ZW", "SU": "RU", "TP": "TL", "UK": "GB", "VD": "VN", "YD": "YE", "YU": "RS", "ZR": "CD",
}

var deprecatedLanguages = map[string]string{"in": "id", "iw": "he", "ji": "yi", "jw": "jv", "mo": "ro"}

// table is uloc_getTableStringWithFallback for a one-level table: the
// entry, retried with the current code for a deprecated region or
// language.
func (d *DisplayNames) table(prefix, id string) (string, bool) {
	if v, ok := d.get(prefix + id); ok {
		return v, true
	}
	switch prefix {
	case "r.", "r.@":
		if r, ok := deprecatedRegions[id]; ok {
			return d.get(prefix + r)
		}
	case "l.":
		if r, ok := deprecatedLanguages[id]; ok {
			return d.get(prefix + r)
		}
	}
	return "", false
}

func (d *DisplayNames) region(code string) (string, bool, error) {
	v, ok := d.regionName(code, false)
	return v, ok, nil
}

// regionName is LocaleDisplayNamesImpl::regionDisplayName.
func (d *DisplayNames) regionName(code string, _ bool) (string, bool) {
	if d.short {
		if v, ok := d.table("r.", code+"@short"); ok {
			return v, true
		}
	}
	v, ok := d.table("r.", code)
	if d.subst && (!ok || v == "") {
		return code, true
	}
	return v, ok
}

func (d *DisplayNames) script(code string) (string, bool, error) {
	v, ok := d.scriptName(code)
	return v, ok, nil
}

// scriptName is LocaleDisplayNamesImpl::scriptDisplayName.
func (d *DisplayNames) scriptName(code string) (string, bool) {
	if d.short {
		if v, ok := d.get("s." + code + "@short"); ok {
			return v, true
		}
	}
	if d.subst {
		return d.getSub("s."+code, code), true
	}
	v, ok := d.get("s." + code)
	return v, ok
}

func (d *DisplayNames) variantName(v string) (string, bool) {
	if d.subst {
		return d.getSub("v."+v, v), true
	}
	return d.get("v." + v)
}

// currency is keyValueDisplayName("currency", code) with V8's handling
// of fallback "none".
func (d *DisplayNames) currency(code string) (string, bool, error) {
	up := strings.ToUpper(code)
	name := code // ucurr_getName returns the code when it has no name
	if v, ok := d.get("c." + up); ok {
		name = v
	}
	if !d.subst && len(name) == 3 && name == code {
		return "", false, nil
	}
	return name, true, nil
}

// keyValue is LocaleDisplayNamesImpl::keyValueDisplayName for key types.
func (d *DisplayNames) keyValue(key, value string) (string, bool, error) {
	if d.short {
		if v, ok := d.get("t." + key + "." + value + "@short"); ok {
			return v, true, nil
		}
	}
	if d.subst {
		return d.getSub("t."+key+"."+value, value), true, nil
	}
	v, ok := d.get("t." + key + "." + value)
	return v, ok, nil
}

var fieldKeys = map[string]string{
	"era": "era", "year": "year", "quarter": "quarter", "month": "month", "weekOfYear": "week",
	"weekday": "weekday", "day": "day", "dayPeriod": "dayperiod", "hour": "hour", "minute": "minute",
	"second": "second", "timeZoneName": "zone",
}

// dateTimeField is DateTimePatternGenerator::getFieldDisplayName.
func (d *DisplayNames) dateTimeField(code string) (string, bool, error) {
	k, ok := fieldKeys[code]
	if !ok {
		return "", false, ErrCode
	}
	widths := []string{""}
	switch {
	case d.r.Style == "short":
		widths = []string{"-short", ""}
	case d.r.Style == "narrow":
		widths = []string{"-narrow", "-short", ""}
	}
	for _, w := range widths {
		if v, ok := d.get("d." + k + w); ok && v != "" {
			return v, true, nil
		}
	}
	return "", true, nil
}

// ---- languages ----

// language is LanguageNames::of over LocaleDisplayNamesImpl::
// localeDisplayName.
func (d *DisplayNames) language(code string) (string, bool, error) {
	t, err := locale.Parse(code)
	if err != nil || strings.Contains(code, "_") || len(t.Attributes) > 0 || len(t.Keywords) > 0 || t.TLang != nil || len(t.TFields) > 0 ||
		len(t.Other) > 0 || t.PrivateUse != "" {
		return "", false, ErrCode
	}
	c := t.Canonical()
	lang := c.Language
	if lang == "und" {
		lang = "root"
	}
	script, region := c.Script, c.Region
	var variant string
	if len(c.Variants) > 0 {
		vs := append([]string(nil), c.Variants...)
		sort.Strings(vs)
		variant = strings.ToUpper(strings.Join(vs, "_"))
	}
	hasScript, hasRegion, hasVariant := script != "", region != "", variant != ""

	var name string
	found := false
	if d.dialect {
		try := func(id string) bool {
			if v, ok := d.localeIDName(id, false); ok {
				name, found = v, true
				return true
			}
			return false
		}
		// ICU builds these ids in one buffer it never clears, so after a
		// failed language_script_region lookup the later ones are garbage
		// and never match: a tag with both script and region only gets
		// the full dialect name.
		switch {
		case hasScript && hasRegion:
			if try(lang + "_" + script + "_" + region) {
				hasScript, hasRegion = false, false
			}
		case hasScript:
			if try(lang + "_" + script) {
				hasScript = false
			}
		case hasRegion:
			if try(lang + "_" + region) {
				hasRegion = false
			}
		}
	}
	if !found || name == "" {
		v, ok := d.localeIDName(lang, d.subst)
		if !ok {
			return "", false, nil
		}
		name = v
	}

	var rest string
	appendSep := func(s string) {
		if rest == "" {
			rest = s
		} else {
			rest = format(d.sepPat, rest, s)
		}
	}
	if hasScript {
		v, ok := d.scriptName(script)
		if !ok {
			return "", false, nil
		}
		rest = v
	}
	if hasRegion {
		v, ok := d.regionName(region, true)
		if !ok {
			return "", false, nil
		}
		appendSep(v)
	}
	if hasVariant {
		v, ok := d.variantName(variant)
		if !ok {
			return "", false, nil
		}
		appendSep(v)
	}
	rest = strings.ReplaceAll(rest, d.openRep[0], d.openRep[1])
	rest = strings.ReplaceAll(rest, d.closeRep[0], d.closeRep[1])
	if rest != "" {
		return format(d.pattern, name, rest), true, nil
	}
	return name, true, nil
}

// localeIDName is LocaleDisplayNamesImpl::localeIdName: the Languages
// entry for an underscore locale id, short form first.
func (d *DisplayNames) localeIDName(id string, substitute bool) (string, bool) {
	look := func(id string) (string, bool) {
		if strings.IndexFunc(id, func(r rune) bool { return r < '0' || r > '9' }) < 0 && id != "" {
			return "", false // a numeric key never names a language
		}
		if d.short {
			if v, ok := d.table("l.", id+"@short"); ok {
				return v, true
			}
		}
		return d.table("l.", id)
	}
	if v, ok := look(id); ok {
		return v, true
	}
	if !strings.Contains(id, "_") {
		if c := (locale.Tag{Language: id}).Canonical(); c.Language != id && c.Language != "" {
			if v, ok := look(c.Language); ok {
				return v, true
			}
		}
	}
	if substitute {
		return id, true
	}
	return "", false
}

// format substitutes {0} and {1} in one pass.
func format(p, a, b string) string {
	var out strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '{' && i+2 < len(p) && p[i+2] == '}' && (p[i+1] == '0' || p[i+1] == '1') {
			if p[i+1] == '0' {
				out.WriteString(a)
			} else {
				out.WriteString(b)
			}
			i += 2
			continue
		}
		out.WriteByte(p[i])
	}
	return out.String()
}
