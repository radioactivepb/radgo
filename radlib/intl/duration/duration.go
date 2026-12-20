// Package duration formats durations for a locale as ECMA-402
// Intl.DurationFormat does ("1 hr, 2 min and 3 sec", "1:02:03"), built on
// intl/number (unit formatting) and intl/list (unit lists), with the
// digital-style separator from CLDR's time separator symbol.
//
// The algorithm is the ECMA-402 text (PartitionDurationFormatPattern and
// friends). Like V8 and JavaScriptCore, digital hours are never padded to
// two digits, whatever the locale's hours pattern says.
//
// A locale is available when Intl.NumberFormat's is (see intl/number), as
// V8 decides for Intl.DurationFormat. Any other locale formats as "en-US"
// and drops its -u- keywords, as Intl does when it falls back to its
// default locale (en-US in Node with no LANG set): "zz-QQ", "und", "jbo",
// "lag". A partial match ("fr-QQ") uses its language's data. Unit lists
// use the resolved locale's ICU list patterns, or root's where ICU has
// none ("bo"), as ICU's ListFormatter does, not Intl.ListFormat's en-US.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package duration

import (
	_ "embed"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"sync"

	"git.radon.win/radon/radlib-go/v2/intl/internal/cldrdata"
	"git.radon.win/radon/radlib-go/v2/intl/internal/icuhook"
	_ "git.radon.win/radon/radlib-go/v2/intl/list" // sets icuhook.NewList
	"git.radon.win/radon/radlib-go/v2/intl/locale"
	"git.radon.win/radon/radlib-go/v2/intl/number"
)

//go:generate go run gen.go -cldr /tmp/cldr

//go:embed data/sep.txt.gz
var sepGz []byte

var sepData = cldrdata.NewService(sepGz, cldrdata.NumberElements)

// Errors. ErrOption and ErrDuration correspond to JavaScript RangeErrors.
var (
	ErrOption   = errors.New("duration: invalid option")
	ErrDuration = errors.New("duration: invalid duration")
)

// Unit holds the style and display options of one unit. Empty strings
// select the defaults.
//
// Style is "long", "short" or "narrow"; hours, minutes and seconds also
// take "numeric" and "2-digit"; milliseconds, microseconds and
// nanoseconds also take "numeric". Display is "auto" or "always".
type Unit struct{ Style, Display string }

// Options mirror the options bag of Intl.DurationFormat.
type Options struct {
	Style           string // "short" (default), "long", "narrow", "digital"
	NumberingSystem string

	Years, Months, Weeks, Days, Hours, Minutes, Seconds Unit
	Milliseconds, Microseconds, Nanoseconds             Unit

	// FractionalDigits is 0 to 9; nil means unset.
	FractionalDigits *int
}

// Int returns a pointer to n, for FractionalDigits.
func Int(n int) *int { return &n }

// Duration is a duration as Intl.DurationFormat reads it: ten integral
// field values, all of one sign, as JavaScript numbers. Years, months
// and weeks must be below 2^32 in magnitude and the time fields must sum
// to less than 2^53 seconds.
type Duration struct {
	Years, Months, Weeks, Days, Hours, Minutes, Seconds float64
	Milliseconds, Microseconds, Nanoseconds             float64
}

// Part is one piece of output. Type is "literal" or a NumberFormat part
// type ("integer", "decimal", "fraction", "minusSign", "unit", ...). Unit
// is the singular unit ("hour") a number or unit part belongs to, empty
// for literals.
type Part struct{ Type, Value, Unit string }

// Resolved holds the options a Formatter uses, like resolvedOptions() in
// JavaScript. Units whose style is fractional report "numeric";
// FractionalDigits is -1 when unset.
type Resolved struct {
	Locale, NumberingSystem, Style                      string
	Years, Months, Weeks, Days, Hours, Minutes, Seconds Unit
	Milliseconds, Microseconds, Nanoseconds             Unit
	FractionalDigits                                    int
}

