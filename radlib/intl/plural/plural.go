// Package plural selects CLDR plural categories (UTS #35 Part 3 "Language
// Plural Rules"), cardinal and ordinal, from a number's decimal form, and
// resolves plural ranges. Data is CLDR 48.2.
//
// A locale CLDR has no plural rules for ("zz", "und", "agq") uses en's
// rules, as Intl.PluralRules resolves it to en-US; so does a string that
// is not a locale. Which locales have rules goes by cardinal rules: one
// with cardinal rules and no ordinal ones ("haw") gets root's ordinals,
// which select Other for every number, as in Intl.PluralRules.
//
// # Quick start
//
//	r := plural.Cardinal("pl")
//	for _, n := range []string{"1", "2", "5"} {
//		fmt.Println(n, r.SelectString(n))
//	}
//	// 1 one, 2 few, 5 many
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package plural

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"strconv"
	"strings"
	"sync"

	"git.radon.win/radon/radlib-go/v2/intl/internal/icuhook"
	intllocale "git.radon.win/radon/radlib-go/v2/intl/locale"
)

func init() {
	icuhook.HasPluralRules = func(locale string) bool {
		loadData()
		_, ok := resolve(locale)
		return ok
	}
}

//go:embed data/plurals.txt.gz
var dataGz []byte

// Category is a plural category.
type Category uint8

const (
	// Other is the general category, used when no other rule matches. It
	// is the zero value.
	Other Category = iota
	// Zero is the CLDR category "zero".
	Zero
	// One is the CLDR category "one".
	One
	// Two is the CLDR category "two".
	Two
	// Few is the CLDR category "few".
	Few
	// Many is the CLDR category "many".
	Many
)

var catNames = [...]string{"other", "zero", "one", "two", "few", "many"}

// String returns the CLDR name of the category ("one", "other", ...).
func (c Category) String() string { return catNames[c] }

// ParseCategory parses "zero", "one", ... "other".
func ParseCategory(s string) (Category, bool) {
	for i, n := range catNames {
		if n == s {
			return Category(i), true
		}
	}
	return Other, false
}

// Operands are the plural operands of a decimal number (UTS #35 Part 3,
// section 5.1.1).
type Operands struct {
	// I is the integer part; IHuge is set when it did not fit, in which
	// case I holds its last 18 digits, as ICU's DecimalQuantity does for
	// the i operand (so pt selects "one" for 1e21, as in ICU). The n
	// operand of a huge number matches no range.
	I     uint64
	IHuge bool
	V     int    // visible fraction digits, with trailing zeros
	W     int    // visible fraction digits, without trailing zeros
	F     uint64 // fraction digits as an integer, with trailing zeros
	T     uint64 // F without trailing zeros
	E     int    // compact decimal exponent (c/e)
}

// ErrNumber reports a string that is not a plain decimal number.
var ErrNumber = errors.New("plural: invalid number")

// ParseOperands reads a decimal string such as "1", "-1.50", "1.2c3" or
// "1e6" (c and e give the compact exponent and shift the digits, as in
// CLDR samples). One leading sign is allowed and ignored. The integer
// part must have a digit and the exponent must be 0 to 30 in plain
// digits; anything else gives ErrNumber.
func ParseOperands(s string) (Operands, error) {
	var o Operands
	if s != "" && (s[0] == '-' || s[0] == '+') {
		s = s[1:]
	}
	if k := strings.IndexAny(s, "ce"); k >= 0 {
		// The mantissa is checked before the shift, which would turn
		// "e5" into "00000" and ".5e1" into "5".
		ip, fp, _ := strings.Cut(s[:k], ".")
		exp := s[k+1:]
		if ip == "" || !digits(ip) || !digits(fp) || exp == "" || !digits(exp) {
			return o, ErrNumber
		}
		e, err := strconv.Atoi(exp)
		if err != nil || e > 30 {
			return o, ErrNumber
		}
		o.E = e
		s = shift(s[:k], e)
	}
	ip, fp, _ := strings.Cut(s, ".")
	if ip == "" || !digits(ip) || !digits(fp) {
		return o, ErrNumber
	}
	ip = strings.TrimLeft(ip, "0")
	if len(ip) > 18 {
		o.IHuge = true
		v, _ := strconv.ParseUint(ip[len(ip)-18:], 10, 64)
		o.I = v
	} else if ip != "" {
		o.I, _ = strconv.ParseUint(ip, 10, 64)
	}
	o.V = len(fp)
	tf := strings.TrimRight(fp, "0")
	o.W = len(tf)
	if len(fp) > 18 {
		fp = fp[:18] // values that long never decide a rule
		if len(tf) > 18 {
			tf = tf[:18]
		}
	}
	if fp != "" {
		o.F, _ = strconv.ParseUint(fp, 10, 64)
	}
	if tf != "" {
		o.T, _ = strconv.ParseUint(tf, 10, 64)
	}
	return o, nil
}

