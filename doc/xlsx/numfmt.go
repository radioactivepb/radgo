package xlsx

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// builtinFormats are the number formats Excel numbers without storing
// their codes (ECMA-376 Part 1, 18.8.30), as shown in the en-US locale.
var builtinFormats = map[int]string{
	0: "General", 1: "0", 2: "0.00", 3: "#,##0", 4: "#,##0.00",
	9: "0%", 10: "0.00%", 11: "0.00E+00", 12: "# ?/?", 13: "# ??/??",
	14: "m/d/yyyy", 15: "d-mmm-yy", 16: "d-mmm", 17: "mmm-yy",
	18: "h:mm AM/PM", 19: "h:mm:ss AM/PM", 20: "h:mm", 21: "h:mm:ss",
	22: "m/d/yyyy h:mm", 37: "#,##0 ;(#,##0)", 38: "#,##0 ;[Red](#,##0)",
	39: "#,##0.00;(#,##0.00)", 40: "#,##0.00;[Red](#,##0.00)",
	45: "mm:ss", 46: "[h]:mm:ss", 47: "mm:ss.0", 48: "##0.0E+0", 49: "@",
}

// fmtToken is one element of a format section.
type fmtToken struct {
	kind byte   // 'l' literal, 'd' digit placeholder, '.', ',', '%', 'E' exponent, '@' text, 't' date part, 'g' General
	s    string // literal text, placeholder char, date part, exponent sign
}

type section struct {
	toks              []fmtToken
	date, text, minus bool // date parts, a text placeholder, a literal '-' (the sign is shown by the format)
	cond              string
	condVal           float64
}

// parseSection splits one section of a format code into tokens.
func parseSection(s string) section {
	var sec section
	lit := func(t string) {
		if n := len(sec.toks); n > 0 && sec.toks[n-1].kind == 'l' {
			sec.toks[n-1].s += t
			return
		}
		sec.toks = append(sec.toks, fmtToken{'l', t})
	}
	for i := 0; i < len(s); {
		c := s[i]
		lc := c | 0x20
		switch {
		case c == '"':
			j := strings.IndexByte(s[i+1:], '"')
			if j < 0 {
				lit(s[i+1:])
				i = len(s)
			} else {
				lit(s[i+1 : i+1+j])
				i += j + 2
			}
			continue
		case c == '\\' && i+1 < len(s):
			_, n := decodeRune(s[i+1:])
			lit(s[i+1 : i+1+n])
			i += 1 + n
			continue
		case c == '_' && i+1 < len(s):
			_, n := decodeRune(s[i+1:])
			lit(" ")
			i += 1 + n
			continue
		case c == '*' && i+1 < len(s):
			_, n := decodeRune(s[i+1:])
			i += 1 + n
			continue
		case c == '[':
			j := strings.IndexByte(s[i:], ']')
			if j < 0 {
				i = len(s)
				continue
			}
			in := s[i+1 : i+j]
			low := strings.ToLower(in)
			switch {
			case low != "" && strings.Trim(low, "h") == "", low != "" && strings.Trim(low, "m") == "", low != "" && strings.Trim(low, "s") == "":
				sec.toks = append(sec.toks, fmtToken{'t', "[" + low + "]"})
				sec.date = true
			case strings.HasPrefix(in, ">") || strings.HasPrefix(in, "<") || strings.HasPrefix(in, "="):
				op := strings.TrimRight(in, "0123456789.-+eE ")
				if v, err := strconv.ParseFloat(strings.TrimSpace(in[len(op):]), 64); err == nil {
					sec.cond, sec.condVal = op, v
				}
			case strings.HasPrefix(in, "$"):
				// [$€-407]: a currency symbol and locale; keep the symbol.
				sym, _, _ := strings.Cut(in[1:], "-")
				lit(sym)
			}
			// colours and other bracketed codes show nothing
			i += j + 1
			continue
		case lc == 'g' && len(s)-i >= 7 && strings.EqualFold(s[i:i+7], "general"):
			sec.toks = append(sec.toks, fmtToken{'g', ""})
			i += 7
			continue
		case c == '0' || c == '#' || c == '?':
			sec.toks = append(sec.toks, fmtToken{'d', string(c)})
		case c == '.':
			sec.toks = append(sec.toks, fmtToken{'.', "."})
		case c == ',':
			sec.toks = append(sec.toks, fmtToken{',', ","})
		case c == '%':
			sec.toks = append(sec.toks, fmtToken{'%', "%"})
		case c == '@':
			sec.toks = append(sec.toks, fmtToken{'@', ""})
			sec.text = true
		case lc == 'e' && i+1 < len(s) && (s[i+1] == '+' || s[i+1] == '-'):
			sec.toks = append(sec.toks, fmtToken{'E', s[i+1 : i+2]})
			i += 2
			continue
		case lc == 'a' && len(s)-i >= 5 && strings.EqualFold(s[i:i+5], "am/pm"):
			sec.toks = append(sec.toks, fmtToken{'t', "am/pm"})
			sec.date = true
			i += 5
			continue
		case lc == 'a' && len(s)-i >= 3 && strings.EqualFold(s[i:i+3], "a/p"):
			sec.toks = append(sec.toks, fmtToken{'t', "a/p"})
			sec.date = true
			i += 3
			continue
		case lc == 'y' || lc == 'm' || lc == 'd' || lc == 'h' || lc == 's' || (lc == 'b' && i+1 < len(s) && (s[i+1] == '1' || s[i+1] == '2')):
			if lc == 'b' { // Buddhist era markers: treat as years
				i += 2
				continue
			}
			j := i
			for j < len(s) && s[j]|0x20 == lc {
				j++
			}
			sec.toks = append(sec.toks, fmtToken{'t', strings.Repeat(string(lc), j-i)})
			sec.date = true
			i = j
			continue
		default:
			_, n := decodeRune(s[i:])
			if c == '-' {
				sec.minus = true
			}
			lit(s[i : i+n])
			i += n
			continue
		}
		i++
	}
	return sec
}

