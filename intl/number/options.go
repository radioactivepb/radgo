package number

import (
	"errors"
	"fmt"
	"strings"
)

// Options mirror the options bag of ECMA-402 Intl.NumberFormat. String
// fields take the same values as in JavaScript; the zero value of each
// field selects the JavaScript default.
type Options struct {
	Style string // "decimal" (default), "percent", "currency", "unit"

	Currency        string // ISO 4217 code, required for style "currency"
	CurrencyDisplay string // "symbol" (default), "narrowSymbol", "code", "name"
	CurrencySign    string // "standard" (default), "accounting"

	Unit        string // e.g. "kilometer" or "kilometer-per-hour", required for style "unit"
	UnitDisplay string // "short" (default), "long", "narrow"

	Notation       string // "standard" (default), "scientific", "engineering", "compact"
	CompactDisplay string // "short" (default), "long"

	// UseGrouping is "auto" (default, "min2" for compact notation),
	// "always", "min2" or "false".
	UseGrouping string
	// SignDisplay is "auto" (default), "never", "always", "exceptZero"
	// or "negative".
	SignDisplay string

	// NumberingSystem overrides the locale's (and its -u-nu- keyword),
	// e.g. "arab" or "thai". Only numeric systems are accepted.
	NumberingSystem string

	MinimumIntegerDigits int // 1 to 21; 0 means 1

	// Digit options; nil means unset. Use Int to set them.
	MinimumFractionDigits    *int // 0 to 100
	MaximumFractionDigits    *int // 0 to 100
	MinimumSignificantDigits *int // 1 to 21
	MaximumSignificantDigits *int // 1 to 21

	RoundingIncrement   int    // 1 (default), 2, 5, 10, 20, 25, 50, 100, ... 5000
	RoundingMode        string // "halfExpand" (default), "ceil", "floor", "expand", "trunc", "halfCeil", "halfFloor", "halfTrunc", "halfEven"
	RoundingPriority    string // "auto" (default), "morePrecision", "lessPrecision"
	TrailingZeroDisplay string // "auto" (default), "stripIfInteger"
}

// Int returns a pointer to n, for the digit options.
func Int(n int) *int { return &n }

// Resolved holds the options a Formatter uses after defaults and
// validation, like resolvedOptions() in JavaScript. Digit fields that do
// not apply are -1. Locale is "en-US" for a locale that is not available
// (see the package doc).
type Resolved struct {
	Locale          string
	NumberingSystem string
	Style           string
	Currency        string
	CurrencyDisplay string
	CurrencySign    string
	Unit            string
	UnitDisplay     string
	Notation        string
	CompactDisplay  string
	UseGrouping     string
	SignDisplay     string

	MinimumIntegerDigits     int
	MinimumFractionDigits    int
	MaximumFractionDigits    int
	MinimumSignificantDigits int
	MaximumSignificantDigits int

	RoundingIncrement   int
	RoundingMode        string
	RoundingPriority    string
	TrailingZeroDisplay string
}

// ErrOption reports an invalid option value.
var ErrOption = errors.New("number: invalid option")

func optErr(name, v string) error {
	return fmt.Errorf("%w: %s %q", ErrOption, name, v)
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
	return "", optErr(name, v)
}

// roundingType says how digits are limited.
type roundingType uint8

const (
	fractionDigits roundingType = iota
	significantDigits
	morePrecision
	lessPrecision
)

var increments = map[int]bool{1: true, 2: true, 5: true, 10: true, 20: true, 25: true, 50: true,
	100: true, 200: true, 250: true, 500: true, 1000: true, 2000: true, 2500: true, 5000: true}

