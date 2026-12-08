package number

import (
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/intl/plural"
)

// RangePart is a part of a formatted range. Source is "startRange" or
// "endRange" for text that belongs to one of the two numbers and "shared"
// for text that belongs to both (the range separator, and affixes or units
// written once for both).
type RangePart struct {
	Type, Value, Source string
}

// ErrRangeNaN is returned for a range with a NaN end, which
// Intl.NumberFormat.prototype.formatRange rejects with a RangeError.
var ErrRangeNaN = errors.New("number: range end is NaN")

// FormatRange formats the range from x to y as
// Intl.NumberFormat.prototype.formatRange does ("3–5", "$3.00 – $5.00",
// "1–5 km"). Numbers that format the same are shown once with the
// approximately sign ("~5"). x may be greater than y.
func (f *Formatter) FormatRange(x, y float64) (string, error) {
	ps, err := f.FormatRangeToParts(x, y)
	return joinRange(ps), err
}

// FormatRangeToParts is FormatRange returning typed parts.
func (f *Formatter) FormatRangeToParts(x, y float64) ([]RangePart, error) {
	if math.IsNaN(x) || math.IsNaN(y) {
		return nil, ErrRangeNaN
	}
	return f.rangeParts(fromFloat(x), fromFloat(y), x == y), nil
}

// FormatRangeBig formats a range of big integers exactly.
func (f *Formatter) FormatRangeBig(x, y *big.Int) string {
	dx, dy := fromBig(x), fromBig(y)
	return joinRange(f.rangeParts(dx, dy, formattableEqual(dx, dy)))
}

// FormatRangeString formats a range of decimal strings exactly, as
// formatRange does for string arguments.
func (f *Formatter) FormatRangeString(x, y string) (string, error) {
	ps, err := f.FormatRangeStringToParts(x, y)
	return joinRange(ps), err
}

// FormatRangeStringToParts is FormatRangeString returning typed parts.
func (f *Formatter) FormatRangeStringToParts(x, y string) ([]RangePart, error) {
	dx, err := f.mathValue(x)
	if err != nil {
		return nil, err
	}
	dy, err := f.mathValue(y)
	if err != nil {
		return nil, err
	}
	if dx.nan || dy.nan {
		return nil, ErrRangeNaN
	}
	return f.rangeParts(dx, dy, formattableEqual(dx, dy)), nil
}

// formattableEqual is ICU's Formattable equality for exact values: values
// that fit an int64 compare exactly, others as doubles, and the two kinds
// never equal each other.
func formattableEqual(x, y decimal) bool {
	ix, okx := x.int64()
	iy, oky := y.int64()
	if okx || oky {
		return okx && oky && ix == iy
	}
	fx, _ := strconv.ParseFloat(x.String(), 64)
	fy, _ := strconv.ParseFloat(y.String(), 64)
	return fx == fy
}

func joinRange(ps []RangePart) string {
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(p.Value)
	}
	return b.String()
}

func partsEqual(a, b []Part) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func codePoints(ps []Part) int {
	n := 0
	for _, p := range ps {
		n += utf8.RuneCountInString(p.Value)
	}
	return n
}

// isPatternSpace is ICU's PatternProps::isWhiteSpace.
func isPatternSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x85, 0x200e, 0x200f, 0x2028, 0x2029:
		return true
	}
	return false
}

// sameNumber reports whether two numbers rounded to the same value (ICU's
// DecimalQuantity equality after rounding).
func sameNumber(a, b layers) bool {
	if a.inf != b.inf {
		return false
	}
	if a.neg != b.neg {
		return false
	}
	if a.inf {
		return true
	}
	return a.exp == b.exp && a.shown.ip == b.shown.ip && a.shown.fp == b.shown.fp
}

