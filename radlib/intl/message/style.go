package message

import (
	"strconv"
	"strings"

	"git.radon.win/radon/radlib-go/v2/intl/datetime"
	"git.radon.win/radon/radlib-go/v2/intl/number"
)

// numberOptions turns a number style into formatter options. The styles are
// those of ICU's MessageFormat: none, integer, percent, a "::" skeleton, and
// a DecimalFormat pattern such as "#,##0.00". ICU rounds ties to even by
// default, unlike ECMA-402.
func numberOptions(style string) (number.Options, error) {
	o := number.Options{RoundingMode: "halfEven"}
	switch style {
	case "":
		return o, nil
	case "integer":
		o.MaximumFractionDigits = number.Int(0)
		return o, nil
	case "percent":
		o.Style = "percent"
		return o, nil
	case "currency":
		// Valid ICU, not a pattern mistake: ICU's MessageFormat formats it
		// with NumberFormat.getCurrencyInstance(locale), the locale's own
		// currency. This package has no locale-currency lookup, so it is
		// ErrUnsupported, like any other valid style it cannot format.
		return o, unsupportedf("number style currency (the locale's currency) is not supported: name a code, as in ::currency/EUR")
	}
	if rest, ok := strings.CutPrefix(style, "::"); ok {
		return numberSkeleton(rest, o)
	}
	return decimalPattern(style, o)
}

// numberSkeleton reads ICU number skeleton tokens (the common ones).
func numberSkeleton(s string, o number.Options) (number.Options, error) {
	bad := func(tok string) (number.Options, error) {
		return o, unsupportedf("unsupported number skeleton token %q", tok)
	}
	var minInt int
	for _, tok := range strings.Fields(s) {
		stem, opt, _ := strings.Cut(tok, "/")
		switch {
		case tok == "percent" || tok == "%":
			o.Style = "percent"
		case tok == "scale/100":
			// the percent skeleton already scales
		case stem == "currency":
			if len(opt) != 3 {
				return bad(tok)
			}
			o.Style, o.Currency = "currency", strings.ToUpper(opt)
		case stem == "unit" || stem == "measure-unit":
			o.Style, o.Unit = "unit", unitName(opt)
			if o.Unit == "" {
				return bad(tok)
			}
		case tok == "unit-width-narrow":
			o.UnitDisplay, o.CurrencyDisplay = "narrow", "narrowSymbol"
		case tok == "unit-width-short":
			o.UnitDisplay = "short"
		case tok == "unit-width-full-name":
			o.UnitDisplay, o.CurrencyDisplay = "long", "name"
		case tok == "unit-width-iso-code":
			o.CurrencyDisplay = "code"
		case tok == "compact-short":
			o.Notation, o.CompactDisplay = "compact", "short"
		case tok == "compact-long":
			o.Notation, o.CompactDisplay = "compact", "long"
		case tok == "scientific":
			o.Notation = "scientific"
		case tok == "engineering":
			o.Notation = "engineering"
		case tok == "notation-simple":
			o.Notation = "standard"
		case tok == "precision-integer":
			o.MinimumFractionDigits, o.MaximumFractionDigits = number.Int(0), number.Int(0)
		case tok == "precision-unlimited":
			o.MaximumFractionDigits = number.Int(100)
		case tok == "group-off" || tok == ",":
			o.UseGrouping = "false"
		case tok == "group-min2":
			o.UseGrouping = "min2"
		case tok == "group-auto":
			o.UseGrouping = "auto"
		case tok == "group-on-aligned" || tok == "group-always":
			o.UseGrouping = "always"
		case tok == "sign-auto":
			o.SignDisplay = "auto"
		case tok == "sign-always":
			o.SignDisplay = "always"
		case tok == "sign-never":
			o.SignDisplay = "never"
		case tok == "sign-except-zero":
			o.SignDisplay = "exceptZero"
		case tok == "sign-accounting":
			o.CurrencySign = "accounting"
		case tok == "sign-accounting-always":
			o.CurrencySign, o.SignDisplay = "accounting", "always"
		case tok == "sign-accounting-except-zero":
			o.CurrencySign, o.SignDisplay = "accounting", "exceptZero"
		case stem == "numbering-system":
			o.NumberingSystem = opt
		case stem == "integer-width":
			if n, ok := strings.CutPrefix(opt, "*"); ok && strings.Trim(n, "0") == "" {
				minInt = len(n)
			} else {
				return bad(tok)
			}
		case strings.HasPrefix(tok, "rounding-mode-"):
			m, ok := roundingModes[strings.TrimPrefix(tok, "rounding-mode-")]
			if !ok {
				return bad(tok)
			}
			o.RoundingMode = m
		case strings.HasPrefix(tok, "."):
			lo, hi, ok := fractionStem(tok)
			if !ok {
				return bad(tok)
			}
			o.MinimumFractionDigits, o.MaximumFractionDigits = number.Int(lo), number.Int(hi)
		case strings.HasPrefix(tok, "@"):
			lo, hi, ok := significantStem(tok)
			if !ok {
				return bad(tok)
			}
			o.MinimumSignificantDigits, o.MaximumSignificantDigits = number.Int(lo), number.Int(hi)
		default:
			return bad(tok)
		}
	}
	if minInt > 0 {
		o.MinimumIntegerDigits = minInt
	}
	return o, nil
}

