package css

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// TokenType identifies the kind of a [Token].
type TokenType uint8

// The token types of CSS Syntax Level 3, section 4.
const (
	EOF          TokenType = iota // end of input (never stored in parse results)
	Ident                         // foo
	Function                      // foo(   (Value is the name)
	AtKeyword                     // @foo   (Value is the name)
	Hash                          // #foo   (Value is the name, see HashID)
	String                        // "foo"  (Value is the unescaped text)
	BadString                     // a string broken by a newline
	URL                           // url(foo) (Value is the unescaped URL)
	BadURL                        // a malformed url( token
	Delim                         // any other single code point (Value)
	Number                        // 1.5 (Num, Repr, Integer, Sign)
	Percentage                    // 50% (Num, Repr, Integer, Sign)
	Dimension                     // 10px (Num, Repr, Integer, Sign, Unit)
	UnicodeRange                  // U+0-7F (Start, End); only in unicode-range values
	Whitespace                    // one or more whitespace code points
	CDO                           // <!--
	CDC                           // -->
	Colon                         // :
	Semicolon                     // ;
	Comma                         // ,
	LeftBracket                   // [
	RightBracket                  // ]
	LeftParen                     // (
	RightParen                    // )
	LeftBrace                     // {
	RightBrace                    // }
)

var tokenTypeNames = [...]string{
	EOF: "EOF", Ident: "ident", Function: "function", AtKeyword: "at-keyword",
	Hash: "hash", String: "string", BadString: "bad-string", URL: "url",
	BadURL: "bad-url", Delim: "delim", Number: "number", Percentage: "percentage",
	Dimension: "dimension", UnicodeRange: "unicode-range", Whitespace: "whitespace",
	CDO: "CDO", CDC: "CDC", Colon: "colon", Semicolon: "semicolon", Comma: "comma",
	LeftBracket: "[", RightBracket: "]", LeftParen: "(", RightParen: ")",
	LeftBrace: "{", RightBrace: "}",
}

// String returns the token type's name as the CSS Syntax specification
// writes it, without angle brackets ("ident", "at-keyword", "{").
func (t TokenType) String() string {
	if int(t) < len(tokenTypeNames) {
		return tokenTypeNames[t]
	}
	return "TokenType(" + strconv.Itoa(int(t)) + ")"
}

// A Token is one CSS token. Which fields are meaningful depends on Type;
// the others are zero.
type Token struct {
	Type TokenType

	// Value is the name of an Ident, Function, AtKeyword or Hash, the
	// unescaped contents of a String or URL, or the code point of a
	// Delim. Escapes are already resolved.
	Value string

	// Num is the numeric value of a Number, Percentage or Dimension.
	Num float64
	// Repr is the number as it was written in the source, sign
	// included ("+.5e1"), for Number, Percentage and Dimension.
	Repr string
	// Integer reports the "integer" type flag: the number was written
	// without a fraction or exponent.
	Integer bool
	// Sign is '+' or '-' when the number was written with a sign, else 0.
	Sign byte
	// Unit is the unit of a Dimension ("px"), escapes resolved.
	Unit string

	// HashID reports the "id" type flag of a Hash: its name would also
	// be a valid identifier, so it can be an ID selector.
	HashID bool

	// Start and End are the inclusive code point range of a UnicodeRange.
	Start, End rune

	// Pos and EndPos are byte offsets of the token in the preprocessed
	// source text (see [Tokenizer.Source]).
	Pos, EndPos int
}

// IsIdent reports whether t is an Ident whose value is an ASCII
// case-insensitive match for name.
func (t Token) IsIdent(name string) bool {
	return t.Type == Ident && asciiEqualFold(t.Value, name)
}

// IsDelim reports whether t is the Delim token c.
func (t Token) IsDelim(c rune) bool {
	if t.Type != Delim {
		return false
	}
	r, _ := utf8.DecodeRuneInString(t.Value)
	return r == c
}

// A Tokenizer splits CSS source text into tokens following CSS Syntax
// Level 3 section 4. Comments are dropped. Construct one with
// [NewTokenizer]; the zero value is not usable.
type Tokenizer struct {
	src string
	pos int
	// UnicodeRanges enables <unicode-range-token>s, which the
	// specification allows only inside the value of the @font-face
	// unicode-range descriptor.
	UnicodeRanges bool
}

