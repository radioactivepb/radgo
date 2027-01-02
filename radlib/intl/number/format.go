// Package number formats numbers for a locale as ECMA-402
// Intl.NumberFormat does, from CLDR 48.2 data: decimal, percent, currency
// and unit styles; standard, scientific, engineering and compact
// notation; every rounding and sign option; and formatToParts.
//
// Values may be float64 (formatted from their shortest round-trip
// decimal, as JavaScript does), integers, big.Int or exact decimal
// strings. Output was checked against Node 22 (ICU 78.3, CLDR 48.2).
//
// A locale is available only when ICU ships it and has number data
// (NumberElements) for it, as V8 decides for Intl.NumberFormat. Any other
// locale formats as "en-US" and drops its -u- keywords, as Intl does when
// it falls back to its default locale (en-US in Node with no LANG set):
// one CLDR does not know ("zz-QQ", "und"), one ICU does not ship ("jbo",
// "la"), and one ICU ships without number data ("lag", "za"). A partial
// match ("fr-QQ", or "az-Arab", which ICU does not ship, for "az") uses
// its language's data and keeps its own tag.
//
// # Quick start
//
//	f, _ := number.New("de-DE", number.Options{Style: "currency", Currency: "EUR"})
//	fmt.Println(f.Format(1234.5)) // 1.234,50 €
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package number

import (
	_ "embed"
	"fmt"
	"math"
	"math/big"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/internal/intlplain"
	"git.radon.win/radon/radgo/radlib/intl/internal/cldrdata"
	"git.radon.win/radon/radgo/radlib/intl/internal/icuhook"
	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radlib/intl/plural"
)

//go:generate go run gen.go -cldr /tmp/cldr

//go:embed data/numbers.txt.gz
var numbersGz []byte

//go:embed data/currencies.txt.gz
var currenciesGz []byte

//go:embed data/units.txt.gz
var unitsGz []byte

//go:embed data/supplemental.txt.gz
var supplementalGz []byte

var (
	numbersData  = cldrdata.NewService(&numbersGz, cldrdata.NumberElements)
	currencyData = cldrdata.New(&currenciesGz)
	unitData     = cldrdata.New(&unitsGz)
	suppData     = cldrdata.New(&supplementalGz)
)

// Part is one piece of formatted output, typed as in ECMA-402
// formatToParts: "integer", "group", "decimal", "fraction", "minusSign",
// "plusSign", "percentSign", "currency", "unit", "compact", "literal",
// "exponentSeparator", "exponentMinusSign", "exponentInteger", "nan",
// "infinity".
type Part struct {
	Type, Value string
}

// Formatter formats numbers with fixed options. It is safe for
// concurrent use.
type Formatter struct {
	names  *names // nil without currencies and units
	r      Resolved
	rt     roundingType
	mode   RoundingMode
	loc    string
	nu     string
	digits []rune // nil for ASCII digits
	rules  *plural.Rules

	sym map[string]string

	holder   *pattern // pattern that carries the sign
	groupPat *pattern
	minGroup int // 0 disables grouping

	// Compact notation: patterns by magnitude and plural count.
	compact      map[int]map[string]*pattern
	compactMags  []int
	compactOuter bool // compact patterns carry the sign (else they are inner)

	curDisplay string
	code       string

	unit, unitWidth string // unit pattern wrapped around the number
	pctType         string // part type of the percent sign
}

// CurrencyDigits returns the number of minor-unit digits of an ISO 4217
// currency (2 when CLDR has no entry).
func CurrencyDigits(code string) int {
	if v, ok := suppData.Get("und", "curdigits."+strings.ToUpper(code)); ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return 2
}

// IsNumberingSystem reports whether nu is a CLDR numeric numbering
// system (one with a digit string, such as "latn", "arab", "thai").
func IsNumberingSystem(nu string) bool { return isNumberingSystem(nu) }

func isNumberingSystem(nu string) bool {
	_, ok := suppData.Get("und", "digits."+nu)
	return ok
}

// New returns a Formatter for a BCP 47 locale tag. The tag's -u-nu-
// keyword selects the numbering system unless Options.NumberingSystem is
// set.
func New(tag string, o Options) (*Formatter, error) {
	return newFormatter(tag, o, false, &names{currencyData, unitData})
}

// names are the tables that only currencies and units need. Only what may
// format those refers to them, so that the linker can leave them out (see
// internal/intlplain).
type names struct {
	currency, unit *cldrdata.Store
}