func decodeRune(s string) (rune, int) {
	r, n := utf8.DecodeRuneInString(s)
	return r, max(n, 1)
}

// splitSections splits a format code at the semicolons that are not
// quoted or escaped.
func splitSections(code string) []string {
	var out []string
	start := 0
	for i := 0; i < len(code); i++ {
		switch code[i] {
		case '"':
			if j := strings.IndexByte(code[i+1:], '"'); j >= 0 {
				i += j + 1
			} else {
				i = len(code)
			}
		case '\\', '_', '*':
			i++
		case '[':
			if j := strings.IndexByte(code[i:], ']'); j >= 0 {
				i += j
			}
		case ';':
			out = append(out, code[start:i])
			start = i + 1
		}
	}
	return append(out, code[start:])
}

// isDateFormat reports whether a format shows numbers as dates or times.
func isDateFormat(code string) bool {
	if code == "" || code == "General" {
		return false
	}
	return parseSection(splitSections(code)[0]).date
}

// FormatNumber formats a number with an Excel number format code, as
// Excel shows it in the en-US locale: digit placeholders (0 # ?),
// thousands separators and scaling, percentages, scientific notation,
// sections for positive, negative and zero values with conditions,
// literals, dates and times (including elapsed [h]:mm), and General.
// Colors are ignored, and fractions are shown as decimals. A code longer
// than 1024 bytes (Excel allows 255 characters) is treated as General.
func FormatNumber(v float64, code string, date1904 bool) string {
	if code == "" || len(code) > maxFormatCode || strings.EqualFold(code, "General") || math.IsNaN(v) || math.IsInf(v, 0) {
		return general(v)
	}
	parts := splitSections(code)
	secs := make([]section, 0, len(parts))
	for _, p := range parts {
		secs = append(secs, parseSection(p))
	}
	// Choose the section: conditions first, then sign.
	var sec section
	abs := false
	switch {
	case secs[0].cond != "":
		switch {
		case cond(secs[0], v):
			sec = secs[0]
		case len(secs) > 1 && secs[1].cond != "" && cond(secs[1], v):
			sec = secs[1]
		case len(secs) > 2:
			sec = secs[2]
		case len(secs) > 1 && secs[1].cond == "":
			sec, abs = secs[1], v < 0
		default:
			sec = secs[0]
		}
	case v > 0 || len(secs) == 1 || (v == 0 && len(secs) < 3):
		sec = secs[0]
	case v < 0 && len(secs) >= 2:
		sec, abs = secs[1], true
	default: // zero with a zero section
		sec = secs[2]
	}
	if sec.text && !sec.date && !hasDigits(sec) {
		// A text-only section ("@"): numbers show as General.
		return general(v)
	}
	if sec.date {
		return formatDate(v, sec, date1904)
	}
	if abs {
		v = math.Abs(v)
	}
	return formatNum(v, sec)
}

