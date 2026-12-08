package pdf

import (
	"errors"
	"io"
	"strconv"
)

// maxDepth bounds the nesting of arrays and dictionaries.
const maxDepth = 256

// ErrMalformed is wrapped by errors about broken file structure.
var ErrMalformed = errors.New("pdf: malformed file")

type tokKind uint8

const (
	tEOF tokKind = iota
	tInt
	tReal
	tName
	tString
	tKeyword
	tArrayOpen
	tArrayClose
	tDictOpen
	tDictClose
	tBraceOpen
	tBraceClose
)

type token struct {
	kind tokKind
	i    int64
	f    float64
	s    string
	off  int64 // where the token starts
}

// keyword is a bare word that is not true, false or null: an operator in a
// content stream, or obj/endobj/stream/R in a file.
type keyword string

// lexer reads tokens from an io.ReaderAt through a sliding window, or from
// an in-memory buffer when r is nil.
type lexer struct {
	r    io.ReaderAt
	size int64
	base int64 // offset of buf[0]
	buf  []byte
	pos  int
	back []token
}

func newMemLexer(b []byte) *lexer { return &lexer{buf: b, size: int64(len(b))} }

func newFileLexer(r io.ReaderAt, size, off int64) *lexer {
	return &lexer{r: r, size: size, base: off}
}

const lexChunk = 16 << 10

func (l *lexer) fill() bool {
	if l.r == nil {
		return false
	}
	start := l.base + int64(len(l.buf))
	if start >= l.size {
		return false
	}
	if l.pos > 0 {
		n := copy(l.buf, l.buf[l.pos:])
		l.buf = l.buf[:n]
		l.base += int64(l.pos)
		l.pos = 0
		start = l.base + int64(len(l.buf))
	}
	n := int64(lexChunk)
	if rem := l.size - start; rem < n {
		n = rem
	}
	old := len(l.buf)
	if cap(l.buf)-old < int(n) {
		nb := make([]byte, old, old+int(n)+lexChunk)
		copy(nb, l.buf)
		l.buf = nb
	}
	l.buf = l.buf[:old+int(n)]
	m, err := l.r.ReadAt(l.buf[old:], start)
	l.buf = l.buf[:old+m]
	if m == 0 && err != nil {
		l.r = nil // stop retrying
		return false
	}
	return true
}

func (l *lexer) offset() int64 { return l.base + int64(l.pos) }

func (l *lexer) seek(off int64) {
	l.back = l.back[:0]
	if l.r == nil {
		if off < 0 {
			off = 0
		}
		if off > int64(len(l.buf)) {
			off = int64(len(l.buf))
		}
		l.pos = int(off - l.base)
		return
	}
	if off >= l.base && off <= l.base+int64(len(l.buf)) {
		l.pos = int(off - l.base)
		return
	}
	l.base, l.buf, l.pos = off, l.buf[:0], 0
}

func (l *lexer) peek() (byte, bool) {
	if l.pos >= len(l.buf) && !l.fill() {
		return 0, false
	}
	return l.buf[l.pos], true
}