func init() {
	icuhook.NewNumber = func(tag string, opts any) (any, error) {
		return newFormatter(tag, opts.(Options), true, nil)
	}
	intlplain.Number = func(tag string, opts any) (any, error) {
		return newFormatter(tag, opts.(Options), false, nil)
	}
}

// newFormatter is New; with icu set, it resolves tag as ICU's
// NumberFormat does for a locale it was given, without Intl.NumberFormat's
// fallback to en-US: a locale ICU ships without NumberElements (lag, za)
// formats with root's number data and keeps its -u- keywords. n may be nil
// for a style that is neither currency nor unit.
func newFormatter(tag string, o Options, icu bool, n *names) (*Formatter, error) {
	t, err := locale.Parse(tag)
	if err != nil {
		return nil, err
	}
	f := &Formatter{names: n}
	f.rt, f.mode, err = f.r.resolve(&o, CurrencyDigits)
	if err != nil {
		return nil, err
	}
	if n == nil && (f.r.Style == "currency" || f.r.Style == "unit") {
		return nil, optErr("style", f.r.Style)
	}
	if icu {
		f.loc = numbersData.ResolveAny(t)
	} else {
		t, _ = numbersData.Fallback(t)
		f.loc = numbersData.Resolve(t)
	}
	f.rules = icuRules(f.loc)

	f.nu, _ = numbersData.Get(f.loc, "ns")
	resolvedTag := locale.Tag{Language: t.Language, Script: t.Script, Region: t.Region, Variants: t.Variants}
	if kw, ok := t.Keyword("nu"); ok && isNumberingSystem(kw) && o.NumberingSystem == "" {
		f.nu = kw
		resolvedTag.SetKeyword("nu", kw)
	}
	if o.NumberingSystem != "" {
		if len(o.NumberingSystem) < 3 || len(o.NumberingSystem) > 8 {
			return nil, optErr("numberingSystem", o.NumberingSystem)
		}
		if isNumberingSystem(o.NumberingSystem) {
			f.nu = o.NumberingSystem
		}
	}
	if f.nu == "" {
		f.nu = "latn"
	}
	f.r.Locale = resolvedTag.Canonical().String()
	f.r.NumberingSystem = f.nu
	if f.nu != "latn" {
		d, _ := suppData.Get("und", "digits."+f.nu)
		f.digits = []rune(d)
		if len(f.digits) != 10 {
			f.digits = nil
		}
	}

	f.sym = map[string]string{}
	for _, k := range []string{"decimal", "group", "minusSign", "plusSign", "percentSign", "perMille", "exponential", "infinity", "nan", "approximatelySign"} {
		f.sym[k] = f.nuGet("sym", k)
	}
	if f.r.Style == "currency" {
		for _, k := range []string{"Decimal", "Group"} {
			if v, ok := numbersData.Get(f.loc, "sym."+f.nu+".currency"+k); ok {
				f.sym[strings.ToLower(k)] = v
			} else if _, own := numbersData.Get(f.loc, "sym."+f.nu+"."+strings.ToLower(k)); !own {
				// The numbering system took this symbol from the locale's
				// latn set (nuGet), so its currency variant comes from
				// there too (#379).
				if v, ok := numbersData.Get(f.loc, "sym.latn.currency"+k); ok {
					f.sym[strings.ToLower(k)] = v
				}
			}
		}
	}

	dec := parsePattern(f.nuGet("dec", "standard"))
	switch f.r.Style {
	case "percent":
		f.holder = parsePattern(f.nuGet("pct", "standard"))
		if f.r.Notation == "compact" {
			// ICU formats compact percent as the unit "percent".
			f.holder, f.unit, f.unitWidth = dec, "percent", "short"
		}
	case "unit":
		f.holder, f.unit, f.unitWidth = dec, f.r.Unit, f.r.UnitDisplay
		if f.unit == "percent" && f.unitWidth != "long" && f.r.Notation != "compact" {
			// ICU's percent "unit": the percent pattern, sign typed unit.
			f.holder, f.unit, f.pctType = parsePattern(f.nuGet("pct", "standard")), "", "unit"
		}
	case "currency":
		f.code = f.r.Currency
		kind := f.r.CurrencySign
		if f.r.CurrencyDisplay == "name" {
			f.holder = dec // as ICU does (not the noCurrency pattern)
		} else {
			f.holder = parsePattern(f.nuGet("cur", kind))
		}
		// ICU quirk, kept for compatibility with browsers: a
		// currency-specific format (EUR in en-150) replaces the pattern
		// and separators for every currency display and sign; without
		// one for this currency, the locale's default currency's applies.
		if pat, dec, grp, ok := specialFormat(f.names.currency, f.loc, f.code); ok {
			f.holder, f.sym["decimal"], f.sym["group"] = parsePattern(pat), dec, grp
		} else if pat, dec, grp, ok := specialFormat(f.names.currency, f.loc, defaultCurrency(t)); ok {
			f.holder, f.sym["decimal"], f.sym["group"] = parsePattern(pat), dec, grp
		}
		switch f.r.CurrencyDisplay {
		case "symbol":
			f.curDisplay = f.curGet(".sym")
		case "narrowSymbol":
			f.curDisplay = f.curGet(".narrow", ".sym")
		case "name":
			f.curDisplay = f.curGet(".sym")
		default:
			f.curDisplay = f.code
		}
	default:
		f.holder = dec
	}
	if f.pctType == "" {
		f.pctType = "percentSign"
	}
	f.groupPat = f.holder
	if f.groupPat.primary == 0 {
		f.groupPat = dec
	}
	mgd := 1
	if v, ok := numbersData.Get(f.loc, "mgd"); ok {
		mgd, _ = strconv.Atoi(v)
	}
	switch f.r.UseGrouping {
	case "always":
		f.minGroup = 1
	case "auto":
		f.minGroup = mgd
	case "min2":
		f.minGroup = max(2, mgd)
	}

	if f.r.Notation == "compact" {
		// ICU's CompactData::populate order: numbering system, latn,
		// then the short style for long.
		var raw map[string]string
		if f.r.Style == "currency" && f.r.CurrencyDisplay != "name" {
			raw = f.nuPrefix("cur", "short.standard.")
			f.compactOuter = true
		} else {
			raw = f.nuPrefix("dec", f.r.CompactDisplay+".decimalFormat.")
			if len(raw) == 0 {
				raw = f.nuPrefix("dec", "short.decimalFormat.")
			}
			f.compactOuter = true
		}
		f.compact = map[int]map[string]*pattern{}
		for k, v := range raw {
			if strings.Contains(k, "-alt-") {
				continue
			}
			typ, count, ok := strings.Cut(k, "-count-")
			if !ok {
				continue
			}
			mag := len(typ) - 1
			m := f.compact[mag]
			if m == nil {
				m = map[string]*pattern{}
				f.compact[mag] = m
				f.compactMags = append(f.compactMags, mag)
			}
			m[count] = parsePattern(v)
		}
		sort.Ints(f.compactMags)
	}
	return f, nil
}