func cond(s section, v float64) bool {
	switch s.cond {
	case ">":
		return v > s.condVal
	case ">=":
		return v >= s.condVal
	case "<":
		return v < s.condVal
	case "<=":
		return v <= s.condVal
	case "=":
		return v == s.condVal
	case "<>":
		return v != s.condVal
	}
	return false
}

func hasDigits(s section) bool {
	for _, t := range s.toks {
		if t.kind == 'd' || t.kind == 'g' {
			return true
		}
	}
	return false
}

// general formats a number in the General format: up to 15 significant
// digits (the precision Excel keeps), in scientific notation below 1e-4
// and from 1e16 up. Excel shows the same digits cut to the column's
// width; this keeps them all, as LibreOffice does.
func general(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "#NUM!"
	}
	if v == 0 {
		return "0"
	}
	e := strconv.FormatFloat(v, 'e', 14, 64)
	r, _ := strconv.ParseFloat(e, 64) // rounded to 15 digits
	if math.IsInf(r, 0) {
		// Rounding to 15 digits overflowed (v is near MaxFloat64):
		// show the 15 digits in scientific notation.
		return sci(v, 14, 2, true)
	}
	exp := int(math.Floor(math.Log10(math.Abs(r))))
	if exp <= -5 || exp >= 16 {
		return sci(r, -1, 2, true)
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
}

// fixed formats v (finite) with dec decimals, rounding half away from
// zero on the number's 15 significant digits, as Excel does (strconv
// rounds the exact binary value, so 0.5 would become "0" and 1.005
// "1.00").
func fixed(v float64, dec int) string {
	neg := v < 0
	v = math.Abs(v)
	e := strconv.FormatFloat(v, 'e', 14, 64) // d.ddddddddddddddde±x
	mant, exp, _ := strings.Cut(e, "e")
	x, _ := strconv.Atoi(exp)
	digits := []byte(strings.Replace(mant, ".", "", 1)) // 15 digits, point after the first
	point := x + 1                                      // digits before the decimal point
	keep := point + dec                                 // digits to keep
	var out []byte
	switch {
	case keep < 0:
		out = nil
		point = 0
	case keep >= len(digits):
		out = digits
		for len(out) < keep {
			out = append(out, '0')
		}
	default:
		out = append([]byte(nil), digits[:keep]...)
		if digits[keep] >= '5' {
			i := len(out) - 1
			for ; i >= 0; i-- {
				if out[i] == '9' {
					out[i] = '0'
					continue
				}
				out[i]++
				break
			}
			if i < 0 {
				out = append([]byte{'1'}, out...)
				point++
			}
		}
	}
	// Place the decimal point.
	for point <= 0 {
		out = append([]byte{'0'}, out...)
		point++
	}
	for len(out) < point+dec {
		out = append(out, '0')
	}
	intPart := strings.TrimLeft(string(out[:point]), "0")
	if intPart == "" {
		intPart = "0"
	}
	r := intPart
	if dec > 0 {
		r += "." + string(out[point:point+dec])
	}
	if neg && strings.Trim(r, "0.") != "" {
		r = "-" + r
	}
	return r
}

// sci formats in scientific notation with frac mantissa decimals and at
// least expDigits exponent digits; trim drops trailing zeros.
func sci(v float64, frac, expDigits int, trim bool) string {
	s := strconv.FormatFloat(v, 'E', frac, 64) // frac -1: shortest
	mant, exp, _ := strings.Cut(s, "E")
	if trim && strings.Contains(mant, ".") {
		mant = strings.TrimRight(strings.TrimRight(mant, "0"), ".")
	}
	sign := exp[0]
	digits := strings.TrimLeft(exp[1:], "0")
	for len(digits) < expDigits {
		digits = "0" + digits
	}
	return mant + "E" + string(sign) + digits
}

