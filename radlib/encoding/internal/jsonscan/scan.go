// Package jsonscan validates JSON text and its dialects (comments,
// trailing commas, a byte order mark) in one linear pass, reporting the
// tokens it finds, for the JSON packages under encoding/. It is internal:
// its API changes with its users.
package jsonscan

import (
	"errors"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// Dialect is a set of extensions to RFC 8259.
type Dialect uint16

// The extensions.
const (
	Comments       Dialect = 1 << iota // "//" to end of line, "/* */"
	TrailingCommas                     // one comma after the last element or member
	BOM                                // a leading U+FEFF is ignored
)

// ErrDuplicateName is the Err of an *Error for an object with two members
// of equal name. Its message has no package name because it is shared by
// several packages.
var ErrDuplicateName = errors.New("json: duplicate object member")

// LimitError reports a limit that was exceeded.
type LimitError struct {
	Limit string // "MaxSize" or "MaxDepth"
	Max   int64
}

func (e *LimitError) Error() string {
	return "over " + e.Limit + " (" + strconv.FormatInt(e.Max, 10) + ")"
}

// Error is a problem found while scanning.
type Error struct {
	Offset int64  // byte offset of the problem
	Msg    string // lower case, without position
	Err    error  // *LimitError, ErrDuplicateName or nil
}

func (e *Error) Error() string { return e.Msg }

// Config says what Scan accepts. Limits must already have their
// defaults applied.
type Config struct {
	Dialect             Dialect
	MaxSize             int64
	MaxDepth            int
	AllowDuplicateNames bool
	AllowEmpty          bool
}

// Kind is the kind of a Token.
type Kind uint8

// The token kinds.
const (
	ObjectStart Kind = iota
	ObjectEnd
	ArrayStart
	ArrayEnd
	Name
	String
	Number
	True
	False
	Null
	Comment
	TrailingComma
	ByteOrderMark
)

// Token is one token of the input: src[Start:End].
type Token struct {
	Kind       Kind
	Start, End int64
}

// scanner holds the state of one Scan.
type scanner struct {
	src   []byte
	i     int
	cfg   *Config
	visit func(Token)
	depth int
	names []map[string]int64 // per open object: unescaped name -> offset
}

// Scan validates src as one document (a value with only whitespace and
// comments around it) and calls visit, when not nil, for every token in
// order. Errors are *Error.
func Scan(src []byte, cfg *Config, visit func(Token)) error {
	if int64(len(src)) > cfg.MaxSize {
		return &Error{Offset: cfg.MaxSize, Msg: "input longer than MaxSize (" + strconv.FormatInt(cfg.MaxSize, 10) + " bytes)",
			Err: &LimitError{"MaxSize", cfg.MaxSize}}
	}
	s := &scanner{src: src, cfg: cfg, visit: visit}
	if cfg.Dialect&BOM != 0 && len(src) >= 3 && src[0] == 0xef && src[1] == 0xbb && src[2] == 0xbf {
		s.emit(ByteOrderMark, 0, 3)
		s.i = 3
	}
	if err := s.space(); err != nil {
		return err
	}
	if s.i == len(src) {
		if cfg.AllowEmpty {
			return nil
		}
		return s.errorf(s.i, "empty document")
	}
	if err := s.value(); err != nil {
		return err
	}
	if err := s.space(); err != nil {
		return err
	}
	if s.i < len(src) {
		return s.errorf(s.i, "invalid character "+quoteChar(src[s.i:])+" after top-level value")
	}
	return nil
}

func (s *scanner) emit(k Kind, start, end int) {
	if s.visit != nil {
		s.visit(Token{k, int64(start), int64(end)})
	}
}

func (s *scanner) errorf(off int, msg string) error {
	return &Error{Offset: int64(off), Msg: msg}
}

// quoteChar describes the character at the start of b for a message.
func quoteChar(b []byte) string {
	r, n := utf8.DecodeRune(b)
	if r == utf8.RuneError && n <= 1 {
		return "byte 0x" + strconv.FormatUint(uint64(b[0]), 16)
	}
	if r < 0x20 || r == 0x7f {
		return "control character " + strconv.QuoteRune(r)
	}
	return strconv.QuoteRune(r)
}

// space skips whitespace and, with Comments, comments.
func (s *scanner) space() error {
	for s.i < len(s.src) {
		switch c := s.src[s.i]; c {
		case ' ', '\t', '\n', '\r':
			s.i++
		case '/':
			if s.cfg.Dialect&Comments == 0 {
				return s.errorf(s.i, "comments are not allowed")
			}
			if err := s.comment(); err != nil {
				return err
			}
		default:
			return nil
		}
	}
	return nil
}

// comment reads a comment at s.i, which holds '/'.
func (s *scanner) comment() error {
	start := s.i
	if s.i+1 >= len(s.src) {
		return s.errorf(s.i, "unexpected end of input after '/'")
	}
	switch s.src[s.i+1] {
	case '/':
		s.i += 2
		for s.i < len(s.src) && s.src[s.i] != '\n' && s.src[s.i] != '\r' {
			if err := s.utf8Char(); err != nil {
				return err
			}
		}
	case '*':
		s.i += 2
		for {
			if s.i+1 >= len(s.src) {
				return s.errorf(start, "unterminated block comment")
			}
			if s.src[s.i] == '*' && s.src[s.i+1] == '/' {
				s.i += 2
				break
			}
			if err := s.utf8Char(); err != nil {
				return err
			}
		}
	default:
		return s.errorf(s.i, "invalid character '/' (a comment starts with // or /*)")
	}
	s.emit(Comment, start, s.i)
	return nil
}

// utf8Char steps over one UTF-8 character, rejecting invalid UTF-8.
func (s *scanner) utf8Char() error {
	c := s.src[s.i]
	if c < utf8.RuneSelf {
		s.i++
		return nil
	}
	r, n := utf8.DecodeRune(s.src[s.i:])
	if r == utf8.RuneError && n <= 1 {
		return s.errorf(s.i, "invalid UTF-8")
	}
	s.i += n
	return nil
}

// frame is an open array or object.
type frame struct {
	object bool
	count  int // elements or members so far
}

// value reads one value at s.i. It keeps an explicit stack, so nesting
// depth does not grow the goroutine stack.
func (s *scanner) value() error {
	var stack []frame
	for {
		// Expect a value.
		if s.i >= len(s.src) {
			return s.errorf(s.i, "unexpected end of input")
		}
		switch c := s.src[s.i]; {
		case c == '{' || c == '[':
			if len(stack) >= s.cfg.MaxDepth {
				return &Error{Offset: int64(s.i), Msg: "nesting deeper than MaxDepth (" + strconv.Itoa(s.cfg.MaxDepth) + " levels)",
					Err: &LimitError{"MaxDepth", int64(s.cfg.MaxDepth)}}
			}
			obj := c == '{'
			if obj {
				s.emit(ObjectStart, s.i, s.i+1)
				if !s.cfg.AllowDuplicateNames {
					s.names = append(s.names, nil)
				}
			} else {
				s.emit(ArrayStart, s.i, s.i+1)
			}
			s.i++
			stack = append(stack, frame{object: obj})
			if err := s.space(); err != nil {
				return err
			}
			if s.i < len(s.src) && (s.src[s.i] == '}' && obj || s.src[s.i] == ']' && !obj) {
				goto closeContainer
			}
			if obj {
				if err := s.member(); err != nil {
					return err
				}
			}
			continue
		case c == '"':
			if err := s.str(String); err != nil {
				return err
			}
		case c == '-' || c >= '0' && c <= '9':
			if err := s.number(); err != nil {
				return err
			}
		case c == 't':
			if err := s.literal("true", True); err != nil {
				return err
			}
		case c == 'f':
			if err := s.literal("false", False); err != nil {
				return err
			}
		case c == 'n':
			if err := s.literal("null", Null); err != nil {
				return err
			}
		default:
			return s.errorf(s.i, "invalid character "+quoteChar(s.src[s.i:])+" looking for beginning of value")
		}

	afterValue:
		if len(stack) == 0 {
			return nil
		}
		if err := s.space(); err != nil {
			return err
		}
		{
			top := &stack[len(stack)-1]
			top.count++
			if s.i >= len(s.src) {
				return s.errorf(s.i, "unexpected end of input")
			}
			c := s.src[s.i]
			end := byte(']')
			if top.object {
				end = '}'
			}
			switch c {
			case ',':
				comma := s.i
				s.i++
				if err := s.space(); err != nil {
					return err
				}
				if s.i < len(s.src) && s.src[s.i] == end {
					if s.cfg.Dialect&TrailingCommas == 0 {
						return s.errorf(comma, "trailing comma")
					}
					s.emit(TrailingComma, comma, comma+1)
					goto closeContainer
				}
				if top.object {
					if err := s.member(); err != nil {
						return err
					}
				}
				continue
			case end:
				goto closeContainer
			default:
				what := "array element"
				if top.object {
					what = "object member"
				}
				return s.errorf(s.i, "invalid character "+quoteChar(s.src[s.i:])+" after "+what)
			}
		}

	closeContainer:
		{
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.object {
				s.emit(ObjectEnd, s.i, s.i+1)
				if !s.cfg.AllowDuplicateNames {
					s.names = s.names[:len(s.names)-1]
				}
			} else {
				s.emit(ArrayEnd, s.i, s.i+1)
			}
			s.i++
			goto afterValue
		}
	}
}

// member reads a name and its colon at s.i, leaving s.i at the value.
func (s *scanner) member() error {
	if s.i >= len(s.src) {
		return s.errorf(s.i, "unexpected end of input")
	}
	if s.src[s.i] != '"' {
		return s.errorf(s.i, "invalid character "+quoteChar(s.src[s.i:])+" looking for beginning of object key string")
	}
	start := s.i
	if err := s.str(Name); err != nil {
		return err
	}
	if !s.cfg.AllowDuplicateNames {
		name, _ := Unquote(s.src[start:s.i])
		m := s.names[len(s.names)-1]
		if m == nil {
			m = make(map[string]int64)
			s.names[len(s.names)-1] = m
		}
		if first, ok := m[name]; ok {
			return &Error{Offset: int64(start), Msg: "duplicate key " + strconv.Quote(name),
				Err: &dupError{first}}
		}
		m[name] = int64(start)
	}
	if err := s.space(); err != nil {
		return err
	}
	if s.i >= len(s.src) {
		return s.errorf(s.i, "unexpected end of input")
	}
	if s.src[s.i] != ':' {
		return s.errorf(s.i, "invalid character "+quoteChar(s.src[s.i:])+" after object key")
	}
	s.i++
	return s.space()
}

// dupError carries the first occurrence of a duplicate name until
// Scan's caller adds its line and column to the message; it
// matches ErrDuplicateName.
type dupError struct{ first int64 }

func (e *dupError) Error() string        { return ErrDuplicateName.Error() }
func (e *dupError) Is(target error) bool { return target == ErrDuplicateName }

// FirstOffset returns the offset of the first occurrence of a duplicate
// name reported by err, and whether err is such a report.
func FirstOffset(err error) (int64, bool) {
	var d *dupError
	if errors.As(err, &d) {
		return d.first, true
	}
	return 0, false
}

func (s *scanner) literal(lit string, k Kind) error {
	start := s.i
	for j := 0; j < len(lit); j++ {
		if s.i >= len(s.src) {
			return s.errorf(s.i, "unexpected end of input in literal "+lit)
		}
		if s.src[s.i] != lit[j] {
			return s.errorf(s.i, "invalid character "+quoteChar(s.src[s.i:])+" in literal "+lit)
		}
		s.i++
	}
	s.emit(k, start, s.i)
	return nil
}

func (s *scanner) number() error {
	start := s.i
	digits := func() int {
		n := 0
		for s.i < len(s.src) && s.src[s.i] >= '0' && s.src[s.i] <= '9' {
			s.i++
			n++
		}
		return n
	}
	bad := func() error {
		if s.i >= len(s.src) {
			return s.errorf(s.i, "unexpected end of input in number")
		}
		return s.errorf(s.i, "invalid character "+quoteChar(s.src[s.i:])+" in number")
	}
	if s.src[s.i] == '-' {
		s.i++
	}
	if s.i < len(s.src) && s.src[s.i] == '0' {
		s.i++
	} else if digits() == 0 {
		return bad()
	}
	if s.i < len(s.src) && s.src[s.i] == '.' {
		s.i++
		if digits() == 0 {
			return bad()
		}
	}
	if s.i < len(s.src) && (s.src[s.i] == 'e' || s.src[s.i] == 'E') {
		s.i++
		if s.i < len(s.src) && (s.src[s.i] == '+' || s.src[s.i] == '-') {
			s.i++
		}
		if digits() == 0 {
			return bad()
		}
	}
	s.emit(Number, start, s.i)
	return nil
}

func (s *scanner) str(k Kind) error {
	start := s.i
	s.i++
	for {
		if s.i >= len(s.src) {
			return s.errorf(start, "unterminated string")
		}
		c := s.src[s.i]
		switch {
		case c == '"':
			s.i++
			s.emit(k, start, s.i)
			return nil
		case c == '\\':
			if s.i+1 >= len(s.src) {
				return s.errorf(start, "unterminated string")
			}
			switch s.src[s.i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				s.i += 2
			case 'u':
				for j := 2; j < 6; j++ {
					if s.i+j >= len(s.src) {
						return s.errorf(start, "unterminated string")
					}
					if !isHex(s.src[s.i+j]) {
						return s.errorf(s.i+j, "invalid character "+quoteChar(s.src[s.i+j:])+" in \\u escape")
					}
				}
				s.i += 6
			default:
				return s.errorf(s.i+1, "invalid escape "+quoteChar(s.src[s.i+1:])+" in string")
			}
		case c < 0x20:
			return s.errorf(s.i, "invalid "+quoteChar(s.src[s.i:])+" in string")
		default:
			if err := s.utf8Char(); err != nil {
				return err
			}
		}
	}
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// LineCol returns the 1-based line and byte column of offset off in src.
// LF, CR and CRLF each end a line.
func LineCol(src []byte, off int64) (line, col int) {
	line, col = 1, 1
	if off > int64(len(src)) {
		off = int64(len(src))
	}
	for i := int64(0); i < off; i++ {
		switch src[i] {
		case '\n':
			line++
			col = 1
		case '\r':
			if i+1 < int64(len(src)) && src[i+1] == '\n' {
				col++ // the LF ends the line
				continue
			}
			line++
			col = 1
		default:
			col++
		}
	}
	return line, col
}

// Unquote returns the value of a JSON string token (with its quotes) as
// encoding/json decodes it: escapes resolved, surrogate pairs combined,
// and lone or mismatched surrogate escapes and invalid UTF-8 replaced by
// U+FFFD. ok is false if raw is not a string token.
func Unquote(raw []byte) (s string, ok bool) {
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return "", false
	}
	raw = raw[1 : len(raw)-1]
	b := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); {
		c := raw[i]
		switch {
		case c == '\\':
			if i+1 >= len(raw) {
				return "", false
			}
			switch raw[i+1] {
			case '"', '\\', '/':
				b = append(b, raw[i+1])
				i += 2
			case 'b':
				b = append(b, '\b')
				i += 2
			case 'f':
				b = append(b, '\f')
				i += 2
			case 'n':
				b = append(b, '\n')
				i += 2
			case 'r':
				b = append(b, '\r')
				i += 2
			case 't':
				b = append(b, '\t')
				i += 2
			case 'u':
				r, ok := hex4(raw[i+2:])
				if !ok {
					return "", false
				}
				i += 6
				if utf16.IsSurrogate(r) {
					if i+1 < len(raw) && raw[i] == '\\' && raw[i+1] == 'u' {
						if r2, ok := hex4(raw[i+2:]); ok {
							if dec := utf16.DecodeRune(r, r2); dec != utf8.RuneError {
								b = utf8.AppendRune(b, dec)
								i += 6
								continue
							}
						}
					}
					r = utf8.RuneError
				}
				b = utf8.AppendRune(b, r)
			default:
				return "", false
			}
		case c < utf8.RuneSelf:
			b = append(b, c)
			i++
		default:
			r, n := utf8.DecodeRune(raw[i:])
			if r == utf8.RuneError && n == 1 {
				b = utf8.AppendRune(b, utf8.RuneError)
			} else {
				b = append(b, raw[i:i+n]...)
			}
			i += n
		}
	}
	return string(b), true
}

func hex4(b []byte) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var r rune
	for _, c := range b[:4] {
		var v byte
		switch {
		case c >= '0' && c <= '9':
			v = c - '0'
		case c >= 'a' && c <= 'f':
			v = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			v = c - 'A' + 10
		default:
			return 0, false
		}
		r = r<<4 | rune(v)
	}
	return r, true
}