func digits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// shift moves the decimal point of s right by e places.
func shift(s string, e int) string {
	ip, fp, _ := strings.Cut(s, ".")
	for e > 0 {
		if fp != "" {
			ip += fp[:1]
			fp = fp[1:]
		} else {
			ip += "0"
		}
		e--
	}
	if fp == "" {
		return ip
	}
	return ip + "." + fp
}

// FromInt returns the operands of an integer.
func FromInt(n int64) Operands {
	if n < 0 {
		n = -n
	}
	return Operands{I: uint64(n)}
}

// value returns operand name's value as an integer, and whether the
// number is an integer for "n" (n has a fraction otherwise).
func (o Operands) value(op byte) (v uint64, integral, huge bool) {
	switch op {
	case 'i':
		return o.I, true, false
	case 'n':
		return o.I, o.T == 0, o.IHuge
	case 'v':
		return uint64(o.V), true, false
	case 'w':
		return uint64(o.W), true, false
	case 'f':
		return o.F, true, false
	case 't':
		return o.T, true, false
	case 'c', 'e':
		return uint64(o.E), true, false
	}
	return 0, false, false
}

type rangeVal struct{ lo, hi uint64 }

type relation struct {
	op     byte
	mod    uint64
	negate bool
	ranges []rangeVal
}

type rule struct {
	cat Category
	or  [][]relation // OR of ANDs
}

func (r relation) eval(o Operands) bool {
	v, integral, huge := o.value(r.op)
	if r.mod != 0 {
		v %= r.mod
	} else if huge {
		// Compared without a modulus, a huge integer matches no range.
		return r.negate
	}
	in := false
	if integral {
		for _, rg := range r.ranges {
			if v >= rg.lo && v <= rg.hi {
				in = true
				break
			}
		}
	}
	return in != r.negate
}

