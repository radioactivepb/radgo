package jsonscan

import "io"

// Splitter finds where the first value of a stream ends, for streaming
// decoders, without validating it: it tracks strings, comments and
// bracket depth, so the work is linear however the stream is cut into
// pieces. The bytes up to the end it reports are then validated with
// Scan, which also reports what is wrong when the Splitter stopped early
// at a byte that cannot start a value.
//
// The zero Splitter is ready for the start of a value; set Dialect first.
type Splitter struct {
	Dialect Dialect

	n       int // bytes of buf examined so far
	st      state
	ret     state // state to return to after a comment or string
	depth   int
	esc     bool // in a string, after a backslash
	star    bool // in a block comment, after '*'
	started bool // a value has started
}

type state uint8

const (
	stSpace  state = iota // before the value
	stSlash               // after '/'
	stLine                // in a // comment
	stBlock               // in a /* comment
	stValue               // inside an array or object
	stString              // inside a string
	stScalar              // in a top-level number or literal
)

// Started reports whether the bytes fed so far contain more than
// whitespace and complete comments.
func (s *Splitter) Started() bool { return s.started }

func isScalarByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' || c == '+' || c == '.'
}

// Feed examines buf, which holds the bytes of the stream from the start
// of the value (with whatever whitespace and comments come before it)
// and grows between calls; only bytes not seen before are examined.
// It returns the number of bytes through the end of the value once that
// end is in buf. Otherwise done is false and the caller reads more, or,
// when atEOF, err is io.EOF if buf held only whitespace and complete
// comments and io.ErrUnexpectedEOF if it ends inside a value or comment.
func (s *Splitter) Feed(buf []byte, atEOF bool) (end int, done bool, err error) {
	if s.n == 0 && s.Dialect&BOM != 0 && s.st == stSpace {
		bom := []byte{0xef, 0xbb, 0xbf}
		k := min(len(buf), 3)
		if string(buf[:k]) == string(bom[:k]) {
			if k < 3 && !atEOF {
				return 0, false, nil
			}
			if k == 3 {
				s.n = 3
			}
		}
	}
	for ; s.n < len(buf); s.n++ {
		c := buf[s.n]
		switch s.st {
		case stSpace:
			switch {
			case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			case c == '/' && s.Dialect&Comments != 0:
				s.st, s.ret = stSlash, stSpace
			case c == '{' || c == '[':
				s.started = true
				s.st, s.depth = stValue, 1
			case c == '"':
				s.started = true
				s.st, s.ret = stString, stSpace
			case isScalarByte(c):
				s.started = true
				s.st = stScalar
			default:
				// Cannot start a value: let Scan say why.
				s.started = true
				return s.n + 1, true, nil
			}
		case stSlash:
			switch c {
			case '/':
				s.st = stLine
			case '*':
				s.st, s.star = stBlock, false
			default:
				if s.ret == stSpace {
					s.started = true
					return s.n + 1, true, nil
				}
				s.st = s.ret
				s.n--
			}
		case stLine:
			if c == '\n' || c == '\r' {
				s.st = s.ret
			}
		case stBlock:
			if s.star && c == '/' {
				s.st = s.ret
			} else {
				s.star = c == '*'
			}
		case stValue:
			switch c {
			case '"':
				s.st, s.ret = stString, stValue
			case '{', '[':
				s.depth++
			case '}', ']':
				s.depth--
				if s.depth == 0 {
					return s.n + 1, true, nil
				}
			case '/':
				if s.Dialect&Comments != 0 {
					s.st, s.ret = stSlash, stValue
				}
			}
		case stString:
			switch {
			case s.esc:
				s.esc = false
			case c == '\\':
				s.esc = true
			case c == '"':
				if s.ret == stSpace {
					return s.n + 1, true, nil
				}
				s.st = s.ret
			}
		case stScalar:
			if !isScalarByte(c) {
				return s.n, true, nil
			}
		}
	}
	if !atEOF {
		return 0, false, nil
	}
	switch {
	case s.st == stScalar:
		return len(buf), true, nil
	case s.st == stSpace, s.st == stLine && s.ret == stSpace:
		return 0, false, io.EOF
	}
	return 0, false, io.ErrUnexpectedEOF
}