func (l *lexer) next() (byte, bool) {
	c, ok := l.peek()
	if ok {
		l.pos++
	}
	return c, ok
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isDelim(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func isRegular(c byte) bool { return !isSpace(c) && !isDelim(c) }

func (l *lexer) skipSpace() {
	for {
		c, ok := l.peek()
		if !ok {
			return
		}
		if isSpace(c) {
			l.pos++
			continue
		}
		if c == '%' {
			for {
				c, ok := l.next()
				if !ok || c == '\n' || c == '\r' {
					break
				}
			}
			continue
		}
		return
	}
}

func (l *lexer) unread(t token) { l.back = append(l.back, t) }

func (l *lexer) token() token {
	if n := len(l.back); n > 0 {
		t := l.back[n-1]
		l.back = l.back[:n-1]
		return t
	}
	var off int64
	var c byte
	for {
		l.skipSpace()
		off = l.offset()
		var ok bool
		c, ok = l.next()
		if !ok {
			return token{kind: tEOF, off: off}
		}
		// A stray ')' or '>' is skipped, in a loop: a run of them must
		// not recurse once per byte.
		if c == ')' {
			continue
		}
		if c == '>' {
			if c2, ok := l.peek(); !ok || c2 != '>' {
				continue
			}
		}
		break
	}
	switch c {
	case '[':
		return token{kind: tArrayOpen, off: off}
	case ']':
		return token{kind: tArrayClose, off: off}
	case '{':
		return token{kind: tBraceOpen, off: off}
	case '}':
		return token{kind: tBraceClose, off: off}
	case '/':
		return token{kind: tName, s: l.name(), off: off}
	case '(':
		return token{kind: tString, s: l.literal(), off: off}
	case '<':
		if c, ok := l.peek(); ok && c == '<' {
			l.pos++
			return token{kind: tDictOpen, off: off}
		}
		return token{kind: tString, s: l.hex(), off: off}
	case '>':
		if c, ok := l.peek(); ok && c == '>' {
			l.pos++
			return token{kind: tDictClose, off: off}
		}
	}
	// A regular run: number or keyword.
	word := []byte{c}
	for {
		c, ok := l.peek()
		if !ok || !isRegular(c) {
			break
		}
		l.pos++
		if len(word) < 256 {
			word = append(word, c)
		}
	}
	if t, ok := parseNumber(word); ok {
		t.off = off
		return t
	}
	return token{kind: tKeyword, s: string(word), off: off}
}

// parseNumber parses PDF numbers leniently, as Acrobat and pdf.js do:
// repeated signs, a sign after digits and trailing junk are ignored.
func parseNumber(w []byte) (token, bool) {
	c := w[0]
	if !(c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.') {
		return token{}, false
	}
	neg := false
	i := 0
	for i < len(w) && (w[i] == '+' || w[i] == '-') {
		if w[i] == '-' {
			neg = !neg
		}
		i++
	}
	if i > 1 {
		neg = w[0] == '-' // "--5" means -5 to Acrobat
	}
	start := i
	dot := false
	digits := 0
	for i < len(w) {
		if w[i] >= '0' && w[i] <= '9' {
			digits++
		} else if w[i] == '.' && !dot {
			dot = true
		} else {
			break
		}
		i++
	}
	if digits == 0 {
		if i == len(w) && i > 0 && w[i-1] != '.' && start == len(w) {
			return token{kind: tInt}, true // lone sign
		}
		if i == len(w) {
			return token{kind: tInt}, true // "." or "-." read as 0
		}
		return token{}, false
	}
	if i < len(w) {
		// junk after a number, such as "12-3" or "1.2.3": keep the
		// number part only when the junk is numeric punctuation.
		for _, c := range w[i:] {
			if !(c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.' || c == 'e' || c == 'E') {
				return token{}, false
			}
		}
	}
	s := string(w[start:i])
	if !dot {
		v, err := strconv.ParseInt(s, 10, 64)
		if err == nil {
			if neg {
				v = -v
			}
			return token{kind: tInt, i: v}, true
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		f = 0
	}
	if neg {
		f = -f
	}
	return token{kind: tReal, f: f}, true
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func (l *lexer) name() string {
	var b []byte
	for {
		c, ok := l.peek()
		if !ok || !isRegular(c) {
			break
		}
		l.pos++
		if c == '#' {
			h1, ok1 := l.peek()
			if ok1 && unhex(h1) >= 0 {
				l.pos++
				h2, ok2 := l.peek()
				if ok2 && unhex(h2) >= 0 {
					l.pos++
					c = byte(unhex(h1)<<4 | unhex(h2))
				} else {
					b = append(b, '#')
					c = h1
				}
			}
		}
		b = append(b, c)
	}
	return string(b)
}

func (l *lexer) literal() string {
	var b []byte
	depth := 1
	for {
		c, ok := l.next()
		if !ok {
			return string(b)
		}
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return string(b)
			}
		case '\r':
			if c, ok := l.peek(); ok && c == '\n' {
				l.pos++
			}
			c = '\n'
		case '\\':
			e, ok := l.next()
			if !ok {
				return string(b)
			}
			switch e {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'b':
				c = '\b'
			case 'f':
				c = '\f'
			case '\r':
				if c, ok := l.peek(); ok && c == '\n' {
					l.pos++
				}
				continue
			case '\n':
				continue
			default:
				if e >= '0' && e <= '7' {
					v := int(e - '0')
					for k := 0; k < 2; k++ {
						d, ok := l.peek()
						if !ok || d < '0' || d > '7' {
							break
						}
						l.pos++
						v = v*8 + int(d-'0')
					}
					c = byte(v)
				} else {
					c = e
				}
			}
		}
		b = append(b, c)
	}
}

func (l *lexer) hex() string {
	var b []byte
	hi := -1
	for {
		c, ok := l.next()
		if !ok || c == '>' {
			break
		}
		v := unhex(c)
		if v < 0 {
			continue
		}
		if hi < 0 {
			hi = v
		} else {
			b = append(b, byte(hi<<4|v))
			hi = -1
		}
	}
	if hi >= 0 {
		b = append(b, byte(hi<<4))
	}
	return string(b)
}

// object reads one object. Bare keywords come back as keyword values;
// "N G R" becomes a Ref.
func (l *lexer) object(depth int) (Object, error) {
	if depth > maxDepth {
		return nil, errors.New("pdf: objects nested too deeply")
	}
	t := l.token()
	switch t.kind {
	case tEOF:
		return nil, io.ErrUnexpectedEOF
	case tInt:
		t2 := l.token()
		if t2.kind == tInt && t2.i >= 0 && t2.i <= 65535 && t.i >= 0 && t.i <= 1<<31 {
			t3 := l.token()
			if t3.kind == tKeyword && t3.s == "R" {
				return Ref{Num: uint32(t.i), Gen: uint16(t2.i)}, nil
			}
			l.unread(t3)
		}
		l.unread(t2)
		return t.i, nil
	case tReal:
		return t.f, nil
	case tName:
		return Name(t.s), nil
	case tString:
		return String(t.s), nil
	case tArrayOpen:
		var a Array
		for {
			t := l.token()
			if t.kind == tArrayClose {
				return a, nil
			}
			if t.kind == tEOF {
				return a, io.ErrUnexpectedEOF
			}
			if t.kind == tDictClose {
				continue
			}
			if t.kind == tKeyword && (t.s == "endobj" || t.s == "stream" || t.s == "obj") {
				l.unread(t)
				return a, nil
			}
			l.unread(t)
			o, err := l.object(depth + 1)
			if err != nil {
				return a, err
			}
			a = append(a, o)
		}
	case tDictOpen:
		d := Dict{}
		for {
			t := l.token()
			switch t.kind {
			case tDictClose:
				return d, nil
			case tEOF:
				return d, io.ErrUnexpectedEOF
			case tName:
			case tKeyword:
				if t.s == "endobj" || t.s == "stream" || t.s == "obj" {
					l.unread(t)
					return d, nil
				}
				continue
			default:
				continue // not a key: skip it, as other readers do
			}
			v := l.token()
			if v.kind == tDictClose {
				d[Name(t.s)] = nil
				return d, nil
			}
			l.unread(v)
			o, err := l.object(depth + 1)
			if err != nil {
				return d, err
			}
			if kw, ok := o.(keyword); ok {
				if kw == "endobj" || kw == "stream" {
					l.unread(token{kind: tKeyword, s: string(kw)})
					return d, nil
				}
				o = nil
			}
			if o != nil {
				d[Name(t.s)] = o
			}
		}
	case tKeyword:
		switch t.s {
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "null":
			return nil, nil
		}
		return keyword(t.s), nil
	case tArrayClose, tDictClose, tBraceOpen, tBraceClose:
		return keyword(map[tokKind]string{tArrayClose: "]", tDictClose: ">>", tBraceOpen: "{", tBraceClose: "}"}[t.kind]), nil
	}
	return nil, ErrMalformed
}
