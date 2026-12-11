package css

import (
	"math"
	"strconv"
	"strings"
)

// Serialize returns CSS text for a list of component values that parses
// back to the same values (CSS Syntax 9): an empty comment is inserted
// between tokens that would otherwise run together, such as two idents.
func Serialize(vs []Value) string {
	var b strings.Builder
	writeValues(&b, vs)
	return b.String()
}

// String returns the CSS text of v; see [Serialize].
func (v Value) String() string {
	var b strings.Builder
	writeValue(&b, v)
	return b.String()
}

// String returns the CSS text of t alone; an opening token gives just
// its bracket ("{", "(", "[") or "name(" for a function token.
func (t Token) String() string {
	switch t.Type {
	case LeftBrace:
		return "{"
	case LeftParen:
		return "("
	case LeftBracket:
		return "["
	case Function:
		return serializeIdent(t.Value, true) + "("
	}
	return Value{Token: t}.String()
}

func writeValues(b *strings.Builder, vs []Value) {
	for i := range vs {
		if i > 0 && needsComment(vs[i-1], vs[i]) {
			b.WriteString("/**/")
		}
		writeValue(b, vs[i])
	}
}

// needsComment applies the table in CSS Syntax 9 to the last token of a
// and the first token of b.
func needsComment(a, b Value) bool {
	var row int
	switch a.Type {
	case Ident:
		row = 1
	case AtKeyword, Hash, Dimension:
		row = 2
	case Number:
		row = 3
	case Delim:
		switch a.Value {
		case "#", "-":
			row = 2
		case "@":
			row = 4
		case ".", "+":
			row = 5
		case "/":
			row = 6
		}
	}
	if row == 0 {
		return false
	}
	// Columns: ident function url bad-url "-" number percentage
	// dimension CDC "(" "*" "%".
	col := -1
	switch b.Type {
	case Ident:
		col = 0
	case Function:
		col = 1
	case URL:
		col = 2
	case BadURL:
		col = 3
	case Number:
		col = 5
	case Percentage:
		col = 6
	case Dimension:
		col = 7
	case CDC:
		col = 8
	case LeftParen:
		col = 9
	case Delim:
		switch b.Value {
		case "-":
			col = 4
		case "*":
			col = 10
		case "%":
			col = 11
		}
	}
	if col < 0 {
		return false
	}
	const (
		ident = "xxxxxxxxxx.." // ident row: everything but * and %, plus "("
		other = "xxxxxxxxx..." // at-keyword, hash, dimension, #, -
		num   = "xxxx.xxxx..x"
		at    = "xxxxx...x..."
		dot   = ".....xxx...."
		slash = "..........x."
	)
	table := [...]string{1: ident, 2: other, 3: num, 4: at, 5: dot, 6: slash}
	return table[row][col] == 'x'
}

func writeValue(b *strings.Builder, v Value) {
	switch v.Type {
	case Ident:
		b.WriteString(serializeIdent(v.Value, true))
	case Function:
		b.WriteString(serializeIdent(v.Value, true))
		b.WriteByte('(')
		writeValues(b, v.Children)
		b.WriteByte(')')
	case AtKeyword:
		b.WriteByte('@')
		b.WriteString(serializeIdent(v.Value, true))
	case Hash:
		b.WriteByte('#')
		if v.HashID {
			b.WriteString(serializeIdent(v.Value, true))
		} else {
			writeName(b, v.Value)
		}
	case String:
		b.WriteString(SerializeString(v.Value))
	case BadString:
		b.WriteString("\"\n")
	case URL:
		b.WriteString("url(")
		writeURL(b, v.Value)
		b.WriteByte(')')
	case BadURL:
		b.WriteString("url(()")
	case Delim:
		b.WriteString(v.Value)
		if v.Value == "\\" {
			b.WriteByte('\n')
		}
	case Number, Percentage, Dimension:
		if v.Repr != "" {
			b.WriteString(v.Repr)
		} else {
			b.WriteString(FormatNumber(v.Num))
		}
		switch v.Type {
		case Percentage:
			b.WriteByte('%')
		case Dimension:
			writeUnit(b, v.Unit)
		}
	case UnicodeRange:
		b.WriteString("U+")
		b.WriteString(strconv.FormatInt(int64(v.Start), 16))
		if v.End != v.Start {
			b.WriteByte('-')
			b.WriteString(strconv.FormatInt(int64(v.End), 16))
		}
	case Whitespace:
		b.WriteByte(' ')
	case CDO:
		b.WriteString("<!--")
	case CDC:
		b.WriteString("-->")
	case Colon:
		b.WriteByte(':')
	case Semicolon:
		b.WriteByte(';')
	case Comma:
		b.WriteByte(',')
	case LeftBracket:
		b.WriteByte('[')
		writeValues(b, v.Children)
		b.WriteByte(']')
	case LeftParen:
		b.WriteByte('(')
		writeValues(b, v.Children)
		b.WriteByte(')')
	case LeftBrace:
		b.WriteByte('{')
		writeValues(b, v.Children)
		b.WriteByte('}')
	case RightBracket:
		b.WriteByte(']')
	case RightParen:
		b.WriteByte(')')
	case RightBrace:
		b.WriteByte('}')
	}
}