// resolve fills r from o following InitializeNumberFormat and
// SetNumberFormatDigitOptions.
func (r *Resolved) resolve(o *Options, currencyDigits func(string) int) (roundingType, RoundingMode, error) {
	var err error
	set := func(dst *string, name, v, def string, allowed ...string) {
		if err == nil {
			*dst, err = pick(name, v, def, allowed...)
		}
	}
	set(&r.Style, "style", o.Style, "decimal", "decimal", "percent", "currency", "unit")
	set(&r.CurrencyDisplay, "currencyDisplay", o.CurrencyDisplay, "symbol", "symbol", "narrowSymbol", "code", "name")
	set(&r.CurrencySign, "currencySign", o.CurrencySign, "standard", "standard", "accounting")
	set(&r.UnitDisplay, "unitDisplay", o.UnitDisplay, "short", "short", "long", "narrow")
	set(&r.Notation, "notation", o.Notation, "standard", "standard", "scientific", "engineering", "compact")
	set(&r.CompactDisplay, "compactDisplay", o.CompactDisplay, "short", "short", "long")
	set(&r.SignDisplay, "signDisplay", o.SignDisplay, "auto", "auto", "never", "always", "exceptZero", "negative")
	set(&r.RoundingMode, "roundingMode", o.RoundingMode, "halfExpand", "halfExpand", "ceil", "floor", "expand", "trunc", "halfCeil", "halfFloor", "halfTrunc", "halfEven")
	set(&r.RoundingPriority, "roundingPriority", o.RoundingPriority, "auto", "auto", "morePrecision", "lessPrecision")
	set(&r.TrailingZeroDisplay, "trailingZeroDisplay", o.TrailingZeroDisplay, "auto", "auto", "stripIfInteger")
	groupDef := "auto"
	if r.Notation == "compact" {
		groupDef = "min2"
	}
	set(&r.UseGrouping, "useGrouping", o.UseGrouping, groupDef, "auto", "always", "min2", "false")
	if err != nil {
		return 0, 0, err
	}

	if o.Currency != "" {
		c := strings.ToUpper(o.Currency)
		if len(c) != 3 || strings.Trim(c, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
			return 0, 0, optErr("currency", o.Currency)
		}
		r.Currency = c
	}
	if o.Unit != "" {
		if !validUnit(o.Unit) {
			return 0, 0, optErr("unit", o.Unit)
		}
		r.Unit = o.Unit
	}
	switch r.Style {
	case "currency":
		if r.Currency == "" {
			return 0, 0, fmt.Errorf("%w: currency is required with style currency", ErrOption)
		}
		r.Unit, r.UnitDisplay = "", ""
	case "unit":
		if r.Unit == "" {
			return 0, 0, fmt.Errorf("%w: unit is required with style unit", ErrOption)
		}
		r.Currency, r.CurrencyDisplay, r.CurrencySign = "", "", ""
	default:
		r.Currency, r.CurrencyDisplay, r.CurrencySign = "", "", ""
		r.Unit, r.UnitDisplay = "", ""
	}
	if r.Notation != "compact" {
		r.CompactDisplay = ""
	}

	mnfdDefault, mxfdDefault := 0, 3
	switch {
	case r.Style == "currency": // V8 applies this for every notation, newer specs only for standard
		d := currencyDigits(r.Currency)
		mnfdDefault, mxfdDefault = d, d
	case r.Style == "percent":
		mxfdDefault = 0
	}

	// SetNumberFormatDigitOptions.
	r.MinimumIntegerDigits = o.MinimumIntegerDigits
	if r.MinimumIntegerDigits == 0 {
		r.MinimumIntegerDigits = 1
	}
	if r.MinimumIntegerDigits < 1 || r.MinimumIntegerDigits > 21 {
		return 0, 0, fmt.Errorf("%w: minimumIntegerDigits %d", ErrOption, o.MinimumIntegerDigits)
	}
	r.RoundingIncrement = o.RoundingIncrement
	if r.RoundingIncrement == 0 {
		r.RoundingIncrement = 1
	}
	if !increments[r.RoundingIncrement] {
		return 0, 0, fmt.Errorf("%w: roundingIncrement %d", ErrOption, o.RoundingIncrement)
	}
	if r.RoundingIncrement != 1 {
		mxfdDefault = mnfdDefault
	}
	inRange := func(p *int, name string, lo, hi int) error {
		if p != nil && (*p < lo || *p > hi) {
			return fmt.Errorf("%w: %s %d", ErrOption, name, *p)
		}
		return nil
	}
	for _, e := range []error{
		inRange(o.MinimumSignificantDigits, "minimumSignificantDigits", 1, 21),
		inRange(o.MaximumSignificantDigits, "maximumSignificantDigits", 1, 21),
		inRange(o.MinimumFractionDigits, "minimumFractionDigits", 0, 100),
		inRange(o.MaximumFractionDigits, "maximumFractionDigits", 0, 100),
	} {
		if e != nil {
			return 0, 0, e
		}
	}
	hasSd := o.MinimumSignificantDigits != nil || o.MaximumSignificantDigits != nil
	hasFd := o.MinimumFractionDigits != nil || o.MaximumFractionDigits != nil
	needSd, needFd := true, true
	if r.RoundingPriority == "auto" {
		needSd = hasSd
		if needSd || (!hasFd && r.Notation == "compact") {
			needFd = false
		}
	}
	r.MinimumSignificantDigits, r.MaximumSignificantDigits = -1, -1
	r.MinimumFractionDigits, r.MaximumFractionDigits = -1, -1
	if needSd {
		r.MinimumSignificantDigits, r.MaximumSignificantDigits = 1, 21
		if hasSd {
			if o.MinimumSignificantDigits != nil {
				r.MinimumSignificantDigits = *o.MinimumSignificantDigits
			}
			if o.MaximumSignificantDigits != nil {
				r.MaximumSignificantDigits = *o.MaximumSignificantDigits
				if r.MaximumSignificantDigits < r.MinimumSignificantDigits {
					return 0, 0, fmt.Errorf("%w: maximumSignificantDigits below minimum", ErrOption)
				}
			}
		}
	}
	if needFd {
		if hasFd {
			switch {
			case o.MinimumFractionDigits == nil:
				r.MaximumFractionDigits = *o.MaximumFractionDigits
				r.MinimumFractionDigits = min(mnfdDefault, r.MaximumFractionDigits)
			case o.MaximumFractionDigits == nil:
				r.MinimumFractionDigits = *o.MinimumFractionDigits
				r.MaximumFractionDigits = max(mxfdDefault, r.MinimumFractionDigits)
			default:
				r.MinimumFractionDigits = *o.MinimumFractionDigits
				r.MaximumFractionDigits = *o.MaximumFractionDigits
				if r.MinimumFractionDigits > r.MaximumFractionDigits {
					return 0, 0, fmt.Errorf("%w: minimumFractionDigits above maximum", ErrOption)
				}
			}
		} else {
			r.MinimumFractionDigits, r.MaximumFractionDigits = mnfdDefault, mxfdDefault
		}
	}
	var rt roundingType
	switch {
	case !needSd && !needFd:
		r.MinimumFractionDigits, r.MaximumFractionDigits = 0, 0
		r.MinimumSignificantDigits, r.MaximumSignificantDigits = 1, 2
		rt = morePrecision
		r.RoundingPriority = "morePrecision"
	case r.RoundingPriority == "auto":
		if hasSd {
			rt = significantDigits
		} else {
			rt = fractionDigits
		}
	case r.RoundingPriority == "morePrecision":
		rt = morePrecision
	default:
		rt = lessPrecision
	}
	if r.RoundingIncrement != 1 {
		if rt != fractionDigits {
			return 0, 0, fmt.Errorf("%w: roundingIncrement needs fraction digit rounding", ErrOption)
		}
		if r.MaximumFractionDigits != r.MinimumFractionDigits {
			return 0, 0, fmt.Errorf("%w: roundingIncrement needs equal minimum and maximum fraction digits", ErrOption)
		}
	}
	return rt, roundingModeNames[r.RoundingMode], nil
}

// Units ECMA-402 sanctions for Intl.NumberFormat.
var sanctioned = map[string]bool{}

func init() {
	for _, u := range strings.Fields(`acre bit byte celsius centimeter day degree fahrenheit
		fluid-ounce foot gallon gigabit gigabyte gram hectare hour inch kilobit kilobyte
		kilogram kilometer liter megabit megabyte meter microsecond mile mile-scandinavian
		milliliter millimeter millisecond minute month nanosecond ounce percent petabyte
		pound second stone terabit terabyte week yard year`) {
		sanctioned[u] = true
	}
}

func validUnit(u string) bool {
	if sanctioned[u] {
		return true
	}
	n, d, ok := strings.Cut(u, "-per-")
	return ok && sanctioned[n] && sanctioned[d]
}