func specialFormat(data *cldrdata.Store, loc, code string) (pat, dec, grp string, ok bool) {
	if code == "" {
		return
	}
	if pat, ok = data.Get(loc, code+".pat"); !ok {
		return
	}
	dec, _ = data.Get(loc, code+".dec")
	grp, _ = data.Get(loc, code+".grp")
	return pat, dec, grp, true
}

// defaultCurrency returns the currency of the tag's region, if it has
// one (ICU's ucurr_forLocale does not infer a region here).
func defaultCurrency(t locale.Tag) string {
	if rg, ok := t.Keyword("rg"); ok && len(rg) == 6 {
		t.Region = strings.ToUpper(rg[:2])
	}
	if t.Region == "" {
		return ""
	}
	c, _ := suppData.Get("und", "region."+t.Region)
	return c
}

// nuGet looks a key up for the numbering system, falling back to latn.
func (f *Formatter) nuGet(kind, key string) string {
	if v, ok := numbersData.Get(f.loc, kind+"."+f.nu+"."+key); ok {
		return v
	}
	v, _ := numbersData.Get(f.loc, kind+".latn."+key)
	return v
}

func (f *Formatter) nuPrefix(kind, prefix string) map[string]string {
	if m := numbersData.Prefix(f.loc, kind+"."+f.nu+"."+prefix); len(m) > 0 {
		return m
	}
	return numbersData.Prefix(f.loc, kind+".latn."+prefix)
}

func (f *Formatter) curGet(keys ...string) string {
	for _, k := range keys {
		if v, ok := f.names.currency.Get(f.loc, f.code+k); ok {
			return v
		}
	}
	return f.code
}