// formatNum formats a number with a numeric section.
func formatNum(v float64, sec section) string {
	toks := sec.toks
	neg := v < 0
	v = math.Abs(v)
	// Scaling: percent signs multiply, commas after the last digit
	// placeholder of the integer part divide by 1000.
	intPh, fracPh, expPh := 0, 0, 0
	grouping := false
	seenDot, seenE := false, false
	lastDigit := -1
	for i, t := range toks {
		switch t.kind {
		case '%':
			v *= 100
		case 'd':
			switch {
			case seenE:
				expPh++
			case seenDot:
				fracPh++
			default:
				intPh++
			}
			lastDigit = i
		case '.':
			if !seenE {
				seenDot = true
			}
		case 'E':
			seenE = true
		case 'g':
			// "General" inside a section: format the number generally.
			var b strings.Builder
			for _, u := range toks {
				switch u.kind {
				case 'l':
					b.WriteString(u.s)
				case 'g':
					b.WriteString(general(v))
				}
			}
			s := b.String()
			if neg {
				s = "-" + s
			}
			return s
		}
	}
	for i, t := range toks {
		if t.kind != ',' {
			continue
		}
		// A comma between digit placeholders groups thousands; commas
		// right after the integer digits scale.
		before, after := false, false
		for j := i - 1; j >= 0 && !before; j-- {
			if toks[j].kind == 'd' {
				before = true
			} else if toks[j].kind != ',' {
				break
			}
		}
		for j := i + 1; j < len(toks); j++ {
			if toks[j].kind == 'd' {
				after = true
				break
			}
			if toks[j].kind != ',' {
				break
			}
		}
		switch {
		case before && after:
			grouping = true
		case before && (i > lastDigit || (i+1 < len(toks) && toks[i+1].kind == '.')):
			v /= 1000
		}
	}
	if f, zero, ok := formatFraction(v, toks); ok {
		if neg && !zero {
			return "-" + f
		}
		return f
	}
	if intPh == 0 && fracPh == 0 && !seenE {
		// No digits at all: only literals (a text-like section).
		var b strings.Builder
		if neg {
			b.WriteByte('-')
		}
		for _, t := range toks {
			if t.kind == 'l' || t.kind == '%' {
				b.WriteString(t.s)
			}
		}
		return b.String()
	}

	var intStr, fracStr, expStr string
	if seenE {
		exp := 0
		if v != 0 {
			exp = int(math.Floor(math.Log10(v)))
			// Engineering style: with more integer placeholders than one,
			// the exponent is a multiple of their count (##0.0E+0).
			if intPh > 1 {
				exp = int(math.Floor(float64(exp)/float64(intPh))) * intPh
			}
		}
		m := v / math.Pow(10, float64(exp))
		ms := fixed(m, fracPh)
		if r, _ := strconv.ParseFloat(ms, 64); r >= math.Pow(10, float64(max(intPh, 1))) {
			exp += max(intPh, 1)
			ms = fixed(v/math.Pow(10, float64(exp)), fracPh)
		}
		intStr, fracStr, _ = strings.Cut(ms, ".")
		esign := ""
		if exp < 0 {
			esign = "-"
			exp = -exp
		}
		expStr = strconv.Itoa(exp)
		for len(expStr) < expPh {
			expStr = "0" + expStr
		}
		expStr = esign + expStr
	} else {
		intStr, fracStr, _ = strings.Cut(fixed(v, fracPh), ".")
	}
	if intStr == "0" {
		intStr = ""
	}
	if neg && strings.Trim(intStr+fracStr, "0") == "" {
		neg = false // rounds to zero: no sign
	}

	// Lay the integer digits onto the placeholders, right-aligned; the
	// first placeholder takes any extra leading digits.
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	intPos := 0 // integer placeholders written so far
	fracPos := 0
	expSignDone := false
	seenDot, seenE = false, false
	expPos := 0
	digitsLeft := len(intStr) // integer digits not yet written
	writeInt := func(ph string, k int) {
		// k is this placeholder's index from the left among intPh.
		fromRight := intPh - 1 - k
		var ds string
		if k == 0 && digitsLeft > fromRight+1 {
			ds = intStr[:digitsLeft-fromRight]
		} else if digitsLeft > fromRight {
			ds = intStr[len(intStr)-digitsLeft : len(intStr)-digitsLeft+1]
		}
		if ds == "" {
			switch ph {
			case "0":
				ds = "0"
			case "?":
				ds = " "
			}
			if ds != "" && grouping && fromRight > 0 && fromRight%3 == 0 && ph == "0" {
				ds += ","
			}
			b.WriteString(ds)
			return
		}
		for _, d := range ds {
			b.WriteRune(d)
			digitsLeft--
			if grouping && digitsLeft > 0 && digitsLeft%3 == 0 {
				b.WriteByte(',')
			}
		}
	}
	for _, t := range toks {
		switch t.kind {
		case 'l':
			b.WriteString(t.s)
		case '%':
			b.WriteByte('%')
		case '.':
			if !seenE {
				seenDot = true
				b.WriteByte('.')
			}
		case 'E':
			seenE = true
			b.WriteString("E")
			if strings.HasPrefix(expStr, "-") {
				b.WriteByte('-')
				expStr = expStr[1:]
			} else if t.s == "+" {
				b.WriteByte('+')
			}
			expSignDone = true
		case 'd':
			switch {
			case seenE:
				// exponent digits: written all at once at the first one
				if expPos == 0 {
					b.WriteString(expStr)
				}
				expPos++
			case seenDot:
				if fracPos < len(fracStr) {
					d := fracStr[fracPos]
					// Trailing zeros show only for '0' placeholders.
					if d == '0' && strings.Trim(fracStr[fracPos:], "0") == "" && !zeroPlaceholderAhead(toks, fracPos, t.s) {
						if t.s == "?" {
							b.WriteByte(' ')
						}
					} else {
						b.WriteByte(d)
					}
				}
				fracPos++
			default:
				writeInt(t.s, intPos)
				intPos++
			}
		}
	}
	_ = expSignDone
	out := b.String()
	// A trailing decimal point with no digits after it stays, as in Excel
	// ("#." shows "5."), so nothing to trim.
	return out
}