// rangeParts follows ICU's NumberRangeFormatterImpl with the settings V8
// uses: collapse "auto" and identity fallback "approximately".
//
// equalBefore says whether the two inputs were equal before rounding, as
// ICU's Formattable equality sees them (doubles compare as doubles, so
// -0 equals 0).
func (f *Formatter) rangeParts(x, y decimal, equalBefore bool) []RangePart {
	a, b := f.layers(x, false), f.layers(y, false)
	sameMiddle := partsEqual(a.pre, b.pre) && partsEqual(a.suf, b.suf)
	// Exponents are the inner modifier: equal when the exponents are.
	sameInner := !a.inner || a.exp == b.exp && !a.inf && !b.inf || a.inf && b.inf
	if sameMiddle && sameInner && (equalBefore || sameNumber(a, b)) {
		ap := f.layers(x, true)
		var out []RangePart
		for _, p := range f.single(ap) {
			out = append(out, RangePart{p.Type, p.Value, "shared"})
		}
		return out
	}

	// Collapse: the outer (unit) modifier always matches between two
	// numbers of one formatter; the middle one is written once when the
	// two are equal and longer than one code point.
	collapseOuter := true
	collapseMiddle := sameMiddle && codePoints(a.pre)+codePoints(a.suf) > 1

	pat := f.nuGet("misc", "range")
	if pat == "" {
		pat = "{0}–{1}"
	}
	i0, i1 := strings.Index(pat, "{0}"), strings.Index(pat, "{1}")
	if i0 < 0 || i1 < i0 {
		pat, i0, i1 = "{0}–{1}", 0, 6
	}
	prefix, infix, suffix := pat[:i0], pat[i0+3:i1], pat[i1+3:]
	// ICU's spacing heuristic: when an affix or exponent repeats, make
	// sure the separator has spaces around it. Only the first number's
	// modifiers are looked at.
	repeatMiddle := !collapseMiddle && codePoints(a.pre)+codePoints(a.suf) > 0
	if a.inner || repeatMiddle || (!collapseOuter && a.outer) {
		if r, _ := utf8.DecodeRuneInString(infix); !isPatternSpace(r) {
			infix = " " + infix
		}
		if r, _ := utf8.DecodeLastRuneInString(infix); !isPatternSpace(r) {
			infix += " "
		}
	}

	one := func(L layers) []Part {
		if collapseMiddle {
			return L.num
		}
		return f.middle(L.pre, L.num, L.suf)
	}
	n1, n2 := one(a), one(b)
	body := append(append(append([]Part{}, n1...), Part{"literal", infix}), n2...)
	// ICU applies each shared modifier at the position just after the
	// prefixes already written, and its suffix at the very end, so the
	// result is: range prefix, middle prefix, outer prefix, the numbers,
	// range suffix, middle suffix, outer suffix. It records where each
	// number is as the length of those prefixes; currency spacing that a
	// shared modifier inserts is not counted, which shifts the spans left.
	// V8 reports sources from these spans, so the shift shows in
	// formatRangeToParts and is kept here.
	var mp, ms, op, os []Part
	start := len16(prefix)
	if collapseMiddle {
		start += len16Parts(a.pre)
		mid := f.middle(a.pre, body, a.suf)
		k := indexParts(mid, body)
		mp, ms = mid[:k], mid[k+len(body):]
	}
	if a.outer {
		const mark = "\x00"
		w := f.outer(plural.Range(f.loc, a.cat, b.cat), []Part{{"literal", mark}})
		for i, p := range w {
			if p.Value == mark {
				op, os = w[:i], w[i+1:]
				break
			}
		}
		start += len16Parts(op)
	}
	var all []Part
	for _, ps := range [][]Part{{{"literal", prefix}}, mp, op, body, {{"literal", suffix}}, ms, os} {
		all = append(all, ps...)
	}
	wrapped := mergeLiterals(all)
	span0 := [2]int{start, start + len16Parts(n1)}
	span1 := [2]int{span0[1] + len16(infix), span0[1] + len16(infix) + len16Parts(n2)}

	out := make([]RangePart, 0, len(wrapped))
	pos := 0
	for _, p := range wrapped {
		end := pos + len16(p.Value)
		src := "shared"
		switch {
		case span0[0] <= pos && end <= span0[1]:
			src = "startRange"
		case span1[0] <= pos && end <= span1[1]:
			src = "endRange"
		}
		out = append(out, RangePart{p.Type, p.Value, src})
		pos = end
	}
	return out
}

// len16 is the length of s in UTF-16 code units, which ICU's offsets
// count.
func len16(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func len16Parts(ps []Part) int {
	n := 0
	for _, p := range ps {
		n += len16(p.Value)
	}
	return n
}

// indexParts finds sub inside ps, which was built by adding parts around
// it.
func indexParts(ps, sub []Part) int {
	for i := 0; i+len(sub) <= len(ps); i++ {
		if partsEqual(ps[i:i+len(sub)], sub) {
			return i
		}
	}
	return 0
}