// PluralOperand returns v rounded as the formatter shows it, as a plain
// decimal with ASCII digits and shown trailing zeros ("1.50"), which is
// what plural rules select on (Intl.PluralRules with the same digit
// options). Compact and scientific notation give the scaled number. The
// sign is dropped. NaN gives "NaN" and infinities "Infinity", which
// plural.Rules.SelectString maps to Other, as Intl.PluralRules does for
// numbers that are not finite.
func (f *Formatter) PluralOperand(v float64) string {
	x := fromFloat(v)
	switch {
	case x.nan:
		return "NaN"
	case x.inf:
		return "Infinity"
	}
	x.neg = false
	if f.r.Style == "percent" {
		x.shift(2)
	}
	if f.r.Notation != "standard" {
		x.shift(-f.computeExponent(x))
	}
	r := f.round(x)
	if r.fp != "" {
		return r.ip + "." + r.fp
	}
	return r.ip
}

// Resolved returns the options in effect.
func (f *Formatter) Resolved() Resolved { return f.r }

// Format formats a float64.
func (f *Formatter) Format(v float64) string { return join(f.FormatToParts(v)) }

// FormatToParts formats a float64 into typed parts.
func (f *Formatter) FormatToParts(v float64) []Part { return f.parts(fromFloat(v)) }

// FormatInt formats an integer exactly.
func (f *Formatter) FormatInt(v int64) string {
	return join(f.parts(fromBig(big.NewInt(v))))
}

// FormatBig formats a big integer exactly.
func (f *Formatter) FormatBig(v *big.Int) string { return join(f.parts(fromBig(v))) }

// FormatString formats a decimal string exactly ("123.4500000000000001",
// "-1e30", "Infinity", "0x1F"), as Intl.NumberFormat does for strings.
// Values beyond the float64 range, decimal or 0x/0o/0b, format as
// infinity, and a zero with any exponent as zero. A nonzero value below
// 1e-100000 formats as the rounding gives it when the Formatter rounds to
// fraction digits in standard or compact notation, and is an error
// otherwise, as its exact output could be that many digits long. A string
// that is not a number gives an error.
func (f *Formatter) FormatString(s string) (string, error) {
	p, err := f.FormatStringToParts(s)
	return join(p), err
}

// FormatStringToParts is FormatString returning typed parts.
func (f *Formatter) FormatStringToParts(s string) ([]Part, error) {
	x, err := f.mathValue(s)
	if err != nil {
		return nil, err
	}
	return f.parts(x), nil
}

// mathValue is ToIntlMathematicalValue for a string.
func (f *Formatter) mathValue(s string) (decimal, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return decimal{}, nil
	}
	if len(t) > 2 && t[0] == '0' && strings.ContainsRune("xXoObB", rune(t[1])) {
		// big.Int takes "_" separators after a base prefix; string
		// numeric literals (StringToNumber) do not.
		b, ok := new(big.Int).SetString(t, 0)
		if !ok || strings.Contains(t, "_") {
			return decimal{}, fmt.Errorf("%w: %q", errDecimal, s)
		}
		// As for decimals, values beyond the float64 range are
		// infinite. Checking the bit length first also spares
		// converting a huge literal to decimal digits.
		if b.BitLen() > 1024 {
			return decimal{inf: true}, nil
		}
		if v, _ := new(big.Float).SetInt(b).Float64(); math.IsInf(v, 0) {
			return decimal{inf: true}, nil
		}
		return fromBig(b), nil
	}
	x, err := parseDecimal(t)
	if err == errTiny && f.rt == fractionDigits && f.r.Notation != "scientific" && f.r.Notation != "engineering" {
		// Rounding to at most 100 fraction digits treats every value
		// in (0, 1e-100000) alike, so use one of them: 1e-100001.
		x, err = decimal{neg: x.neg, d: []byte("1"), exp: -100000}, nil
	}
	if err != nil {
		return decimal{}, fmt.Errorf("%w: %q", errDecimal, s)
	}
	// Values beyond the float64 range are infinite.
	if v, _ := strconv.ParseFloat(t, 64); math.IsInf(v, 0) && !x.inf {
		x = decimal{inf: true, neg: x.neg}
	}
	return x, nil
}

func join(ps []Part) string {
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(p.Value)
	}
	return b.String()
}

// result is a rounded number: its value and the ASCII digits shown.
type result struct {
	x      decimal
	ip, fp string
	rm     int // rounding magnitude
}