// Unit indexes, in table order.
const (
	uYears = iota
	uMonths
	uWeeks
	uDays
	uHours
	uMinutes
	uSeconds
	uMillis
	uMicros
	uNanos
	numUnits
)

var unitNames = [numUnits]string{"years", "months", "weeks", "days", "hours", "minutes", "seconds", "milliseconds", "microseconds", "nanoseconds"}
var nfUnits = [numUnits]string{"year", "month", "week", "day", "hour", "minute", "second", "millisecond", "microsecond", "nanosecond"}

type unitOpt struct{ style, display string }

// Formatter formats durations with fixed options. It is safe for
// concurrent use.
type Formatter struct {
	loc, nu, style string
	units          [numUnits]unitOpt
	fracDigits     int // -1 unset
	sep            string
	nfs            sync.Map // string -> *number.Formatter
	lf             func([]string) []icuhook.Part
}

func pick(name, v, def string, allowed ...string) (string, error) {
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

// New returns a Formatter for a BCP 47 locale tag.
func New(tag string, o Options) (*Formatter, error) {
	t, err := locale.Parse(tag)
	if err != nil {
		return nil, err
	}
	// The fallback is decided here from sepData, but f.loc below comes
	// from number.New's own fallback. They agree because both stores
	// hold the same CLDR locales and both take NumberFormat's available
	// locales (cldrdata.NumberElements); keep them in step.
	t, ok := sepData.Fallback(t)
	if !ok {
		tag = cldrdata.DefaultLocale
	}
	base, err := number.New(tag, number.Options{NumberingSystem: o.NumberingSystem})
	if err != nil {
		return nil, err
	}
	br := base.Resolved()
	f := &Formatter{loc: br.Locale, nu: br.NumberingSystem, fracDigits: -1}
	if f.style, err = pick("style", o.Style, "short", "long", "short", "narrow", "digital"); err != nil {
		return nil, err
	}
	// V8's choice: the locale's time separator symbol when it is one of
	// three characters, else a colon.
	f.sep = ":"
	if s, ok := sepData.Get(sepData.Resolve(t), f.nu); ok && (s == "." || s == "\uff1a" || s == "\u066b") {
		f.sep = s
	}
	given := [numUnits]Unit{o.Years, o.Months, o.Weeks, o.Days, o.Hours, o.Minutes, o.Seconds, o.Milliseconds, o.Microseconds, o.Nanoseconds}
	prev := ""
	for i := 0; i < numUnits; i++ {
		styles := []string{"long", "short", "narrow"}
		if i >= uHours {
			styles = append(styles, "numeric")
		}
		if i >= uHours && i <= uSeconds {
			styles = append(styles, "2-digit")
		}
		// GetDurationUnitOptions.
		st, err := pick(unitNames[i], given[i].Style, "", styles...)
		if err != nil {
			return nil, err
		}
		dispDefault := "always"
		if st == "" {
			switch {
			case f.style == "digital":
				st = "numeric"
				if i < uHours || i > uSeconds {
					dispDefault = "auto"
				}
			case prev == "fractional" || prev == "numeric" || prev == "2-digit":
				st = "numeric"
				if i != uMinutes && i != uSeconds {
					dispDefault = "auto"
				}
			default:
				st = f.style
				dispDefault = "auto"
			}
			if st == "numeric" && i < uHours {
				// Years to days have no numeric style; only digital
				// reaches here and the digital default is short.
				st = "short"
			}
		}
		if st == "numeric" && i >= uMillis {
			st = "fractional"
			dispDefault = "auto"
		}
		disp, err := pick(unitNames[i]+"Display", given[i].Display, dispDefault, "auto", "always")
		if err != nil {
			return nil, err
		}
		if disp == "always" && st == "fractional" ||
			prev == "fractional" && st != "fractional" ||
			(prev == "numeric" || prev == "2-digit") && st != "fractional" && st != "numeric" && st != "2-digit" {
			return nil, fmt.Errorf("%w: %s style %q after %q", ErrOption, unitNames[i], st, prev)
		}
		if (i == uMinutes || i == uSeconds) && (prev == "numeric" || prev == "2-digit") {
			st = "2-digit"
		}
		f.units[i] = unitOpt{st, disp}
		if i >= uHours && i <= uMicros {
			prev = st
		}
	}
	if o.FractionalDigits != nil {
		if *o.FractionalDigits < 0 || *o.FractionalDigits > 9 {
			return nil, fmt.Errorf("%w: fractionalDigits %d", ErrOption, *o.FractionalDigits)
		}
		f.fracDigits = *o.FractionalDigits
	}
	ls := f.style
	if ls == "digital" {
		ls = "short"
	}
	// ICU's ListFormatter for the locale DurationFormat resolved, not
	// list.New: bo has no ICU list patterns, and its durations join with
	// root's rather than en-US's (#107).
	if f.lf, err = icuhook.NewList(tag, "unit", ls); err != nil {
		return nil, err
	}
	return f, nil
}

// Resolved returns the options in effect.
func (f *Formatter) Resolved() Resolved {
	r := Resolved{Locale: f.loc, NumberingSystem: f.nu, Style: f.style, FractionalDigits: f.fracDigits}
	u := func(i int) Unit {
		s := f.units[i].style
		if s == "fractional" {
			s = "numeric"
		}
		return Unit{s, f.units[i].display}
	}
	r.Years, r.Months, r.Weeks, r.Days, r.Hours = u(0), u(1), u(2), u(3), u(4)
	r.Minutes, r.Seconds, r.Milliseconds, r.Microseconds, r.Nanoseconds = u(5), u(6), u(7), u(8), u(9)
	return r
}

// Locale returns the resolved locale: "en-US" for a locale that is not
// available (see the package doc).
func (f *Formatter) Locale() string { return f.loc }

// rec is a validated duration: exact field values.
type rec [numUnits]*big.Int

var two53 = new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), 53))