// NewTokenizer returns a tokenizer for s. The text is preprocessed first
// (CSS Syntax 3.3): CR, FF and CR LF become LF, and NUL, surrogates and
// invalid UTF-8 become U+FFFD.
func NewTokenizer(s string) *Tokenizer {
	return &Tokenizer{src: Preprocess(s)}
}

// Source returns the preprocessed text the tokenizer reads. Token
// positions are offsets into it.
func (z *Tokenizer) Source() string { return z.src }

// Preprocess applies the input preprocessing of CSS Syntax 3.3 to s:
// CR LF, CR and FF become LF, and NUL becomes U+FFFD. Invalid UTF-8 is
// replaced as the WHATWG UTF-8 decoder would. s is returned unchanged
// (without copying) when nothing needs replacing.
func Preprocess(s string) string {
	if strings.IndexAny(s, "\r\f\x00") < 0 && utf8.ValidString(s) {
		return s
	}
	if !utf8.ValidString(s) {
		s = decodeUTF8(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\r':
			b.WriteByte('\n')
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
		case '\f':
			b.WriteByte('\n')
		case 0:
			b.WriteString("�")
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// decodeUTF8 replaces invalid UTF-8 the way the WHATWG decoder does: one
// U+FFFD per maximal subpart of an ill-formed sequence.
func decodeUTF8(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x80 {
			b.WriteByte(c)
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if r != utf8.RuneError || n > 1 {
			b.WriteString(s[i : i+n])
			i += n
			continue
		}
		// Find the maximal subpart: the lead byte plus valid
		// continuation bytes given the lead's constraints.
		need, lo, hi := 0, byte(0x80), byte(0xBF)
		switch {
		case c >= 0xC2 && c <= 0xDF:
			need = 1
		case c == 0xE0:
			need, lo = 2, 0xA0
		case c >= 0xE1 && c <= 0xEC, c == 0xEE, c == 0xEF:
			need = 2
		case c == 0xED:
			need, hi = 2, 0x9F
		case c == 0xF0:
			need, lo = 3, 0x90
		case c >= 0xF1 && c <= 0xF3:
			need = 3
		case c == 0xF4:
			need, hi = 3, 0x8F
		}
		j := i + 1
		for k := 0; k < need && j < len(s); k++ {
			if s[j] < lo || s[j] > hi {
				break
			}
			lo, hi = 0x80, 0xBF
			j++
		}
		b.WriteString("�")
		i = j
	}
	return b.String()
}

// Tokenize returns all tokens of s (without the final EOF).
func Tokenize(s string) []Token {
	z := NewTokenizer(s)
	var toks []Token
	for {
		t := z.Next()
		if t.Type == EOF {
			return toks
		}
		toks = append(toks, t)
	}
}

// at returns the code point at byte offset i, and its width; EOF is -1.
func (z *Tokenizer) at(i int) (rune, int) {
	if i >= len(z.src) {
		return -1, 0
	}
	if c := z.src[i]; c < utf8.RuneSelf {
		return rune(c), 1
	}
	return utf8.DecodeRuneInString(z.src[i:])
}

// peek returns the code point n code points after the current position.
func (z *Tokenizer) peek(n int) rune {
	i := z.pos
	for ; n > 0; n-- {
		_, w := z.at(i)
		if w == 0 {
			return -1
		}
		i += w
	}
	r, _ := z.at(i)
	return r
}

// Next returns the next token; at the end of input it returns a token of
// type EOF.
func (z *Tokenizer) Next() Token {
	z.consumeComments()
	start := z.pos
	t := z.next()
	t.Pos, t.EndPos = start, z.pos
	return t
}

func (z *Tokenizer) consumeComments() {
	for strings.HasPrefix(z.src[z.pos:], "/*") {
		end := strings.Index(z.src[z.pos+2:], "*/")
		if end < 0 {
			z.pos = len(z.src)
			return
		}
		z.pos += 2 + end + 2
	}
}

func (z *Tokenizer) next() Token {
	c, w := z.at(z.pos)
	if w == 0 {
		return Token{Type: EOF}
	}
	switch {
	case isWhitespace(c):
		for {
			c, w := z.at(z.pos)
			if w == 0 || !isWhitespace(c) {
				break
			}
			z.pos += w
		}
		return Token{Type: Whitespace}
	case c == '"' || c == '\'':
		z.pos++
		return z.consumeString(c)
	case c == '#':
		z.pos++
		if r := z.peek(0); isIdentCode(r) || isValidEscape(r, z.peek(1)) {
			id := z.wouldStartIdent(z.peek(0), z.peek(1), z.peek(2))
			return Token{Type: Hash, Value: z.consumeIdentSeq(), HashID: id}
		}
		return Token{Type: Delim, Value: "#"}
	case c == '(':
		z.pos++
		return Token{Type: LeftParen}
	case c == ')':
		z.pos++
		return Token{Type: RightParen}
	case c == '+':
		if startsNumber(c, z.peek(1), z.peek(2)) {
			return z.consumeNumeric()
		}
		z.pos++
		return Token{Type: Delim, Value: "+"}
	case c == ',':
		z.pos++
		return Token{Type: Comma}
	case c == '-':
		if startsNumber(c, z.peek(1), z.peek(2)) {
			return z.consumeNumeric()
		}
		if strings.HasPrefix(z.src[z.pos:], "-->") {
			z.pos += 3
			return Token{Type: CDC}
		}
		if z.wouldStartIdent(c, z.peek(1), z.peek(2)) {
			return z.consumeIdentLike()
		}
		z.pos++
		return Token{Type: Delim, Value: "-"}
	case c == '.':
		if startsNumber(c, z.peek(1), z.peek(2)) {
			return z.consumeNumeric()
		}
		z.pos++
		return Token{Type: Delim, Value: "."}
	case c == ':':
		z.pos++
		return Token{Type: Colon}
	case c == ';':
		z.pos++
		return Token{Type: Semicolon}
	case c == '<':
		if strings.HasPrefix(z.src[z.pos:], "<!--") {
			z.pos += 4
			return Token{Type: CDO}
		}
		z.pos++
		return Token{Type: Delim, Value: "<"}
	case c == '@':
		z.pos++
		if z.wouldStartIdent(z.peek(0), z.peek(1), z.peek(2)) {
			return Token{Type: AtKeyword, Value: z.consumeIdentSeq()}
		}
		return Token{Type: Delim, Value: "@"}
	case c == '[':
		z.pos++
		return Token{Type: LeftBracket}
	case c == '\\':
		if isValidEscape(c, z.peek(1)) {
			return z.consumeIdentLike()
		}
		z.pos++
		return Token{Type: Delim, Value: "\\"}
	case c == ']':
		z.pos++
		return Token{Type: RightBracket}
	case c == '{':
		z.pos++
		return Token{Type: LeftBrace}
	case c == '}':
		z.pos++
		return Token{Type: RightBrace}
	case isDigit(c):
		return z.consumeNumeric()
	case c == 'u' || c == 'U':
		if z.UnicodeRanges && z.peek(1) == '+' && (z.peek(2) == '?' || isHex(z.peek(2))) {
			return z.consumeUnicodeRange()
		}
		return z.consumeIdentLike()
	case isIdentStart(c):
		return z.consumeIdentLike()
	}
	z.pos += w
	return Token{Type: Delim, Value: z.src[z.pos-w : z.pos]}
}

func (z *Tokenizer) consumeString(end rune) Token {
	var b strings.Builder
	runStart := z.pos
	for {
		c, w := z.at(z.pos)
		switch {
		case w == 0:
			b.WriteString(z.src[runStart:z.pos])
			return Token{Type: String, Value: b.String()}
		case c == end:
			b.WriteString(z.src[runStart:z.pos])
			z.pos++
			return Token{Type: String, Value: b.String()}
		case c == '\n':
			return Token{Type: BadString}
		case c == '\\':
			b.WriteString(z.src[runStart:z.pos])
			z.pos++
			switch n, nw := z.at(z.pos); {
			case nw == 0:
			case n == '\n':
				z.pos++
			default:
				b.WriteRune(z.consumeEscape())
			}
			runStart = z.pos
		default:
			z.pos += w
		}
	}
}

// consumeEscape consumes an escaped code point; the backslash is already
// consumed and the escape is known to be valid.
func (z *Tokenizer) consumeEscape() rune {
	c, w := z.at(z.pos)
	if w == 0 {
		return utf8.RuneError
	}
	z.pos += w
	if !isHex(c) {
		return c
	}
	v := hexVal(c)
	for i := 0; i < 5; i++ {
		d, _ := z.at(z.pos)
		if !isHex(d) {
			break
		}
		v = v*16 + hexVal(d)
		z.pos++
	}
	if d, _ := z.at(z.pos); isWhitespace(d) {
		z.pos++
	}
	if v == 0 || (v >= 0xD800 && v <= 0xDFFF) || v > utf8.MaxRune {
		return utf8.RuneError
	}
	return v
}

func (z *Tokenizer) consumeIdentSeq() string {
	start := z.pos
	var b *strings.Builder
	for {
		c, w := z.at(z.pos)
		switch {
		case w != 0 && isIdentCode(c):
			z.pos += w
		case c == '\\' && isValidEscape(c, z.peek(1)):
			if b == nil {
				b = new(strings.Builder)
			}
			b.WriteString(z.src[start:z.pos])
			z.pos++
			b.WriteRune(z.consumeEscape())
			start = z.pos
		default:
			if b == nil {
				return z.src[start:z.pos]
			}
			b.WriteString(z.src[start:z.pos])
			return b.String()
		}
	}
}

func (z *Tokenizer) consumeIdentLike() Token {
	name := z.consumeIdentSeq()
	if c, _ := z.at(z.pos); c != '(' {
		return Token{Type: Ident, Value: name}
	}
	z.pos++
	if !asciiEqualFold(name, "url") {
		return Token{Type: Function, Value: name}
	}
	for isWhitespace(z.peek(0)) && isWhitespace(z.peek(1)) {
		z.pos++
	}
	c0, c1 := z.peek(0), z.peek(1)
	if c0 == '"' || c0 == '\'' || (isWhitespace(c0) && (c1 == '"' || c1 == '\'')) {
		return Token{Type: Function, Value: name}
	}
	return z.consumeURL()
}

func (z *Tokenizer) skipWhitespace() {
	for {
		c, w := z.at(z.pos)
		if w == 0 || !isWhitespace(c) {
			return
		}
		z.pos++
	}
}

func (z *Tokenizer) consumeURL() Token {
	var b strings.Builder
	z.skipWhitespace()
	for {
		c, w := z.at(z.pos)
		switch {
		case w == 0:
			return Token{Type: URL, Value: b.String()}
		case c == ')':
			z.pos++
			return Token{Type: URL, Value: b.String()}
		case isWhitespace(c):
			z.skipWhitespace()
			switch c, w := z.at(z.pos); {
			case w == 0:
				return Token{Type: URL, Value: b.String()}
			case c == ')':
				z.pos++
				return Token{Type: URL, Value: b.String()}
			}
			z.consumeBadURLRemnants()
			return Token{Type: BadURL}
		case c == '"' || c == '\'' || c == '(' || isNonPrintable(c):
			z.pos += w
			z.consumeBadURLRemnants()
			return Token{Type: BadURL}
		case c == '\\':
			if isValidEscape(c, z.peek(1)) {
				z.pos++
				b.WriteRune(z.consumeEscape())
				continue
			}
			z.pos++
			z.consumeBadURLRemnants()
			return Token{Type: BadURL}
		default:
			b.WriteString(z.src[z.pos : z.pos+w])
			z.pos += w
		}
	}
}

func (z *Tokenizer) consumeBadURLRemnants() {
	for {
		c, w := z.at(z.pos)
		if w == 0 {
			return
		}
		if c == ')' {
			z.pos++
			return
		}
		if c == '\\' && isValidEscape(c, z.peek(1)) {
			z.pos++
			z.consumeEscape()
			continue
		}
		z.pos += w
	}
}

func (z *Tokenizer) consumeNumeric() Token {
	t := z.consumeNumber()
	if z.wouldStartIdent(z.peek(0), z.peek(1), z.peek(2)) {
		t.Type = Dimension
		t.Unit = z.consumeIdentSeq()
		return t
	}
	if c, _ := z.at(z.pos); c == '%' {
		z.pos++
		t.Type = Percentage
	}
	return t
}

func (z *Tokenizer) consumeNumber() Token {
	t := Token{Type: Number, Integer: true}
	start := z.pos
	if c := z.src[z.pos]; c == '+' || c == '-' {
		t.Sign = c
		z.pos++
	}
	z.digits()
	if z.pos+1 < len(z.src) && z.src[z.pos] == '.' && isDigit(rune(z.src[z.pos+1])) {
		z.pos++
		z.digits()
		t.Integer = false
	}
	if z.pos < len(z.src) && (z.src[z.pos] == 'e' || z.src[z.pos] == 'E') {
		i := z.pos + 1
		if i < len(z.src) && (z.src[i] == '+' || z.src[i] == '-') {
			i++
		}
		if i < len(z.src) && isDigit(rune(z.src[i])) {
			z.pos = i
			z.digits()
			t.Integer = false
		}
	}
	t.Repr = z.src[start:z.pos]
	t.Num = parseNumber(t.Repr)
	return t
}

func (z *Tokenizer) digits() {
	for z.pos < len(z.src) && isDigit(rune(z.src[z.pos])) {
		z.pos++
	}
}

// parseNumber converts the text of a CSS number. Values beyond float64
// range are clamped to the largest finite value.
func parseNumber(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	if math.IsInf(v, 0) {
		return math.Copysign(math.MaxFloat64, v)
	}
	return v
}

func (z *Tokenizer) consumeUnicodeRange() Token {
	z.pos += 2 // "u+"
	start := z.pos
	for z.pos-start < 6 && z.pos < len(z.src) && isHex(rune(z.src[z.pos])) {
		z.pos++
	}
	for z.pos-start < 6 && z.pos < len(z.src) && z.src[z.pos] == '?' {
		z.pos++
	}
	first := z.src[start:z.pos]
	if strings.IndexByte(first, '?') >= 0 {
		lo, _ := strconv.ParseUint(strings.ReplaceAll(first, "?", "0"), 16, 32)
		hi, _ := strconv.ParseUint(strings.ReplaceAll(first, "?", "F"), 16, 32)
		return Token{Type: UnicodeRange, Start: rune(lo), End: rune(hi)}
	}
	lo, _ := strconv.ParseUint(first, 16, 32)
	if z.pos+1 < len(z.src) && z.src[z.pos] == '-' && isHex(rune(z.src[z.pos+1])) {
		z.pos++
		s := z.pos
		for z.pos-s < 6 && z.pos < len(z.src) && isHex(rune(z.src[z.pos])) {
			z.pos++
		}
		hi, _ := strconv.ParseUint(z.src[s:z.pos], 16, 32)
		return Token{Type: UnicodeRange, Start: rune(lo), End: rune(hi)}
	}
	return Token{Type: UnicodeRange, Start: rune(lo), End: rune(lo)}
}

// wouldStartIdent is "check if three code points would start an ident
// sequence".
func (z *Tokenizer) wouldStartIdent(a, b, c rune) bool {
	switch {
	case a == '-':
		return isIdentStart(b) || b == '-' || isValidEscape(b, c)
	case isIdentStart(a):
		return true
	case a == '\\':
		return isValidEscape(a, b)
	}
	return false
}

func startsNumber(a, b, c rune) bool {
	switch {
	case a == '+' || a == '-':
		return isDigit(b) || (b == '.' && isDigit(c))
	case a == '.':
		return isDigit(b)
	}
	return isDigit(a)
}

func isValidEscape(a, b rune) bool { return a == '\\' && b != '\n' }

func isWhitespace(c rune) bool { return c == '\n' || c == '\t' || c == ' ' }
func isDigit(c rune) bool      { return c >= '0' && c <= '9' }
func isHex(c rune) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func hexVal(c rune) rune {
	switch {
	case c <= '9':
		return c - '0'
	case c >= 'a':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}

func isNonASCIIIdent(c rune) bool {
	switch {
	case c == 0xB7, c >= 0xC0 && c <= 0xD6, c >= 0xD8 && c <= 0xF6,
		c >= 0xF8 && c <= 0x37D, c >= 0x37F && c <= 0x1FFF,
		c == 0x200C, c == 0x200D, c == 0x203F, c == 0x2040,
		c >= 0x2070 && c <= 0x218F, c >= 0x2C00 && c <= 0x2FEF,
		c >= 0x3001 && c <= 0xD7FF, c >= 0xF900 && c <= 0xFDCF,
		c >= 0xFDF0 && c <= 0xFFFD, c >= 0x10000:
		return true
	}
	return false
}

func isIdentStart(c rune) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || (c >= 0x80 && isNonASCIIIdent(c))
}

func isIdentCode(c rune) bool { return isIdentStart(c) || isDigit(c) || c == '-' }

func isNonPrintable(c rune) bool {
	return (c >= 0 && c <= 8) || c == 0x0B || (c >= 0x0E && c <= 0x1F) || c == 0x7F
}

// asciiEqualFold reports whether a and b are equal under ASCII case
// folding (CSS keywords never fold non-ASCII letters).
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