func rawPrecision(x decimal, minP, maxP int, mode RoundingMode) result {
	if x.isZero() {
		return result{ip: "0", fp: strings.Repeat("0", minP-1), rm: 1 - maxP}
	}
	x.roundAt(x.magnitude()-maxP+1, 1, mode)
	e := x.magnitude()
	r := result{x: x, ip: x.intDigits(), fp: x.fracDigits(), rm: e - maxP + 1}
	if need := minP - 1 - e; need > len(r.fp) {
		r.fp += strings.Repeat("0", need-len(r.fp))
	}
	return r
}

func rawFixed(x decimal, minF, maxF, inc int, mode RoundingMode) result {
	x.roundAt(-maxF, inc, mode)
	r := result{x: x, ip: x.intDigits(), fp: x.fracDigits(), rm: -maxF}
	if len(r.fp) < minF {
		r.fp += strings.Repeat("0", minF-len(r.fp))
	}
	return r
}

func (f *Formatter) round(x decimal) result {
	var r result
	switch f.rt {
	case significantDigits:
		r = rawPrecision(x, f.r.MinimumSignificantDigits, f.r.MaximumSignificantDigits, f.mode)
	case fractionDigits:
		r = rawFixed(x, f.r.MinimumFractionDigits, f.r.MaximumFractionDigits, f.r.RoundingIncrement, f.mode)
	default:
		s := rawPrecision(x, f.r.MinimumSignificantDigits, f.r.MaximumSignificantDigits, f.mode)
		fx := rawFixed(x, f.r.MinimumFractionDigits, f.r.MaximumFractionDigits, f.r.RoundingIncrement, f.mode)
		fixedMore := s.rm > fx.rm
		if (f.rt == morePrecision) == fixedMore {
			r = fx
		} else {
			r = s
		}
	}
	if f.r.TrailingZeroDisplay == "stripIfInteger" && strings.Trim(r.fp, "0") == "" {
		r.fp = ""
	}
	if len(r.ip) < f.r.MinimumIntegerDigits {
		r.ip = strings.Repeat("0", f.r.MinimumIntegerDigits-len(r.ip)) + r.ip
	}
	return r
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// expForMag is ComputeExponentForMagnitude.
func (f *Formatter) expForMag(m int) int {
	switch f.r.Notation {
	case "scientific":
		return m
	case "engineering":
		return floorDiv(m, 3) * 3
	case "compact":
		if len(f.compactMags) > 0 && m > f.compactMags[len(f.compactMags)-1] {
			m = f.compactMags[len(f.compactMags)-1]
		}
		p := f.compactPattern(m, "other")
		if p == nil {
			for _, q := range f.compact[m] {
				p = q
				break
			}
		}
		if p == nil || p.fallback {
			return 0
		}
		return m - (p.zeros - 1)
	}
	return 0
}

// compactPattern returns the compact pattern for magnitude m (clamped
// to the largest available, as ICU does) and plural count, or nil.
func (f *Formatter) compactPattern(m int, count string) *pattern {
	if len(f.compactMags) == 0 || m < 0 {
		return nil
	}
	if last := f.compactMags[len(f.compactMags)-1]; m > last {
		m = last
	}
	ps := f.compact[m]
	if p, ok := ps[count]; ok {
		return p
	}
	return ps["other"]
}

func (f *Formatter) computeExponent(x decimal) int {
	if x.isZero() {
		return 0
	}
	m := x.magnitude()
	e := f.expForMag(m)
	y := x
	y.shift(-e)
	r := f.round(y)
	if r.x.isZero() || r.x.magnitude() == m-e {
		return e
	}
	return f.expForMag(m + 1)
}

func (f *Formatter) localDigits(s string) string {
	if f.digits == nil {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= '0' && c <= '9' {
			b.WriteRune(f.digits[c-'0'])
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (f *Formatter) numberParts(r result, exp int) []Part {
	var out []Part
	ip := r.ip
	p := f.groupPat
	if f.minGroup > 0 && p.primary > 0 && len(ip) >= p.primary+f.minGroup && f.r.Notation != "scientific" && f.r.Notation != "engineering" {
		// Groups are cut from the right, then reversed (prepending
		// each one made huge integers quadratic).
		var groups []string
		rest := ip
		size := p.primary
		for len(rest) > size {
			groups = append(groups, rest[len(rest)-size:])
			rest = rest[:len(rest)-size]
			size = p.second
		}
		groups = append(groups, rest)
		slices.Reverse(groups)
		for i, g := range groups {
			if i > 0 {
				out = append(out, Part{"group", f.sym["group"]})
			}
			out = append(out, Part{"integer", f.localDigits(g)})
		}
	} else {
		out = append(out, Part{"integer", f.localDigits(ip)})
	}
	if r.fp != "" {
		out = append(out, Part{"decimal", f.sym["decimal"]}, Part{"fraction", f.localDigits(r.fp)})
	}
	if f.r.Notation == "scientific" || f.r.Notation == "engineering" {
		out = append(out, Part{"exponentSeparator", f.sym["exponential"]})
		if exp < 0 {
			out = append(out, symParts("exponentMinusSign", f.sym["minusSign"])...)
			exp = -exp
		}
		out = append(out, Part{"exponentInteger", f.localDigits(strconv.Itoa(exp))})
	}
	return out
}

func (f *Formatter) signFor(neg, zero, nan bool) int {
	switch f.r.SignDisplay {
	case "never":
		return 0
	case "always":
		if neg && !nan {
			return -1
		}
		return 1
	case "exceptZero":
		switch {
		case nan || zero:
			return 0
		case neg:
			return -1
		}
		return 1
	case "negative":
		if neg && !zero && !nan {
			return -1
		}
		return 0
	}
	if neg && !nan {
		return -1
	}
	return 0
}

// splitSpace splits s into leading white space (and bidi marks), core
// and trailing white space.
func splitSpace(s string) (lead, core, trail string) {
	sp := func(r rune) bool { return unicode.IsSpace(r) || isBidiMark(r) }
	core = strings.TrimLeftFunc(s, sp)
	lead = s[:len(s)-len(core)]
	t := strings.TrimRightFunc(core, sp)
	trail = core[len(t):]
	return lead, t, trail
}

// textParts types the text of a compact or unit pattern: white space is
// literal, the rest is typ.
func textParts(s, typ string) []Part {
	lead, core, trail := splitSpace(s)
	var out []Part
	if lead != "" {
		out = append(out, Part{"literal", lead})
	}
	if core != "" {
		out = append(out, Part{typ, core})
	}
	if trail != "" {
		out = append(out, Part{"literal", trail})
	}
	return out
}

func (f *Formatter) renderAffix(ts []token, compact bool) []Part {
	var out []Part
	for _, t := range ts {
		switch t.kind {
		case tokLiteral:
			if compact {
				out = append(out, textParts(t.text, "compact")...)
			} else {
				out = append(out, Part{"literal", t.text})
			}
		case tokCurrency:
			v := f.curDisplay
			switch t.n {
			case 2:
				v = f.code
			case 3:
				v = f.curGet(".name")
			}
			out = append(out, symParts("currency", v)...)
		case tokPercent:
			out = append(out, symParts(f.pctType, f.sym["percentSign"])...)
		case tokPerMille:
			out = append(out, symParts(f.pctType, f.sym["perMille"])...)
		case tokMinus:
			out = append(out, symParts("minusSign", f.sym["minusSign"])...)
		case tokPlus:
			out = append(out, symParts("plusSign", f.sym["plusSign"])...)
		case tokApprox:
			out = append(out, symParts("approximatelySign", f.sym["approximatelySign"])...)
		}
	}
	return out
}

func isBidiMark(r rune) bool { return r == '\u200e' || r == '\u200f' || r == '\u061c' }

// symParts types a symbol, with bidi marks around it as literals (as ICU
// reports them).
func symParts(typ, v string) []Part {
	core := strings.TrimLeftFunc(v, isBidiMark)
	lead := v[:len(v)-len(core)]
	t := strings.TrimRightFunc(core, isBidiMark)
	trail := core[len(t):]
	if t == "" {
		return []Part{{typ, v}}
	}
	var out []Part
	if lead != "" {
		out = append(out, Part{"literal", lead})
	}
	out = append(out, Part{typ, t})
	if trail != "" {
		out = append(out, Part{"literal", trail})
	}
	return out
}

// isSZ reports whether r is a symbol or separator (CLDR currencyMatch
// [[:^S:]&[:^Z:]] fails).
func isSZ(r rune) bool { return unicode.IsSymbol(r) || unicode.In(r, unicode.Z) }

// currencySpacing inserts CLDR currencySpacing between a currency that
// ends (or starts) with a letter and an adjacent digit.
func (f *Formatter) currencySpacing(ps []Part) []Part {
	ins := f.nuGet("cur", "currencySpacing.beforeCurrency.insertBetween")
	if ins == "" {
		return ps
	}
	out := make([]Part, 0, len(ps)+1)
	for i, p := range ps {
		if p.Type == "currency" && p.Value != "" && i > 0 {
			prev := ps[i-1].Value
			lr, _ := utf8.DecodeLastRuneInString(prev)
			fr, _ := utf8.DecodeRuneInString(p.Value)
			if unicode.IsDigit(lr) && !isSZ(fr) {
				out = append(out, Part{"literal", ins})
			}
		}
		out = append(out, p)
		if p.Type == "currency" && p.Value != "" && i+1 < len(ps) {
			next := ps[i+1].Value
			fr, _ := utf8.DecodeRuneInString(next)
			lr, _ := utf8.DecodeLastRuneInString(p.Value)
			if unicode.IsDigit(fr) && !isSZ(lr) {
				out = append(out, Part{"literal", ins})
			}
		}
	}
	return out
}

// category is the plural category of a rounded number. Like ICU,
// compact patterns are chosen by the scaled number, without exponent.
func (f *Formatter) category(r result, _ int) plural.Category {
	s := r.ip
	if r.fp != "" {
		s += "." + r.fp
	}
	o, err := plural.ParseOperands(s)
	if err != nil {
		return plural.Other
	}
	return f.rules.Select(o)
}

func (f *Formatter) parts(x decimal) []Part { return f.single(f.layers(x, false)) }

// layers is a formatted number taken apart as ICU's range formatter sees
// it: the number itself (with any exponent, ICU's inner modifier), the
// affixes around it (sign, currency, percent and compact text: the middle
// modifier) and the unit or currency-name pattern around both (the outer
// modifier).
type layers struct {
	num      []Part
	inner    bool // num ends in an exponent
	pre, suf []Part
	outer    bool            // a unit or currency-name pattern applies
	cat      plural.Category // its plural form
	// What the number rounded to, for telling equal numbers apart.
	neg, nan, inf bool
	shown         result
	exp           int
}

func (f *Formatter) layers(x decimal, approx bool) layers {
	var L layers
	// r is the shown number; pr is the unscaled value rounded the same
	// way, which ICU uses to pick unit and currency name plurals.
	var r, pr result
	exp := 0
	zero := false
	var cpat *pattern
	switch {
	case x.nan:
		L.num = []Part{{"nan", f.sym["nan"]}}
	case x.inf:
		L.num = []Part{{"infinity", f.sym["infinity"]}}
	default:
		if f.r.Style == "percent" {
			x.shift(2)
		}
		pr = f.round(x)
		if f.r.Notation != "standard" {
			exp = f.computeExponent(x)
			x.shift(-exp)
			r = f.round(x)
		} else {
			r = pr
		}
		zero = r.x.isZero()
		L.num = f.numberParts(r, exp)
		if f.compact != nil && !zero {
			mag := exp + r.x.magnitude()
			count := f.category(r, exp).String()
			if r.ip == "1" && r.fp == "" {
				// Explicit "1" form (fr "mille"), else the category.
				if p := f.compactPattern(mag, "1"); p != nil && p != f.compactPattern(mag, "other") {
					count = "1"
				}
			}
			cpat = f.compactPattern(mag, count)
			if cpat != nil && cpat.fallback {
				cpat = nil
			}
			if cpat != nil && cpat.noNumber {
				L.num = nil
			}
		}
	}
	L.inner = f.r.Notation == "scientific" || f.r.Notation == "engineering"
	L.neg, L.nan, L.inf, L.shown, L.exp = x.neg, x.nan, x.inf, r, exp
	sign := f.signFor(x.neg, zero, x.nan)
	holder := f.holder
	if cpat != nil && f.compactOuter {
		holder = cpat
	}
	pre, suf := holder.affixes(sign, approx)
	isCompact := holder == cpat
	L.pre, L.suf = f.renderAffix(pre, isCompact), f.renderAffix(suf, isCompact)
	if cpat != nil && !f.compactOuter {
		cp, cs := cpat.affixes(0, false)
		L.pre = append(L.pre, f.renderAffix(cp, true)...)
		L.suf = append(f.renderAffix(cs, true), L.suf...)
	}
	if f.unit != "" || f.r.Style == "currency" && f.r.CurrencyDisplay == "name" {
		L.outer, L.cat = true, f.category(pr, 0)
	}
	return L
}

// middle puts the affixes around inside.
func (f *Formatter) middle(pre, inside, suf []Part) []Part {
	out := make([]Part, 0, len(pre)+len(inside)+len(suf))
	out = append(append(append(out, pre...), inside...), suf...)
	if f.r.Style == "currency" && f.r.CurrencyDisplay != "name" {
		out = f.currencySpacing(out)
	}
	return out
}

// outer puts the unit or currency-name pattern of plural form cat around
// inside.
func (f *Formatter) outer(cat plural.Category, inside []Part) []Part {
	if f.unit != "" {
		return f.wrap(f.unitPattern(cat), inside, nil, "unit")
	}
	// ICU reads these from its currency data, which is not per numbering
	// system: use latn's.
	pat, ok := numbersData.Get(f.loc, "cur.latn.unitPattern-count-"+cat.String())
	if !ok {
		pat, _ = numbersData.Get(f.loc, "cur.latn.unitPattern-count-other")
	}
	name := f.curGet(".name."+cat.String(), ".name.other", ".name")
	return f.wrap(pat, inside, []Part{{"currency", name}}, "literal")
}

// single assembles one number.
func (f *Formatter) single(L layers) []Part {
	out := f.middle(L.pre, L.num, L.suf)
	if L.outer {
		out = f.outer(L.cat, out)
	}
	return mergeLiterals(out)
}

func mergeLiterals(ps []Part) []Part {
	out := ps[:0]
	for _, p := range ps {
		if p.Value == "" {
			continue
		}
		if n := len(out); n > 0 && p.Type == "literal" && out[n-1].Type == "literal" {
			out[n-1].Value += p.Value
			continue
		}
		out = append(out, p)
	}
	return out
}

// wrap substitutes parts into a {0}/{1} pattern; other text gets typ
// (with surrounding white space literal).
func (f *Formatter) wrap(pat string, p0, p1 []Part, typ string) []Part {
	var out []Part
	for pat != "" {
		i := strings.IndexByte(pat, '{')
		if i < 0 || i+2 >= len(pat) || pat[i+2] != '}' || (pat[i+1] != '0' && pat[i+1] != '1') {
			out = append(out, textParts(pat, typ)...)
			break
		}
		if i > 0 {
			out = append(out, textParts(pat[:i], typ)...)
		}
		if pat[i+1] == '0' {
			out = append(out, p0...)
		} else {
			out = append(out, p1...)
		}
		pat = pat[i+3:]
	}
	return out
}

func (f *Formatter) unitGet(width, unit, count string) string {
	if v, ok := f.names.unit.Get(f.loc, width+"."+unit+"."+count); ok {
		return v
	}
	v, _ := f.names.unit.Get(f.loc, width+"."+unit+".other")
	return v
}

// unitPattern returns the "{0} unit" pattern for the plural category,
// composing X-per-Y units as CLDR describes.
func (f *Formatter) unitPattern(cat plural.Category) string {
	width, unit := f.unitWidth, f.unit
	count := cat.String()
	if v := f.unitGet(width, unit, count); v != "" {
		return v
	}
	num, den, ok := strings.Cut(unit, "-per-")
	if !ok {
		return "{0} " + unit
	}
	np := f.unitGet(width, num, count)
	if np == "" {
		np = "{0} " + num
	}
	if per, ok := f.names.unit.Get(f.loc, width+"."+den+".per"); ok {
		return strings.Replace(per, "{0}", np, 1)
	}
	dp := f.unitGet(width, den, "one")
	dp = strings.TrimSpace(strings.Replace(dp, "{0}", "", 1))
	comp, _ := f.names.unit.Get(f.loc, width+".per")
	if comp == "" {
		comp = "{0}/{1}"
	}
	return strings.Replace(strings.Replace(comp, "{1}", dp, 1), "{0}", np, 1)
}

// icuRules returns the cardinal rules ICU's NumberFormat uses for loc: its
// CLDR rules, or root's ("other" only) for a locale without any (agq,
// yrl), not the en rules plural.Cardinal gives such a locale (#104).
func icuRules(loc string) *plural.Rules {
	if !icuhook.HasPluralRules(loc) {
		return &plural.Rules{}
	}
	return plural.Cardinal(loc)
}

// icuRange is plural.Range for loc as ICU's NumberRangeFormatter does it:
// Other for a locale without CLDR plural rules, as in icuRules.
func icuRange(loc string, start, end plural.Category) plural.Category {
	if !icuhook.HasPluralRules(loc) {
		return plural.Other
	}
	return plural.Range(loc, start, end)
}