// toRec is ToDurationRecord's validation (IsValidDuration).
func (d Duration) toRec() (rec, int, error) {
	vals := [numUnits]float64{d.Years, d.Months, d.Weeks, d.Days, d.Hours, d.Minutes, d.Seconds, d.Milliseconds, d.Microseconds, d.Nanoseconds}
	var r rec
	sign := 0
	for i, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) {
			return r, 0, fmt.Errorf("%w: %s is not an integer", ErrDuration, unitNames[i])
		}
		s := 0
		if v < 0 {
			s = -1
		} else if v > 0 {
			s = 1
		}
		if s != 0 {
			if sign != 0 && sign != s {
				return r, 0, fmt.Errorf("%w: mixed signs", ErrDuration)
			}
			sign = s
		}
		r[i], _ = big.NewFloat(v).Int(nil)
	}
	lim := new(big.Int).Lsh(big.NewInt(1), 32)
	for i := uYears; i <= uWeeks; i++ {
		if new(big.Int).Abs(r[i]).Cmp(lim) >= 0 {
			return r, 0, fmt.Errorf("%w: %s out of range", ErrDuration, unitNames[i])
		}
	}
	// days*86400 + hours*3600 + minutes*60 + seconds + ms/1e3 + us/1e6 + ns/1e9
	ns := new(big.Int)
	for i, m := range [...]int64{86400e9, 3600e9, 60e9, 1e9, 1e6, 1e3, 1} {
		ns.Add(ns, new(big.Int).Mul(r[uDays+i], big.NewInt(m)))
	}
	n := new(big.Rat).SetFrac(ns, big.NewInt(1e9))
	if n.Abs(n).Cmp(two53) >= 0 {
		return r, 0, fmt.Errorf("%w: too large", ErrDuration)
	}
	return r, sign, nil
}