var roundingModes = map[string]string{
	"ceiling": "ceil", "floor": "floor", "down": "trunc", "up": "expand",
	"half-even": "halfEven", "half-down": "halfTrunc", "half-up": "halfExpand",
	"half-ceiling": "halfCeil", "half-floor": "halfFloor",
}

// unitName maps ICU's "length-meter" or plain "meter" to a CLDR simple unit.
func unitName(s string) string {
	if s == "" {
		return ""
	}
	if _, rest, ok := strings.Cut(s, "-"); ok {
		switch strings.SplitN(s, "-", 2)[0] {
		case "length", "area", "volume", "mass", "duration", "speed", "temperature", "digital",
			"energy", "power", "pressure", "angle", "frequency", "acceleration", "concentr",
			"consumption", "electric", "force", "torque", "graphics", "light", "typewriter":
			return rest
		}
	}
	return s
}

// fractionStem reads ".00", ".0#", ".##" and ".00*".
func fractionStem(tok string) (lo, hi int, ok bool) {
	s := tok[1:]
	if strings.HasSuffix(s, "*") {
		s = strings.TrimSuffix(s, "*")
		lo = strings.Count(s, "0")
		return lo, 100, strings.Trim(s, "0") == ""
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '0':
			if hi != lo {
				return 0, 0, false
			}
			lo++
			hi++
		case '#':
			hi++
		default:
			return 0, 0, false
		}
	}
	return lo, hi, true
}

// significantStem reads "@@@", "@@#" and "@@*".
func significantStem(tok string) (lo, hi int, ok bool) {
	s := tok
	if strings.HasSuffix(s, "*") {
		lo = strings.Count(s, "@")
		return lo, 21, strings.Trim(s[:len(s)-1], "@") == "" && lo > 0
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '@':
			if hi != lo {
				return 0, 0, false
			}
			lo++
			hi++
		case '#':
			hi++
		default:
			return 0, 0, false
		}
	}
	return lo, hi, lo > 0 && hi <= 21
}