// writeUnit escapes a dimension's unit so that it cannot be read back as
// part of the number (an "e" followed by digits would be an exponent).
func writeUnit(b *strings.Builder, unit string) {
	if len(unit) > 0 && (unit[0] == 'e' || unit[0] == 'E') {
		r := unit[1:]
		if len(r) > 0 && (r[0] == '+' || r[0] == '-') {
			r = r[1:]
		}
		if len(r) > 0 && r[0] >= '0' && r[0] <= '9' {
			b.WriteString(`\` + strconv.FormatInt(int64(unit[0]), 16) + " ")
			unit = unit[1:]
			writeName(b, unit)
			return
		}
	}
	b.WriteString(serializeIdent(unit, true))
}

// SerializeIdent escapes s as a CSS identifier (CSSOM "serialize an
// identifier", the same as CSS.escape() in browsers). Like browsers it
// leaves all non-ASCII code points unescaped, even the few that CSS
// Syntax no longer accepts in identifiers; [Serialize] escapes those so
// that its output always parses back.
func SerializeIdent(s string) string { return serializeIdent(s, false) }

// EscapeIdent is SerializeIdent that also escapes the non-ASCII code
// points that CSS Syntax 3 no longer counts as identifier code points
// (U+00A0, U+2028 and so on), so that the result always tokenizes back
// to one identifier. Use it to write CSS text that must round-trip.
func EscapeIdent(s string) string { return serializeIdent(s, true) }

func serializeIdent(s string, strict bool) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == 0:
			b.WriteString("�")
		case (r >= 1 && r <= 0x1F) || r == 0x7F:
			writeHexEscape(&b, r)
		case i == 0 && r >= '0' && r <= '9':
			writeHexEscape(&b, r)
		case i == 1 && r >= '0' && r <= '9' && s[0] == '-':
			writeHexEscape(&b, r)
		case i == 0 && r == '-' && len(s) == 1:
			b.WriteString(`\-`)
		case strict && r >= 0x80 && !isNonASCIIIdent(r):
			writeHexEscape(&b, r)
		case r >= 0x80 || r == '-' || r == '_' || (r >= '0' && r <= '9') ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			b.WriteRune(r)
		default:
			b.WriteByte('\\')
			b.WriteRune(r)
		}
	}
	return b.String()
}

// writeName escapes s as a name (any ident code points, no first-char
// restrictions), for unrestricted hashes and the tail of units.
func writeName(b *strings.Builder, s string) {
	for _, r := range s {
		switch {
		case r == 0:
			b.WriteString("�")
		case (r >= 1 && r <= 0x1F) || r == 0x7F:
			writeHexEscape(b, r)
		case r >= 0x80 && !isNonASCIIIdent(r):
			writeHexEscape(b, r)
		case r >= 0x80 || r == '-' || r == '_' || (r >= '0' && r <= '9') ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			b.WriteRune(r)
		default:
			b.WriteByte('\\')
			b.WriteRune(r)
		}
	}
}

// SerializeString quotes s as a CSS string with double quotes (CSSOM
// "serialize a string").
func SerializeString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == 0:
			b.WriteString("�")
		case (r >= 1 && r <= 0x1F) || r == 0x7F:
			writeHexEscape(&b, r)
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// SerializeURL returns s as url("..."), the CSSOM serialization of a URL.
func SerializeURL(s string) string { return "url(" + SerializeString(s) + ")" }

// writeURL escapes the contents of an unquoted url( token.
func writeURL(b *strings.Builder, s string) {
	for _, r := range s {
		switch {
		case r == 0:
			b.WriteString("�")
		case isNonPrintable(r) || isWhitespace(r) || r == '\r' || r == '\f':
			writeHexEscape(b, r)
		case r == '"' || r == '\'' || r == '(' || r == ')' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
}

func writeHexEscape(b *strings.Builder, r rune) {
	b.WriteByte('\\')
	b.WriteString(strconv.FormatInt(int64(r), 16))
	b.WriteByte(' ')
}

// FormatNumber formats a number the way browsers serialize CSS numbers:
// six significant digits, trailing zeros dropped, and an exponent when
// the magnitude rounds to 1e6 or more or rounds to under 1e-4 ("0.5", "123457",
// "1.23457e+08", "1e-07"), like C's %.6g. Negative zero prints as "0".
func FormatNumber(f float64) string {
	if f == 0 || math.IsNaN(f) {
		return "0"
	}
	return strconv.FormatFloat(f, 'g', 6, 64)
}