// Format formats a duration.
func (f *Formatter) Format(d Duration) (string, error) {
	ps, err := f.FormatToParts(d)
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(p.Value)
	}
	return b.String(), err
}

func (f *Formatter) nf(o number.Options) *number.Formatter {
	o.NumberingSystem = f.nu
	key := fmt.Sprintf("%s|%s|%s|%s|%d|%s|%s|%v|%v", o.Style, o.Unit, o.UnitDisplay, o.SignDisplay, o.MinimumIntegerDigits, o.UseGrouping, o.RoundingMode, ptr(o.MinimumFractionDigits), ptr(o.MaximumFractionDigits))
	if v, ok := f.nfs.Load(key); ok {
		return v.(*number.Formatter)
	}
	nf, err := number.New(f.loc, o)
	if err != nil {
		panic(err) // options are built here; invalid ones are a bug
	}
	f.nfs.Store(key, nf)
	return nf
}

func ptr(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

var ten = big.NewInt(10)

func pow10(n int) *big.Int { return new(big.Int).Exp(ten, big.NewInt(int64(n)), nil) }

// decimal renders v + sum(fracs[i] / 1000^(i+1)) as an exact decimal
// string; negZero shows a zero as "-0".
func decimal(v *big.Int, fracs []*big.Int, negZero bool) string {
	n := len(fracs)
	N := new(big.Int).Mul(v, pow10(3*n))
	for i, x := range fracs {
		N.Add(N, new(big.Int).Mul(x, pow10(3*(n-1-i))))
	}
	if N.Sign() == 0 {
		if negZero {
			return "-0"
		}
		return "0"
	}
	s := new(big.Int).Abs(N).String()
	if sc := 3 * n; sc > 0 {
		for len(s) <= sc {
			s = "0" + s
		}
		s = s[:len(s)-sc] + "." + s[len(s)-sc:]
	}
	if N.Sign() < 0 {
		s = "-" + s
	}
	return s
}

// fractional returns the values of the units with fractional style, in
// order (ComputeFractionalDigits).
func (f *Formatter) fractional(r rec) []*big.Int {
	var fr []*big.Int
	for i := uMillis; i < numUnits; i++ {
		if f.units[i].style == "fractional" {
			fr = append(fr, r[i])
		}
	}
	return fr
}

func (f *Formatter) fracOptions(o *number.Options) {
	if f.fracDigits < 0 {
		o.MinimumFractionDigits, o.MaximumFractionDigits = number.Int(0), number.Int(9)
	} else {
		o.MinimumFractionDigits, o.MaximumFractionDigits = number.Int(f.fracDigits), number.Int(f.fracDigits)
	}
	o.RoundingMode = "trunc"
}

func tag(ps []number.Part, unit string) []Part {
	out := make([]Part, len(ps))
	for i, p := range ps {
		out[i] = Part{p.Type, p.Value, unit}
	}
	return out
}

func mustParts(nf *number.Formatter, s string) []number.Part {
	ps, err := nf.FormatStringToParts(s)
	if err != nil {
		panic(err)
	}
	return ps
}

// FormatToParts formats a duration into typed parts.
func (f *Formatter) FormatToParts(d Duration) ([]Part, error) {
	r, sign, err := d.toRec()
	if err != nil {
		return nil, err
	}
	var result [][]Part
	signDisplayed := true
	numericFound := false
	for i := 0; i < numUnits && !numericFound; i++ {
		st, disp := f.units[i].style, f.units[i].display
		if st == "numeric" || st == "2-digit" {
			if np := f.numericUnits(r, sign, i, signDisplayed); len(np) > 0 {
				result = append(result, np)
			}
			numericFound = true
			continue
		}
		value := r[i]
		var fracs []*big.Int
		var o number.Options
		if (i == uSeconds && f.units[uMillis].style == "fractional") ||
			(i == uMillis && f.units[uMicros].style == "fractional") ||
			(i == uMicros && f.units[uNanos].style == "fractional") {
			fracs = f.fractional(r)
			f.fracOptions(&o)
			numericFound = true
		}
		if disp == "always" || value.Sign() != 0 || anyNonZero(fracs) {
			negZero := false
			if signDisplayed {
				signDisplayed = false
				negZero = sign < 0
			} else {
				o.SignDisplay = "never"
			}
			o.Style, o.Unit, o.UnitDisplay = "unit", nfUnits[i], st
			nf := f.nf(o)
			result = append(result, tag(mustParts(nf, decimal(value, fracs, negZero)), nfUnits[i]))
		}
	}
	return f.listParts(result), nil
}

func anyNonZero(xs []*big.Int) bool {
	for _, x := range xs {
		if x.Sign() != 0 {
			return true
		}
	}
	return false
}

// numericUnits is FormatNumericUnits.
func (f *Formatter) numericUnits(r rec, sign, first int, signDisplayed bool) []Part {
	hours, minutes, seconds := r[uHours], r[uMinutes], r[uSeconds]
	var fracs []*big.Int
	if r[uMillis].Sign() != 0 || r[uMicros].Sign() != 0 || r[uNanos].Sign() != 0 {
		fracs = f.fractional(r)
	}
	secNonZero := seconds.Sign() != 0 || anyNonZero(fracs)
	hoursFormatted := first == uHours && (hours.Sign() != 0 || f.units[uHours].display == "always")
	secondsFormatted := secNonZero || f.units[uSeconds].display == "always"
	minutesFormatted := false
	if first == uHours || first == uMinutes {
		if hoursFormatted && secondsFormatted {
			minutesFormatted = true
		} else if minutes.Sign() != 0 || f.units[uMinutes].display == "always" {
			minutesFormatted = true
		}
	}
	var out []Part
	digits := func(i int, minInt int, show bool) *number.Formatter {
		o := number.Options{Style: "decimal", MinimumIntegerDigits: minInt, UseGrouping: "false"}
		if !show {
			o.SignDisplay = "never"
		}
		if i == uSeconds {
			f.fracOptions(&o)
		}
		return f.nf(o)
	}
	minInt := func(i int) int {
		if f.units[i].style == "2-digit" {
			return 2
		}
		return 1
	}
	negZero := func(v *big.Int) bool { return signDisplayed && v.Sign() == 0 && sign < 0 }
	if hoursFormatted {
		out = append(out, tag(mustParts(digits(uHours, minInt(uHours), signDisplayed), decimal(hours, nil, negZero(hours))), "hour")...)
		signDisplayed = false
	}
	if minutesFormatted {
		if hoursFormatted {
			out = append(out, Part{"literal", f.sep, ""})
		}
		out = append(out, tag(mustParts(digits(uMinutes, minInt(uMinutes), signDisplayed), decimal(minutes, nil, negZero(minutes))), "minute")...)
		signDisplayed = false
	}
	if secondsFormatted {
		if minutesFormatted {
			out = append(out, Part{"literal", f.sep, ""})
		}
		out = append(out, tag(mustParts(digits(uSeconds, minInt(uSeconds), signDisplayed), decimal(seconds, fracs, negZero(seconds) && !anyNonZero(fracs))), "second")...)
	}
	return out
}

// listParts is ListFormatParts.
func (f *Formatter) listParts(items [][]Part) []Part {
	strs := make([]string, len(items))
	for i, it := range items {
		for _, p := range it {
			strs[i] += p.Value
		}
	}
	var out []Part
	n := 0
	for _, lp := range f.lf(strs) {
		if lp.Type == "element" {
			out = append(out, items[n]...)
			n++
		} else {
			out = append(out, Part{"literal", lp.Value, ""})
		}
	}
	return out
}
