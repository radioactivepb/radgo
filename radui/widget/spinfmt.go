package widget

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/intl/number"
)

// spinFmt formats and parses numbers for one locale and number of
// decimals. There is no parser in intl/number, so the symbols are read
// off its output once: digits from formatting 0 to 9, the separators from
// 1234567.5, the group sizes from 12345678901 and the minus sign from -1.
type spinFmt struct {
	tag      string
	decimals int
	f        *number.Formatter
	digits   map[rune]rune // native digit -> ASCII
	decimal  string
	group    string
	minus    string // the locale's minus sign, without bidi marks
	// Digits in the last group and in the groups before it: 3 and 3 in
	// most locales, 3 and 2 in en-IN, 2 and 2 in tok.
	lastGroup, midGroup int
}

func isBidiMark(r rune) bool { return r == '‎' || r == '‏' || r == '؜' }

func stripBidi(s string) string {
	return strings.Map(func(r rune) rune {
		if isBidiMark(r) {
			return -1
		}
		return r
	}, s)
}

func newSpinFmt(tag string, decimals int) *spinFmt {
	f, err := plainNumber(tag, number.Options{
		MinimumFractionDigits: number.Int(decimals),
		MaximumFractionDigits: number.Int(decimals),
	})
	if err != nil {
		return nil
	}
	sf := &spinFmt{tag: tag, decimals: decimals, f: f, digits: map[rune]rune{}, minus: "-"}
	one, _ := plainNumber(tag, number.Options{UseGrouping: "always"})
	for d := 0; d <= 9; d++ {
		for _, r := range stripBidi(one.FormatInt(int64(d))) {
			sf.digits[r] = rune('0' + d)
		}
	}
	for _, p := range one.FormatToParts(1234567.5) {
		switch p.Type {
		case "decimal":
			sf.decimal = stripBidi(p.Value)
		case "group":
			sf.group = stripBidi(p.Value)
		}
	}
	// The integer parts of an 11-digit number: the last is the size of
	// the last group, the one before it the size of the middle groups.
	sf.lastGroup, sf.midGroup = 3, 3
	var sizes []int
	for _, p := range one.FormatToParts(12345678901) {
		if p.Type == "integer" {
			sizes = append(sizes, utf8.RuneCountInString(stripBidi(p.Value)))
		}
	}
	if n := len(sizes); n >= 3 && sizes[n-1] > 0 && sizes[n-2] > 0 {
		sf.lastGroup, sf.midGroup = sizes[n-1], sizes[n-2]
	}
	for _, p := range one.FormatToParts(-1) {
		if p.Type == "minusSign" {
			if m := stripBidi(p.Value); m != "" {
				sf.minus = m
			}
		}
	}
	return sf
}

func (sf *spinFmt) format(v float64) string { return sf.f.Format(v) }

// isSpace reports whether r is a space a locale may group digits with.
func isSpace(r rune) bool {
	return r == ' ' || r == ' ' || r == ' ' || r == ' '
}

// parse reads text in the locale's notation. A group separator counts
// only when groups of the right size follow it (the last of exactly the
// locale's size, three digits nearly everywhere), so "7.5" or "3.14" in
// a locale that groups with "." is not read as 75 or 314; the caller
// then falls back to ASCII parsing.
func (sf *spinFmt) parse(text string) (float64, bool) {
	t := strings.TrimSpace(stripBidi(text))
	if t == "" {
		return 0, false
	}
	if strings.ContainsAny(sf.group, "'‘’ʼ") && sf.group != "" {
		// Swiss grouping is an apostrophe, ASCII or U+2019 depending on
		// the data; keyboards type either, so they all mean the group.
		t = strings.NewReplacer("'", sf.group, "‘", sf.group, "’", sf.group, "ʼ", sf.group).Replace(t)
	}
	// Sign: the locale's minus or "-" or U+2212, before or after the
	// digits; "+" is accepted at the start.
	neg := false
	for _, m := range []string{sf.minus, "-", "−"} {
		if m == "" {
			continue
		}
		if strings.HasPrefix(t, m) {
			neg, t = true, strings.TrimSpace(strings.TrimPrefix(t, m))
			break
		}
		if strings.HasSuffix(t, m) {
			neg, t = true, strings.TrimSpace(strings.TrimSuffix(t, m))
			break
		}
	}
	if !neg {
		t = strings.TrimPrefix(t, "+")
	}
	// Split at the decimal separator (the first; a second one fails).
	ip, fp := t, ""
	if sf.decimal != "" {
		if i := strings.Index(t, sf.decimal); i >= 0 {
			ip, fp = t[:i], t[i+len(sf.decimal):]
			if strings.Contains(fp, sf.decimal) {
				return 0, false
			}
		}
	}
	var b strings.Builder
	digitsSince := -1 // digits since the last group separator
	// A group between two separators has 2 or 3 digits (en-IN groups
	// lakhs by two) or the locale's own size; the last has exactly the
	// locale's size, 3 nearly everywhere, so "3.14" or "0.50" typed in a
	// locale that groups with "." are not read as 314 and 50.
	lo, hi := min(2, sf.midGroup, sf.lastGroup), max(3, sf.midGroup, sf.lastGroup)
	flush := func() bool { return digitsSince < 0 || (digitsSince >= lo && digitsSince <= hi) }
	rest := ip
	for rest != "" {
		if sf.group != "" && strings.HasPrefix(rest, sf.group) {
			if b.Len() == 0 || !flush() {
				return 0, false
			}
			digitsSince = 0
			rest = rest[len(sf.group):]
			continue
		}
		r, n := utf8.DecodeRuneInString(rest)
		if d, ok := sf.digits[r]; ok {
			b.WriteRune(d)
		} else if r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else if sf.group != "" && isSpace(r) && sf.group != "" && isSpace([]rune(sf.group)[0]) {
			// any space stands for a space separator
			if b.Len() == 0 || !flush() {
				return 0, false
			}
			digitsSince = 0
			rest = rest[n:]
			continue
		} else {
			return 0, false
		}
		if digitsSince >= 0 {
			digitsSince++
		}
		rest = rest[n:]
	}
	if digitsSince >= 0 && digitsSince != sf.lastGroup {
		return 0, false
	}
	var fb strings.Builder
	for _, r := range fp {
		if d, ok := sf.digits[r]; ok {
			fb.WriteRune(d)
		} else if r >= '0' && r <= '9' {
			fb.WriteRune(r)
		} else {
			return 0, false
		}
	}
	if b.Len() == 0 && fb.Len() == 0 {
		return 0, false
	}
	s := b.String()
	if s == "" {
		s = "0"
	}
	if fb.Len() > 0 {
		s += "." + fb.String()
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(v, 0) {
		return 0, false
	}
	if neg {
		v = -v
	}
	return v, true
}

// localeFmt returns the formatter for the current locale and decimals,
// or nil if the locale has none.
func (s *SpinBox) localeFmt() *spinFmt {
	tag := resolveLocale(s.Locale, s.Root(), "LC_NUMERIC").String()
	d := max(0, s.Decimals)
	if s.nf == nil || s.nf.tag != tag || s.nf.decimals != d {
		// On failure drop the old formatter: the previous locale's
		// notation must not outlive the change, so the SpinBox falls
		// back to ASCII.
		s.nf = newSpinFmt(tag, d)
	}
	return s.nf
}