func (r rule) eval(o Operands) bool {
	if len(r.or) == 0 {
		return true // "other"
	}
	for _, and := range r.or {
		ok := true
		for _, rel := range and {
			if !rel.eval(o) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// parseRule parses the condition of a CLDR rule (samples removed).
func parseRule(s string) ([][]relation, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	var or [][]relation
	for _, andPart := range strings.Split(s, " or ") {
		var and []relation
		for _, relPart := range strings.Split(andPart, " and ") {
			rel, err := parseRelation(strings.TrimSpace(relPart))
			if err != nil {
				return nil, err
			}
			and = append(and, rel)
		}
		or = append(or, and)
	}
	return or, nil
}

func parseRelation(s string) (relation, error) {
	var r relation
	var lhs, rhs string
	if i := strings.Index(s, "!="); i >= 0 {
		lhs, rhs, r.negate = s[:i], s[i+2:], true
	} else if i := strings.Index(s, "="); i >= 0 {
		lhs, rhs = s[:i], s[i+1:]
	} else {
		return r, errors.New("plural: bad relation " + s)
	}
	lhs = strings.TrimSpace(lhs)
	if op, mod, ok := strings.Cut(lhs, "%"); ok {
		m, err := strconv.ParseUint(strings.TrimSpace(mod), 10, 64)
		if err != nil || m == 0 {
			return r, errors.New("plural: bad modulus in " + s)
		}
		r.mod = m
		lhs = strings.TrimSpace(op)
	}
	if len(lhs) != 1 || !strings.Contains("niftvwce", lhs) {
		return r, errors.New("plural: bad operand in " + s)
	}
	r.op = lhs[0]
	for _, part := range strings.Split(rhs, ",") {
		part = strings.TrimSpace(part)
		lo, hi, isRange := strings.Cut(part, "..")
		a, err := strconv.ParseUint(lo, 10, 64)
		if err != nil {
			return r, errors.New("plural: bad value in " + s)
		}
		b := a
		if isRange {
			if b, err = strconv.ParseUint(hi, 10, 64); err != nil || b < a {
				return r, errors.New("plural: bad range in " + s)
			}
		}
		r.ranges = append(r.ranges, rangeVal{a, b})
	}
	return r, nil
}

// Rules are the plural rules of one locale and type. The zero Rules
// select Other for every number, as CLDR's root rules do. Cardinal and
// Ordinal return Rules shared by every caller; they are read-only and
// safe for concurrent use.
type Rules struct {
	rules   []rule              // evaluated in order; "other" last
	samples map[Category]string // CLDR sample strings by category
}

// Sample returns CLDR's sample string for category c, such as
// "@integer 1" or "@integer 0, 2~16, 100, 1000, … @decimal 0.0~1.5, …",
// or "" when the rules have no samples for c.
func (r *Rules) Sample(c Category) string { return r.samples[c] }

// Select returns the category of a number.
func (r *Rules) Select(o Operands) Category {
	for _, ru := range r.rules {
		if ru.eval(o) {
			return ru.cat
		}
	}
	return Other
}

// SelectString parses a decimal string and returns its category, or
// Other for an unparseable string.
func (r *Rules) SelectString(s string) Category {
	o, err := ParseOperands(s)
	if err != nil {
		return Other
	}
	return r.Select(o)
}

// Categories returns the categories the locale uses, in CLDR order
// (zero, one, two, few, many, other).
func (r *Rules) Categories() []Category {
	var out []Category
	for _, c := range []Category{Zero, One, Two, Few, Many, Other} {
		for _, ru := range r.rules {
			if ru.cat == c {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

var db struct {
	once     sync.Once
	cardinal map[string]*Rules
	ordinal  map[string]*Rules
	ranges   map[string]map[[2]Category]Category
	err      error
}

func loadData() {
	db.once.Do(func() {
		db.cardinal = map[string]*Rules{}
		db.ordinal = map[string]*Rules{}
		db.ranges = map[string]map[[2]Category]Category{}
		zr, err := gzip.NewReader(bytes.NewReader(dataGz))
		if err != nil {
			db.err = err
			return
		}
		sc := bufio.NewScanner(zr)
		for sc.Scan() {
			f := strings.Split(sc.Text(), "\t")
			if len(f) < 4 {
				continue
			}
			switch f[0] {
			case "C", "O":
				m := db.cardinal
				if f[0] == "O" {
					m = db.ordinal
				}
				rs := m[f[1]]
				if rs == nil {
					rs = &Rules{samples: map[Category]string{}}
					m[f[1]] = rs
				}
				cat, _ := ParseCategory(f[2])
				cond, samples, _ := strings.Cut(f[3], "@")
				if samples != "" {
					rs.samples[cat] = "@" + samples
				}
				or, err := parseRule(cond)
				if err != nil {
					db.err = err
					return
				}
				rs.rules = append(rs.rules, rule{cat, or})
			case "R":
				if len(f) < 5 {
					continue
				}
				a, _ := ParseCategory(f[2])
				b, _ := ParseCategory(f[3])
				c, _ := ParseCategory(f[4])
				if db.ranges[f[1]] == nil {
					db.ranges[f[1]] = map[[2]Category]Category{}
				}
				db.ranges[f[1]][[2]Category{a, b}] = c
			}
		}
		// "other" is evaluated last.
		for _, m := range []map[string]*Rules{db.cardinal, db.ordinal} {
			for _, rs := range m {
				for i, ru := range rs.rules {
					if ru.cat == Other {
						rs.rules = append(append(rs.rules[:i:i], rs.rules[i+1:]...), ru)
						break
					}
				}
			}
		}
	})
}

// lookup finds data for a locale: the base name, then shorter prefixes,
// then the language, then root. When nothing matches as written, the tag is
// canonicalized (case, and deprecated codes such as iw for he) and tried
// again, so "EN-us" and "iw" find what "en-US" and "he" do.
func lookup[T any](m map[string]T, locale string) (T, bool) {
	l := strings.ReplaceAll(locale, "_", "-")
	if v, ok := lookupChain(m, l); ok {
		return v, true
	}
	if c, err := intllocale.Canonicalize(l); err == nil && c != l {
		if v, ok := lookupChain(m, c); ok {
			return v, true
		}
	}
	v, ok := m["root"]
	return v, ok
}

// fallbackLocale is the locale whose rules a locale with no cardinal
// rules of its own uses: Intl.PluralRules makes only locales with CLDR
// plural rules available and resolves any other to the default locale,
// en-US (Node 22: zz, und and agq give en's "one" and "other").
const fallbackLocale = "en"

// resolve returns locale and true when the data has cardinal rules for it
// (or a prefix or its canonical form), and fallbackLocale and false
// otherwise. Ordinal and range lookups go by the same test, as V8's
// availability does: haw has cardinal rules but no ordinal ones and keeps
// root's ordinals. The data's root entry ("und") does not count: Intl
// gives en-US for und.
func resolve(locale string) (string, bool) {
	l := strings.ReplaceAll(locale, "_", "-")
	if hasRules(l) {
		return locale, true
	}
	if c, err := intllocale.Canonicalize(l); err == nil && c != l && hasRules(c) {
		return locale, true
	}
	return fallbackLocale, false
}

// hasRules reports whether l or a prefix of it, other than und, has
// cardinal rules.
func hasRules(l string) bool {
	for l != "" && l != "und" && !strings.HasPrefix(l, "und-") {
		if _, ok := db.cardinal[l]; ok {
			return true
		}
		i := strings.LastIndexByte(l, '-')
		if i < 0 {
			break
		}
		l = l[:i]
	}
	return false
}

func lookupChain[T any](m map[string]T, l string) (T, bool) {
	for l != "" {
		if v, ok := m[l]; ok {
			return v, true
		}
		i := strings.LastIndexByte(l, '-')
		if i < 0 {
			break
		}
		l = l[:i]
	}
	var zero T
	return zero, false
}

var otherOnly = &Rules{rules: []rule{{cat: Other}}}

// Cardinal returns the cardinal rules ("1 file, 2 files") for a locale
// base name such as "en" or "pt-PT". A locale with no CLDR plural rules
// ("zz", "und", "agq") gets en's, as Intl.PluralRules resolves it to
// en-US.
func Cardinal(locale string) *Rules {
	loadData()
	loc, _ := resolve(locale)
	if r, ok := lookup(db.cardinal, loc); ok {
		return r
	}
	return otherOnly
}

// Ordinal returns the ordinal rules ("1st, 2nd") for a locale. A locale
// with no CLDR cardinal rules gets en's ordinals, as in Cardinal; one with
// cardinal rules but no ordinal ones (haw) gets root's, which are "other"
// only, as in Intl.PluralRules.
func Ordinal(locale string) *Rules {
	loadData()
	loc, _ := resolve(locale)
	if r, ok := lookup(db.ordinal, loc); ok {
		return r
	}
	return otherOnly
}

// Range returns the category of a range whose ends have categories start
// and end (CLDR pluralRanges), as Intl.PluralRules.selectRange does. A
// pair the data does not list gives Other, as in ICU. A locale with no
// CLDR cardinal rules uses en's ranges, as in Cardinal.
func Range(locale string, start, end Category) Category {
	loadData()
	loc, _ := resolve(locale)
	if m, ok := lookup(db.ranges, loc); ok {
		if c, ok := m[[2]Category{start, end}]; ok {
			return c
		}
	}
	return Other
}