// zeroPlaceholderAhead reports whether the fraction placeholder at index
// pos (counting fraction placeholders) or any after it is a '0', which
// forces trailing zeros to show.
func zeroPlaceholderAhead(toks []fmtToken, pos int, cur string) bool {
	if cur == "0" {
		return true
	}
	seenDot, k := false, 0
	for _, t := range toks {
		if t.kind == '.' {
			seenDot = true
			continue
		}
		if t.kind == 'E' {
			break
		}
		if seenDot && t.kind == 'd' {
			if k > pos && t.s == "0" {
				return true
			}
			k++
		}
	}
	return false
}

var (
	monthNames = [...]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
	dayNames   = [...]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
)

// formatDate formats a serial date with a date section.
func formatDate(v float64, sec section, date1904 bool) string {
	toks := sec.toks
	// Precision: fractional seconds after "ss." in the format.
	fracDigits := 0
	for i, t := range toks {
		if t.kind == '.' && i > 0 && toks[i-1].kind == 't' && strings.HasPrefix(toks[i-1].s, "s") || t.kind == '.' && i > 0 && toks[i-1].s == "[ss]" {
			for j := i + 1; j < len(toks) && toks[j].kind == 'd' && toks[j].s == "0"; j++ {
				fracDigits++
			}
		}
	}
	scale := 86400 * math.Pow(10, float64(fracDigits))
	units := math.Round(v * scale) // in 10^-fracDigits seconds
	v = units / scale
	if v < 0 || v >= 2958466 {
		return strings.Repeat("#", 8) // before 1900 or after 9999: Excel shows hashes
	}
	t := SerialTime(v, date1904)
	totalSecs := math.Floor(units / math.Pow(10, float64(fracDigits)))
	subsec := int64(units) - int64(totalSecs)*int64(math.Pow(10, float64(fracDigits)))

	ampm := false
	for _, tk := range toks {
		if tk.kind == 't' && (tk.s == "am/pm" || tk.s == "a/p") {
			ampm = true
		}
	}
	// Resolve "m": minutes after an hour part or before a seconds part.
	minute := make([]bool, len(toks))
	lastDate := -1
	for i, tk := range toks {
		if tk.kind != 't' {
			continue
		}
		if tk.s[0] == 'm' && len(tk.s) <= 2 {
			if lastDate >= 0 && (toks[lastDate].s[0] == 'h' || strings.HasPrefix(toks[lastDate].s, "[h")) {
				minute[i] = true
			}
			for j := i + 1; j < len(toks); j++ {
				if toks[j].kind == 't' {
					if toks[j].s[0] == 's' || strings.HasPrefix(toks[j].s, "[s") {
						minute[i] = true
					}
					break
				}
			}
		}
		lastDate = i
	}
	pad := func(n, w int) string { return pad64(int64(n), w) }
	var b strings.Builder
	fracPos := 0
	afterSecs := false
	for i, tk := range toks {
		switch tk.kind {
		case 'l', '%', ',':
			b.WriteString(tk.s)
			afterSecs = false
		case '.':
			if afterSecs && fracDigits > 0 {
				b.WriteByte('.')
				continue
			}
			b.WriteByte('.')
		case 'd':
			if afterSecs && fracPos < fracDigits {
				b.WriteString(pad64(subsec, fracDigits)[fracPos : fracPos+1])
				fracPos++
				continue
			}
			b.WriteString(tk.s)
		case 't':
			afterSecs = false
			s := tk.s
			switch {
			case s == "[h]" || strings.HasPrefix(s, "[h"):
				b.WriteString(pad64(int64(totalSecs)/3600, len(s)-2))
			case strings.HasPrefix(s, "[m"):
				b.WriteString(pad64(int64(totalSecs)/60, len(s)-2))
			case strings.HasPrefix(s, "[s"):
				b.WriteString(pad64(int64(totalSecs), len(s)-2))
				afterSecs = true
			case s[0] == 'y':
				if len(s) <= 2 {
					b.WriteString(pad(t.Year()%100, 2))
				} else {
					b.WriteString(pad(t.Year(), 4))
				}
			case s[0] == 'm' && minute[i]:
				b.WriteString(pad(t.Minute(), len(s)))
			case s[0] == 'm':
				switch len(s) {
				case 1, 2:
					b.WriteString(pad(int(t.Month()), len(s)))
				case 3:
					b.WriteString(monthNames[t.Month()-1][:3])
				case 5:
					b.WriteString(monthNames[t.Month()-1][:1])
				default:
					b.WriteString(monthNames[t.Month()-1])
				}
			case s[0] == 'd':
				switch len(s) {
				case 1, 2:
					b.WriteString(pad(t.Day(), len(s)))
				case 3:
					b.WriteString(dayNames[t.Weekday()][:3])
				default:
					b.WriteString(dayNames[t.Weekday()])
				}
			case s[0] == 'h':
				h := t.Hour()
				if ampm {
					h %= 12
					if h == 0 {
						h = 12
					}
				}
				b.WriteString(pad(h, min(len(s), 2)))
			case s[0] == 's':
				b.WriteString(pad(t.Second(), min(len(s), 2)))
				afterSecs = true
			case s == "am/pm":
				if t.Hour() < 12 {
					b.WriteString("AM")
				} else {
					b.WriteString("PM")
				}
			case s == "a/p":
				if t.Hour() < 12 {
					b.WriteString("A")
				} else {
					b.WriteString("P")
				}
			}
		}
	}
	return b.String()
}

