package shade

import (
	"fmt"
	"strconv"
	"strings"
)

// Error is a mistake in the text of an effect.
type Error struct {
	Line, Col int // from 1 on
	Msg       string
}

func (e *Error) Error() string { return fmt.Sprintf("%d:%d: %s", e.Line, e.Col, e.Msg) }

type tokKind uint8

const (
	tEOF tokKind = iota
	tName
	tNumber
	tOp
)

type pos struct{ line, col int }

type token struct {
	kind tokKind
	text string
	pos
	first  bool // on its line
	spaced bool // there is a space before it
	// For numbers.
	num scalar
	val uint32
	// hidden are the macros that made the token, which don't make more of it.
	hidden *hidden
}

// hidden is a list of macros' names.
type hidden struct {
	name string
	next *hidden
}

func (h *hidden) has(name string) bool {
	for ; h != nil; h = h.next {
		if h.name == name {
			return true
		}
	}
	return false
}

func (p pos) fail(format string, a ...any) {
	panic(&Error{p.line, p.col, fmt.Sprintf(format, a...)})
}

// The limits of a text. Real effects have less than a tenth of them.
const (
	maxSource = 1 << 20 // bytes
	maxTokens = 1 << 18 // after macros
	maxNested = 200     // brackets and blocks inside each other
)

var operators = []string{
	"<<=", ">>=",
	"++", "--", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<", ">>", "<=", ">=", "==", "!=", "&&", "||", "^^", "##",
}

func isLetter(c byte) bool {
	return c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// lex splits a text into tokens. The last one is a tEOF.
func lex(src string) []token {
	if len(src) > maxSource {
		pos{1, 1}.fail("the text is longer than %d bytes", maxSource)
	}
	var ts []token
	line, start, i := 1, 0, 0 // start is where the line begins
	first, spaced := true, false
	for i < len(src) {
		c := src[i]
		at := pos{line, i - start + 1}
		switch {
		case c == '\n':
			i++
			line, start, first = line+1, i, true
			continue
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			i++
			spaced = true
			continue
		case c == '\\' && strings.HasPrefix(strings.TrimPrefix(src[i+1:], "\r"), "\n"):
			// The next line belongs to this one.
			i += 1 + strings.IndexByte(src[i+1:], '\n') + 1
			line, start, spaced = line+1, i, true
			continue
		case strings.HasPrefix(src[i:], "//"):
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		case strings.HasPrefix(src[i:], "/*"):
			n := strings.Index(src[i+2:], "*/")
			if n < 0 {
				at.fail("this comment has no end")
			}
			for end := i + 2 + n + 2; i < end; i++ {
				if src[i] == '\n' {
					line, start = line+1, i+1
				}
			}
			spaced = true
			continue
		}
		t := token{pos: at, first: first, spaced: spaced}
		first, spaced = false, false
		from := i
		switch {
		case isLetter(c):
			for i < len(src) && (isLetter(src[i]) || isDigit(src[i])) {
				i++
			}
			t.kind, t.text = tName, src[from:i]
		case isDigit(c) || c == '.' && i+1 < len(src) && isDigit(src[i+1]):
			i = number(src, i, &t)
			t.kind, t.text = tNumber, src[from:i]
		default:
			t.kind, t.text = tOp, src[i:i+1]
			for _, o := range operators {
				if strings.HasPrefix(src[i:], o) {
					t.text = o
					break
				}
			}
			if !strings.Contains("+-*/%<>=!&|^~?:;,.()[]{}#", t.text[:1]) {
				at.fail("%q doesn't belong here", []rune(src[i:])[0])
			}
			i += len(t.text)
		}
		if ts = append(ts, t); len(ts) > maxTokens {
			at.fail("the text is too long")
		}
	}
	return append(ts, token{kind: tEOF, pos: pos{line, i - start + 1}, first: true})
}

// number reads the number at i and returns where it ends.
func number(src string, i int, t *token) int {
	from := i
	digits := func(ok func(byte) bool) {
		for i < len(src) && ok(src[i]) {
			i++
		}
	}
	float := false
	if c := src[i]; c == '0' && i+1 < len(src) && (src[i+1] == 'x' || src[i+1] == 'X') {
		i += 2
		digits(func(c byte) bool { return isDigit(c) || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F' })
	} else {
		digits(isDigit)
		if i < len(src) && src[i] == '.' {
			float = true
			i++
			digits(isDigit)
		}
		if i < len(src) && (src[i] == 'e' || src[i] == 'E') {
			float = true
			i++
			if i < len(src) && (src[i] == '+' || src[i] == '-') {
				i++
			}
			digits(isDigit)
		}
	}
	text := src[from:i]
	bad := func() { t.fail("%s is no number that fits", text) }
	if i < len(src) && (src[i] == 'f' || src[i] == 'F') {
		float = true
		i++
	}
	if float {
		v, err := strconv.ParseFloat(text, 32)
		if err != nil {
			bad()
		}
		t.num, t.val = kFloat, bits(float32(v))
	} else {
		t.num = kInt
		// Octal numbers begin with 0, as in C.
		v, err := strconv.ParseUint(text, 0, 32)
		if err != nil {
			bad()
		}
		t.val = uint32(v)
		if i < len(src) && (src[i] == 'u' || src[i] == 'U') {
			t.num = kUint
			i++
		}
	}
	if i < len(src) && (isLetter(src[i]) || isDigit(src[i])) {
		t.fail("%s%c is no number", text, src[i])
	}
	return i
}