// decimalPattern reads the common java.text.DecimalFormat patterns: digits,
// grouping, a fraction part and an optional percent sign, without literal
// prefixes or suffixes (a second, negative, sub-pattern is ignored).
func decimalPattern(p string, o number.Options) (number.Options, error) {
	p, _, _ = strings.Cut(p, ";")
	pct := false
	if strings.HasSuffix(p, "%") {
		pct, p = true, strings.TrimSuffix(p, "%")
	}
	ip, fp, _ := strings.Cut(p, ".")
	for _, r := range ip + fp {
		if r != '#' && r != '0' && r != ',' {
			return o, unsupportedf("unsupported number style %q", p)
		}
	}
	if ip == "" && fp == "" {
		return o, unsupportedf("unsupported number style %q", p)
	}
	if strings.Contains(fp, ",") {
		return o, unsupportedf("unsupported number style %q", p)
	}
	if pct {
		o.Style = "percent"
	}
	intDigits := strings.ReplaceAll(ip, ",", "")
	o.MinimumIntegerDigits = strings.Count(intDigits, "0")
	if o.MinimumIntegerDigits == 0 && fp == "" {
		o.MinimumIntegerDigits = 1
	}
	if strings.Contains(ip, ",") {
		o.UseGrouping = "always"
	} else {
		o.UseGrouping = "false"
	}
	lo := strings.Count(fp, "0")
	o.MinimumFractionDigits, o.MaximumFractionDigits = number.Int(lo), number.Int(len(fp))
	return o, nil
}

// dateOptions turns a date or time style into formatter options.
func dateOptions(kind, style string) (datetime.Options, error) {
	var o datetime.Options
	switch style {
	case "", "medium":
		style = "medium"
	case "short", "long", "full":
	default:
		if sk, ok := strings.CutPrefix(style, "::"); ok {
			return dateSkeleton(sk)
		}
		return o, unsupportedf("unsupported %s style %q", kind, style)
	}
	if kind == "date" {
		o.DateStyle = style
	} else {
		o.TimeStyle = style
	}
	return o, nil
}

// dateSkeleton maps the usual skeleton letters onto the options the
// formatter's pattern generator takes.
func dateSkeleton(sk string) (datetime.Options, error) {
	var o datetime.Options
	for i := 0; i < len(sk); {
		c := sk[i]
		j := i
		for j < len(sk) && sk[j] == c {
			j++
		}
		n := j - i
		i = j
		switch c {
		case 'G':
			o.Era = pick(n, "short", "short", "short", "long", "narrow")
		case 'y', 'Y', 'u':
			o.Year = "numeric"
			if n == 2 {
				o.Year = "2-digit"
			}
		case 'M', 'L':
			o.Month = pick(n, "numeric", "2-digit", "short", "long", "narrow")
		case 'd':
			o.Day = "numeric"
			if n >= 2 {
				o.Day = "2-digit"
			}
		case 'E', 'e', 'c':
			o.Weekday = pick(n, "short", "short", "short", "long", "narrow", "short")
		case 'j':
			o.Hour = numeric(n)
		case 'h':
			o.Hour, o.HourCycle = numeric(n), "h12"
		case 'H':
			o.Hour, o.HourCycle = numeric(n), "h23"
		case 'K':
			o.Hour, o.HourCycle = numeric(n), "h11"
		case 'k':
			o.Hour, o.HourCycle = numeric(n), "h24"
		case 'm':
			o.Minute = numeric(n)
		case 's':
			o.Second = numeric(n)
		case 'S':
			if n > 3 {
				return o, unsupportedf("unsupported date skeleton %q", sk)
			}
			o.FractionalSecondDigits = n
		case 'a':
			// the am/pm marker follows from the hour cycle
		case 'B':
			o.DayPeriod = pick(n, "short", "short", "short", "long", "narrow")
		case 'z':
			o.TimeZoneName = "short"
			if n == 4 {
				o.TimeZoneName = "long"
			}
		case 'O':
			o.TimeZoneName = "shortOffset"
			if n == 4 {
				o.TimeZoneName = "longOffset"
			}
		case 'v':
			o.TimeZoneName = "shortGeneric"
			if n == 4 {
				o.TimeZoneName = "longGeneric"
			}
		default:
			return o, unsupportedf("unsupported date skeleton letter %q in %q", string(c), sk)
		}
	}
	return o, nil
}

func numeric(n int) string {
	if n >= 2 {
		return "2-digit"
	}
	return "numeric"
}

func pick(n int, forms ...string) string {
	if n < 1 {
		n = 1
	}
	if n > len(forms) {
		n = len(forms)
	}
	return forms[n-1]
}

var _ = strconv.Itoa