// formatText shows text through a format's text section.
func formatText(s, code string) string {
	parts := splitSections(code)
	var sec section
	switch {
	case len(parts) >= 4:
		sec = parseSection(parts[3])
	default:
		sec = parseSection(parts[0])
		if !sec.text {
			return s
		}
	}
	var b strings.Builder
	for _, t := range sec.toks {
		switch t.kind {
		case '@':
			b.WriteString(s)
		case 'l':
			b.WriteString(t.s)
		}
	}
	return b.String()
}

// formatFraction formats v (not negative) with a fraction format such as
// "# ?/?" or "?/16"; zero reports a result of zero (shown without a
// sign), and ok is false for formats without a fraction.
func formatFraction(v float64, toks []fmtToken) (string, bool, bool) {
	slash := -1
	for i, t := range toks {
		if t.kind == 'l' && strings.Contains(t.s, "/") && i > 0 && toks[i-1].kind == 'd' {
			slash = i
			break
		}
	}
	if slash < 0 {
		return "", false, false
	}
	// Numerator: the digit placeholders just before the slash; integer
	// part: digit placeholders before those, separated by a literal.
	numStart := slash
	for numStart > 0 && toks[numStart-1].kind == 'd' {
		numStart--
	}
	hasInt := false
	for _, t := range toks[:numStart] {
		if t.kind == 'd' {
			hasInt = true
		}
	}
	// Denominator: placeholders after the slash, or a fixed number.
	after := strings.SplitN(toks[slash].s, "/", 2)[1]
	fixedDen := 0
	denPh := 0
	denEnd := slash + 1
	if after == "" {
		for denEnd < len(toks) && toks[denEnd].kind == 'd' {
			denPh++
			denEnd++
		}
	} else {
		n := 0
		for n < len(after) && after[n] >= '0' && after[n] <= '9' {
			n++
		}
		fixedDen, _ = strconv.Atoi(after[:n])
	}
	if denPh == 0 && fixedDen <= 0 {
		return "", false, false
	}
	ip, frac := 0.0, v
	if hasInt {
		ip = math.Floor(v)
		frac = v - ip
	}
	var num, den int
	if fixedDen > 0 {
		den = fixedDen
		num = int(math.Round(frac * float64(den)))
	} else {
		maxDen := int(math.Pow(10, float64(min(denPh, 4)))) - 1
		best := math.Inf(1)
		for d := 1; d <= maxDen; d++ {
			n := math.Round(frac * float64(d))
			if e := math.Abs(frac - n/float64(d)); e < best-1e-12 {
				best, num, den = e, int(n), d
			}
		}
	}
	if hasInt && num == den && den > 0 {
		ip++
		num = 0
	}
	pad := func(s string, ph []fmtToken, left bool) string {
		for len(s) < len(ph) {
			c := ph[len(ph)-len(s)-1].s
			if !left {
				c = ph[len(s)].s
			}
			switch c {
			case "0":
				c = "0"
			case "?":
				c = " "
			default:
				c = ""
			}
			if c == "" {
				break
			}
			if left {
				s = c + s
			} else {
				s += c
			}
		}
		return s
	}
	var b strings.Builder
	intDone := false
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch {
		case i >= numStart && i < slash:
			if i == numStart {
				ns := strconv.Itoa(num)
				if hasInt && num == 0 {
					ns = ""
				}
				b.WriteString(pad(ns, toks[numStart:slash], true))
			}
		case i == slash:
			if hasInt && num == 0 {
				b.WriteString(strings.Repeat(" ", len(t.s)))
			} else {
				b.WriteString(t.s)
			}
		case i > slash && i < denEnd:
			if i == slash+1 {
				ds := strconv.Itoa(den)
				if hasInt && num == 0 {
					ds = ""
				}
				b.WriteString(pad(ds, toks[slash+1:denEnd], false))
			}
		case t.kind == 'd':
			if !intDone {
				intDone = true
				is := strconv.Itoa(int(ip))
				if ip == 0 && num != 0 {
					is = ""
				}
				var ph []fmtToken
				for _, u := range toks[:numStart] {
					if u.kind == 'd' {
						ph = append(ph, u)
					}
				}
				b.WriteString(pad(is, ph, true))
			}
		case t.kind == 'l':
			b.WriteString(t.s)
		}
	}
	return b.String(), ip == 0 && num == 0, true
}

// pad64 formats n with at least w digits.
func pad64(n int64, w int) string {
	s := strconv.FormatInt(n, 10)
	for len(s) < w {
		s = "0" + s
	}
	return s
}
