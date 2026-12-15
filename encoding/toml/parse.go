package toml

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ParseError reports a syntax or semantic error in a TOML document.
type ParseError struct {
	Line   int // 1-based
	Column int // 1-based, in bytes
	Msg    string
}

// Error returns the error message.
func (e *ParseError) Error() string {
	return fmt.Sprintf("toml: line %d, column %d: %s", e.Line, e.Column, e.Msg)
}

// maxDepth bounds the nesting of arrays and inline tables, so hostile input
// cannot exhaust the stack.
const maxDepth = 1000

// aot is an array of tables while parsing; finish turns it into []any.
type aot []map[string]any

type parser struct {
	src    []byte
	pos    int
	v11    bool
	depth  int
	root   map[string]any
	flags  flagNode
	header []string
	pend   []pending
	// htab and hflags are the current header's table and flags node
	// (root and &flags before the first header), resolved once per
	// header so each key does not walk the whole header path (#254).
	htab   map[string]any
	hflags *flagNode

	// rec, when set, records keys and value positions (record.go); hdr
	// is the node of the current header's table, cur that of the array or
	// inline table being parsed, and keyAt the byte offset of each part
	// of the last key.
	rec   *recorder
	hdr   *node
	cur   *node
	keyAt []int
}

func (p *parser) fail(format string, args ...any) {
	p.failAt(p.pos, format, args...)
}

func (p *parser) failAt(pos int, format string, args ...any) {
	panic(p.errorAt(pos, format, args...))
}

func (p *parser) errorAt(pos int, format string, args ...any) *ParseError {
	if pos > len(p.src) {
		pos = len(p.src)
	}
	line := 1 + bytes.Count(p.src[:pos], []byte{'\n'})
	col := pos - bytes.LastIndexByte(p.src[:pos], '\n')
	return &ParseError{Line: line, Column: col, Msg: fmt.Sprintf(format, args...)}
}

// parse parses a whole document into nested map[string]any.
func parse(src []byte, v11 bool) (m map[string]any, err error) {
	m, _, err = parseRec(src, v11, false)
	return m, err
}

// parseRec is parse that, when rec is set, also records the document's
// keys and value positions. It returns the source as parsed (without a
// byte order mark and with CRLF made LF), which positions refer to.
func parseRec(src []byte, v11, rec bool) (m map[string]any, r *recorder, err error) {
	if !utf8.Valid(src) {
		i := 0
		for i < len(src) {
			r, n := utf8.DecodeRune(src[i:])
			if r == utf8.RuneError && n == 1 {
				break
			}
			i += n
		}
		return nil, nil, (&parser{src: src}).errorAt(i, "invalid UTF-8")
	}
	src = bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))
	if bytes.Contains(src, []byte("\r\n")) {
		src = bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
	}
	p := &parser{src: src, v11: v11, root: map[string]any{}}
	p.htab, p.hflags = p.root, &p.flags
	if rec {
		p.rec = newRecorder(src)
		p.hdr = p.rec.root
	}
	defer func() {
		if r := recover(); r != nil {
			pe, ok := r.(*ParseError)
			if !ok {
				panic(r)
			}
			m, err = nil, pe
		}
	}()
	p.document()
	return finish(p.root).(map[string]any), p.rec, nil
}

// finish converts arrays of tables to []any, recursively.
func finish(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			v[k] = finish(x)
		}
		return v
	case aot:
		a := make([]any, len(v))
		for i, t := range v {
			a[i] = finish(t)
		}
		return a
	case []any:
		for i, x := range v {
			v[i] = finish(x)
		}
		return v
	}
	return v
}

func (p *parser) peek() byte {
	if p.pos < len(p.src) {
		return p.src[p.pos]
	}
	return 0
}

func (p *parser) peekAt(i int) byte {
	if p.pos+i < len(p.src) {
		return p.src[p.pos+i]
	}
	return 0
}

func (p *parser) eof() bool { return p.pos >= len(p.src) }

func (p *parser) skipWS() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t') {
		p.pos++
	}
}

// skipComment skips a comment if one starts here, checking its characters.
func (p *parser) skipComment() {
	if p.peek() != '#' {
		return
	}
	p.pos++
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '\n' {
			return
		}
		if isControl(c) {
			p.fail("control character %U in comment", rune(c))
		}
		p.pos++
	}
}

// skipWSCommentNewline skips whitespace, comments and newlines.
func (p *parser) skipWSCommentNewline() {
	for {
		p.skipWS()
		p.skipComment()
		if p.peek() != '\n' {
			return
		}
		p.pos++
	}
}

// isControl reports control characters other than tab (newline is handled
// by callers).
func isControl(c byte) bool {
	return (c < 0x20 && c != '\t') || c == 0x7f
}

func isBareKey(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

func (p *parser) document() {
	for {
		p.skipWS()
		c := p.peek()
		switch {
		case p.eof():
			return
		case c == '\n':
			p.pos++
			continue
		case c == '#':
		case c == '[':
			p.finalizePending()
			if p.peekAt(1) == '[' {
				p.arrayTableHeader()
			} else {
				p.tableHeader()
			}
			p.skipWS()
		case isBareKey(c) || c == '"' || c == '\'':
			p.keyValue()
			p.skipWS()
		default:
			p.fail("unexpected character %q", p.runeAt())
		}
		p.skipComment()
		if p.eof() {
			return
		}
		if p.peek() != '\n' {
			p.fail("expected newline, found %q", p.runeAt())
		}
		p.pos++
	}
}

func (p *parser) runeAt() rune {
	r, _ := utf8.DecodeRune(p.src[p.pos:])
	return r
}

// key parses a simple or dotted key.
func (p *parser) key() []string {
	var k []string
	p.keyAt = p.keyAt[:0]
	for {
		if p.rec != nil {
			p.keyAt = append(p.keyAt, p.pos)
		}
		k = append(k, p.simpleKey())
		p.skipWS()
		if p.peek() != '.' {
			return k
		}
		p.pos++
		p.skipWS()
	}
}

func (p *parser) simpleKey() string {
	switch c := p.peek(); {
	case c == '"':
		if p.peekAt(1) == '"' && p.peekAt(2) == '"' {
			p.fail("multi-line strings cannot be keys")
		}
		return p.basicString()
	case c == '\'':
		if p.peekAt(1) == '\'' && p.peekAt(2) == '\'' {
			p.fail("multi-line strings cannot be keys")
		}
		return p.literalString()
	case isBareKey(c):
		start := p.pos
		for p.pos < len(p.src) && isBareKey(p.src[p.pos]) {
			p.pos++
		}
		return string(p.src[start:p.pos])
	}
	if p.eof() || p.peek() == '\n' {
		p.fail("expected a key")
	}
	p.fail("invalid character %q in key", p.runeAt())
	return ""
}

func join(k []string) string {
	q := make([]string, len(k))
	for i, s := range k {
		q[i] = quoteKey(s)
	}
	return strings.Join(q, ".")
}

func (p *parser) tableHeader() {
	at := p.pos
	p.pos++
	p.skipWS()
	k := p.key()
	if p.peek() != ']' {
		p.fail("expected ] to end the table header")
	}
	p.pos++
	if len(k) > maxDepth {
		p.failAt(at, "tables nested too deeply")
	}
	if p.flags.is(k, flagExplicit) || p.flags.is(k, flagFrozen) {
		p.failAt(at, "table %s is defined more than once", join(k))
	}
	p.flags.set(k, flagExplicit, false)
	t := p.nest(p.root, k, true)
	if t == nil {
		p.failAt(at, "key %s is already a value, not a table", join(k))
	}
	p.header, p.htab, p.hflags = k, t, p.flags.node(k)
	if p.rec != nil {
		p.recHeader(k, at)
	}
}

func (p *parser) arrayTableHeader() {
	at := p.pos
	p.pos += 2
	p.skipWS()
	k := p.key()
	if p.peek() != ']' || p.peekAt(1) != ']' {
		p.fail("expected ]] to end the array-of-tables header")
	}
	p.pos += 2
	if len(k) > maxDepth {
		p.failAt(at, "tables nested too deeply")
	}
	if p.flags.is(k, flagFrozen) {
		p.failAt(at, "cannot append to %s, which is a static array or inline table", join(k))
	}
	p.flags.unsetAll(k)
	p.flags.set(k, flagExplicit, false)
	parent := p.nest(p.root, k[:len(k)-1], true)
	if parent == nil {
		p.failAt(at, "key %s is already a value, not a table", join(k[:len(k)-1]))
	}
	last := k[len(k)-1]
	t := map[string]any{}
	switch a := parent[last].(type) {
	case nil:
		parent[last] = aot{t}
	case aot:
		parent[last] = append(a, t)
	default:
		p.failAt(at, "key %s is already defined and is not an array of tables", join(k))
	}
	p.header, p.htab, p.hflags = k, t, p.flags.node(k)
	if p.rec != nil {
		p.recHeader(k, at)
	}
}

// recHeader records table header k at byte offset at: the nodes on its
// path, through the last element of each array of tables, and the key.
func (p *parser) recHeader(k []string, at int) {
	n, key := p.rec.root, p.rec.root
	t := p.root
	for _, s := range k {
		n = n.child(s, false, at)
		key = n
		switch v := t[s].(type) {
		case map[string]any:
			t = v
		case aot:
			n = n.child(strconv.Itoa(len(v)-1), true, at)
			t = v[len(v)-1]
		default:
			t = nil
		}
	}
	p.rec.addKey(key, at)
	p.hdr = n
}

// nest walks (creating tables as needed) from t along k; in arrays of
// tables it descends into the last element when lists is set. It returns
// nil when a value other than a table is in the way.
func (p *parser) nest(t map[string]any, k []string, lists bool) map[string]any {
	for _, s := range k {
		switch v := t[s].(type) {
		case nil:
			n := map[string]any{}
			t[s] = n
			t = n
		case map[string]any:
			t = v
		case aot:
			if !lists {
				return nil
			}
			t = v[len(v)-1]
		default:
			return nil
		}
	}
	return t
}

func (p *parser) finalizePending() {
	for _, pd := range p.pend {
		n := pd.from
		for _, s := range pd.key[:len(pd.key)-1] {
			n = n.child(s, true)
			n.flags |= flagExplicit
		}
	}
	p.pend = p.pend[:0]
}

func (p *parser) keyValue() {
	at := p.pos
	k := p.key()
	if p.peek() != '=' {
		if p.eof() || p.peek() == '\n' {
			p.fail("expected = after key %s", join(k))
		}
		p.fail("expected = after key %s, found %q", join(k), p.runeAt())
	}
	p.pos++
	p.skipWS()
	// abs is the key's full path, built only for error messages.
	abs := func(n int) []string {
		a := make([]string, 0, len(p.header)+n)
		return append(append(a, p.header...), k[:n]...)
	}
	if len(p.header)+len(k) > maxDepth {
		p.failAt(at, "tables nested too deeply")
	}
	p.depth = len(p.header) + len(k)
	if p.rec != nil {
		p.cur = p.rec.keyValue(p.hdr, k, p.keyAt, p.pos)
	}
	v := p.value()
	p.depth = 0

	// Dotted keys define tables: those must not be defined already, and
	// become defined once the next table header starts.
	if len(k) > 1 {
		n := p.hflags
		for i, s := range k[:len(k)-1] {
			if n = n.child(s, false); n == nil {
				break
			}
			if n.flags&flagExplicit != 0 {
				p.failAt(at, "cannot use dotted keys to add to table %s, which is already defined", join(abs(i+1)))
			}
		}
		p.pend = append(p.pend, pending{p.hflags, k})
	}
	// The header itself is never frozen (its header line checked that,
	// and keys below it only freeze their own subtrees), so only the
	// key's own path needs checking.
	if p.hflags.is(k[:len(k)-1], flagFrozen) {
		p.failAt(at, "cannot add keys to %s, which is an inline table", join(abs(len(k)-1)))
	}
	t := p.nest(p.htab, k[:len(k)-1], true)
	if t == nil {
		p.failAt(at, "key %s is already a value, not a table", join(abs(len(k)-1)))
	}
	stem := k[len(k)-1]
	if _, dup := t[stem]; dup {
		p.failAt(at, "key %s is defined more than once", join(abs(len(k))))
	}
	switch v.(type) {
	case map[string]any, []any:
		p.hflags.set(k, flagFrozen, true)
	}
	t[stem] = v
}

// pending marks the tables along key[:len(key)-1], below the flags node
// from, as defined at the next table header.
type pending struct {
	from *flagNode
	key  []string
}

func (p *parser) value() any {
	c := p.peek()
	switch {
	case c == '"':
		if p.peekAt(1) == '"' && p.peekAt(2) == '"' {
			return p.mlBasicString()
		}
		return p.basicString()
	case c == '\'':
		if p.peekAt(1) == '\'' && p.peekAt(2) == '\'' {
			return p.mlLiteralString()
		}
		return p.literalString()
	case c == 't':
		if bytes.HasPrefix(p.src[p.pos:], []byte("true")) {
			p.pos += 4
			p.endOfValue()
			return true
		}
	case c == 'f':
		if bytes.HasPrefix(p.src[p.pos:], []byte("false")) {
			p.pos += 5
			p.endOfValue()
			return false
		}
	case c == '[':
		return p.array()
	case c == '{':
		return p.inlineTable()
	case p.atDateTime():
		v, err := p.tryDateTime()
		if err != nil {
			p.fail("%v", err)
		}
		p.endOfValue()
		return v
	case c >= '0' && c <= '9' || c == '+' || c == '-' || c == 'i' || c == 'n':
		return p.number()
	}
	if p.eof() || c == '\n' {
		p.fail("expected a value")
	}
	p.fail("invalid value starting with %q", p.runeAt())
	return nil
}

// endOfValue checks that a scalar value is followed by something that can
// follow a value.
func (p *parser) endOfValue() {
	if p.eof() {
		return
	}
	switch p.peek() {
	case ' ', '\t', '\n', ',', ']', '}', '#':
		return
	}
	p.fail("unexpected %q after value", p.runeAt())
}

func (p *parser) enter() {
	p.depth++
	if p.depth > maxDepth {
		p.fail("arrays and inline tables nested too deeply")
	}
}

func (p *parser) array() []any {
	p.enter()
	defer func() { p.depth-- }()
	p.pos++
	a := []any{}
	for {
		p.skipWSCommentNewline()
		if p.peek() == ']' {
			p.pos++
			return a
		}
		if p.eof() {
			p.fail("unterminated array")
		}
		if p.rec != nil {
			cur := p.cur
			p.cur = cur.child(strconv.Itoa(len(a)), true, p.pos)
			a = append(a, p.value())
			p.cur = cur
		} else {
			a = append(a, p.value())
		}
		p.skipWSCommentNewline()
		switch p.peek() {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return a
		default:
			if p.eof() {
				p.fail("unterminated array")
			}
			p.fail("expected , or ] in array, found %q", p.runeAt())
		}
	}
}

func (p *parser) inlineTable() map[string]any {
	p.enter()
	defer func() { p.depth-- }()
	p.pos++
	t := map[string]any{}
	var flags flagNode
	skip := p.skipWS
	if p.v11 {
		skip = p.skipWSCommentNewline
	}
	skip()
	if p.peek() == '}' {
		p.pos++
		return t
	}
	for {
		at := p.pos
		if p.eof() {
			p.fail("unterminated inline table")
		}
		k := p.key()
		if p.peek() != '=' {
			p.fail("expected = after key %s", join(k))
		}
		p.pos++
		p.skipWS()
		if p.depth+len(k) > maxDepth {
			p.failAt(at, "tables nested too deeply")
		}
		p.depth += len(k) - 1
		var v any
		if p.rec != nil {
			cur := p.cur
			p.cur = p.rec.keyValue(cur, k, p.keyAt, p.pos)
			v = p.value()
			p.cur = cur
		} else {
			v = p.value()
		}
		p.depth -= len(k) - 1
		if flags.is(k, flagFrozen) {
			p.failAt(at, "cannot add to %s, which is already defined in this inline table", join(k[:len(k)-1]))
		}
		n := p.nest(t, k[:len(k)-1], false)
		if n == nil {
			p.failAt(at, "key %s is already a value, not a table", join(k[:len(k)-1]))
		}
		stem := k[len(k)-1]
		if _, dup := n[stem]; dup {
			p.failAt(at, "key %s is defined more than once in the inline table", join(k))
		}
		n[stem] = v
		switch v.(type) {
		case map[string]any, []any:
			flags.set(k, flagFrozen, true)
		}
		skip()
		switch p.peek() {
		case ',':
			p.pos++
			skip()
			if p.peek() == '}' {
				if !p.v11 {
					p.fail("trailing comma in inline table (allowed from TOML 1.1)")
				}
				p.pos++
				return t
			}
		case '}':
			p.pos++
			return t
		default:
			if p.eof() {
				p.fail("unterminated inline table")
			}
			if p.peek() == '\n' {
				p.fail("newline in inline table (allowed from TOML 1.1)")
			}
			p.fail("expected , or } in inline table, found %q", p.runeAt())
		}
	}
}

// Strings.

func (p *parser) basicString() string {
	p.pos++
	var b []byte
	for {
		if p.eof() {
			p.fail("unterminated string")
		}
		c := p.src[p.pos]
		switch {
		case c == '"':
			p.pos++
			return string(b)
		case c == '\\':
			b = p.escape(b)
		case c == '\n':
			p.fail("newline in single-line string")
		case isControl(c):
			p.fail("control character %U in string", rune(c))
		default:
			b = append(b, c)
			p.pos++
		}
	}
}

func (p *parser) mlBasicString() string {
	p.pos += 3
	if p.peek() == '\n' {
		p.pos++
	}
	var b []byte
	for {
		if p.eof() {
			p.fail("unterminated multi-line string")
		}
		c := p.src[p.pos]
		switch {
		case c == '"':
			n := 0
			for p.peekAt(n) == '"' {
				n++
			}
			if n < 3 {
				b = append(b, p.src[p.pos:p.pos+n]...)
				p.pos += n
				continue
			}
			if n > 5 {
				p.fail("too many quotes at the end of a multi-line string")
			}
			b = append(b, p.src[p.pos:p.pos+n-3]...)
			p.pos += n
			return string(b)
		case c == '\\':
			// A line-ending backslash: "\" ws newline, then all whitespace
			// and newlines are trimmed.
			j := p.pos + 1
			for j < len(p.src) && (p.src[j] == ' ' || p.src[j] == '\t') {
				j++
			}
			if j < len(p.src) && p.src[j] == '\n' {
				for j < len(p.src) && (p.src[j] == ' ' || p.src[j] == '\t' || p.src[j] == '\n') {
					j++
				}
				p.pos = j
				continue
			}
			b = p.escape(b)
		case c == '\n':
			b = append(b, c)
			p.pos++
		case isControl(c):
			p.fail("control character %U in string", rune(c))
		default:
			b = append(b, c)
			p.pos++
		}
	}
}

func (p *parser) escape(b []byte) []byte {
	at := p.pos
	p.pos++
	c := p.peek()
	p.pos++
	switch c {
	case 'b':
		return append(b, '\b')
	case 't':
		return append(b, '\t')
	case 'n':
		return append(b, '\n')
	case 'f':
		return append(b, '\f')
	case 'r':
		return append(b, '\r')
	case '"':
		return append(b, '"')
	case '\\':
		return append(b, '\\')
	case 'e':
		if p.v11 {
			return append(b, 0x1b)
		}
	case 'x':
		if p.v11 {
			return utf8.AppendRune(b, p.hexEscape(at, 2))
		}
	case 'u':
		return utf8.AppendRune(b, p.hexEscape(at, 4))
	case 'U':
		return utf8.AppendRune(b, p.hexEscape(at, 8))
	}
	p.failAt(at, "invalid escape sequence")
	return nil
}

func (p *parser) hexEscape(at, n int) rune {
	if p.pos+n > len(p.src) {
		p.failAt(at, "incomplete escape sequence")
	}
	var r uint32
	for _, c := range p.src[p.pos : p.pos+n] {
		var d byte
		switch {
		case c >= '0' && c <= '9':
			d = c - '0'
		case c >= 'a' && c <= 'f':
			d = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			d = c - 'A' + 10
		default:
			p.failAt(at, "invalid hex digit in escape sequence")
		}
		r = r<<4 | uint32(d)
	}
	p.pos += n
	if r > utf8.MaxRune || r >= 0xd800 && r <= 0xdfff {
		p.failAt(at, "escape U+%X is not a Unicode scalar value", r)
	}
	return rune(r)
}

func (p *parser) literalString() string {
	p.pos++
	start := p.pos
	for {
		if p.eof() {
			p.fail("unterminated string")
		}
		c := p.src[p.pos]
		switch {
		case c == '\'':
			s := string(p.src[start:p.pos])
			p.pos++
			return s
		case c == '\n':
			p.fail("newline in single-line string")
		case isControl(c):
			p.fail("control character %U in string", rune(c))
		}
		p.pos++
	}
}

func (p *parser) mlLiteralString() string {
	p.pos += 3
	if p.peek() == '\n' {
		p.pos++
	}
	start := p.pos
	for {
		if p.eof() {
			p.fail("unterminated multi-line string")
		}
		c := p.src[p.pos]
		switch {
		case c == '\'':
			n := 0
			for p.peekAt(n) == '\'' {
				n++
			}
			if n < 3 {
				p.pos += n
				continue
			}
			if n > 5 {
				p.fail("too many quotes at the end of a multi-line string")
			}
			s := string(p.src[start : p.pos+n-3])
			p.pos += n
			return s
		case c == '\n':
		case isControl(c):
			p.fail("control character %U in string", rune(c))
		}
		p.pos++
	}
}

// Numbers.

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// digits scans digits valid for base with single underscores between
// them, returning them without underscores.
func (p *parser) digits(ok func(byte) bool, what string) string {
	if !ok(p.peek()) {
		p.fail("expected %s", what)
	}
	var b []byte
	for {
		c := p.peek()
		if ok(c) {
			b = append(b, c)
			p.pos++
			continue
		}
		if c == '_' {
			if !ok(p.peekAt(1)) {
				p.fail("underscore must be between digits")
			}
			p.pos++
			continue
		}
		break
	}
	return string(b)
}

func (p *parser) number() any {
	at := p.pos
	sign := byte(0)
	if c := p.peek(); c == '+' || c == '-' {
		sign = c
		p.pos++
	}
	rest := p.src[p.pos:]
	if bytes.HasPrefix(rest, []byte("inf")) || bytes.HasPrefix(rest, []byte("nan")) {
		p.pos += 3
		p.endOfValue()
		if rest[0] == 'n' {
			return math.NaN()
		}
		if sign == '-' {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	if p.peek() == '0' && sign == 0 {
		base := 0
		var ok func(byte) bool
		switch p.peekAt(1) {
		case 'x':
			base, ok = 16, func(c byte) bool { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
		case 'o':
			base, ok = 8, func(c byte) bool { return c >= '0' && c <= '7' }
		case 'b':
			base, ok = 2, func(c byte) bool { return c == '0' || c == '1' }
		}
		if base != 0 {
			p.pos += 2
			d := p.digits(ok, "digits after the base prefix")
			p.endOfValue()
			n, err := strconv.ParseUint(d, base, 64)
			if err != nil || n > math.MaxInt64 {
				p.failAt(at, "integer out of range")
			}
			return int64(n)
		}
	}
	if !isDigit(p.peek()) {
		p.fail("invalid number")
	}
	ip := p.digits(isDigit, "digits")
	if len(ip) > 1 && ip[0] == '0' {
		p.failAt(at, "leading zeros are not allowed")
	}
	num := ip
	if sign != 0 {
		num = string(sign) + ip
	}
	float := false
	if p.peek() == '.' {
		p.pos++
		num += "." + p.digits(isDigit, "digits after the decimal point")
		float = true
	}
	if c := p.peek(); c == 'e' || c == 'E' {
		p.pos++
		num += "e"
		if c := p.peek(); c == '+' || c == '-' {
			num += string(c)
			p.pos++
		}
		num += p.digits(isDigit, "digits in the exponent")
		float = true
	}
	p.endOfValue()
	if float {
		// A finite literal too large for a float64 is an error, as in
		// TOML 1.0 ("accept and handle ... IEEE 754 binary64 values") and
		// BurntSushi/toml; only inf spells infinity. A literal too small
		// to represent rounds to zero (or the nearest subnormal), which
		// is not an error.
		f, err := strconv.ParseFloat(num, 64)
		if err != nil {
			p.failAt(at, "float out of range")
		}
		return f
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil {
		p.failAt(at, "integer out of range")
	}
	return n
}

// Dates and times.

// atDateTime reports whether a date (DDDD-) or time (DD:) starts here.
func (p *parser) atDateTime() bool {
	d := func(i int) bool { return isDigit(p.peekAt(i)) }
	if d(0) && d(1) && d(2) && d(3) && p.peekAt(4) == '-' {
		return true
	}
	return d(0) && d(1) && p.peekAt(2) == ':'
}

func (p *parser) twoDigits() (int, bool) {
	if isDigit(p.peek()) && isDigit(p.peekAt(1)) {
		n := int(p.peek()-'0')*10 + int(p.peekAt(1)-'0')
		p.pos += 2
		return n, true
	}
	return 0, false
}

var errDateTime = fmt.Errorf("invalid date or time")

func (p *parser) tryDateTime() (any, error) {
	if p.peekAt(2) == ':' {
		t, err := p.timeOfDay()
		if err != nil {
			return nil, err
		}
		return t, nil
	}
	y := 0
	for i := 0; i < 4; i++ {
		y = y*10 + int(p.peek()-'0')
		p.pos++
	}
	p.pos++ // '-'
	mo, ok1 := p.twoDigits()
	if !ok1 || p.peek() != '-' {
		return nil, errDateTime
	}
	p.pos++
	d, ok2 := p.twoDigits()
	if !ok2 {
		return nil, errDateTime
	}
	if mo < 1 || mo > 12 || d < 1 || d > daysIn(time.Month(mo), y) {
		return nil, fmt.Errorf("invalid date %04d-%02d-%02d", y, mo, d)
	}
	date := LocalDate{y, time.Month(mo), d}
	c := p.peek()
	if c != 'T' && c != 't' && c != ' ' {
		return date, nil
	}
	if c == ' ' && !(isDigit(p.peekAt(1)) && isDigit(p.peekAt(2)) && p.peekAt(3) == ':') {
		return date, nil
	}
	p.pos++
	t, err := p.timeOfDay()
	if err != nil {
		return nil, err
	}
	dt := LocalDateTime{date, t}
	switch c := p.peek(); c {
	case 'Z', 'z':
		p.pos++
		return dt.In(time.UTC), nil
	case '+', '-':
		p.pos++
		oh, ok1 := p.twoDigits()
		if !ok1 || p.peek() != ':' {
			return nil, fmt.Errorf("invalid time offset")
		}
		p.pos++
		om, ok2 := p.twoDigits()
		if !ok2 || oh > 23 || om > 59 {
			return nil, fmt.Errorf("invalid time offset")
		}
		off := oh*3600 + om*60
		if c == '-' {
			off = -off
		}
		loc := time.UTC
		if off != 0 || c == '-' {
			loc = time.FixedZone("", off)
		}
		return dt.In(loc), nil
	}
	return dt, nil
}

func (p *parser) timeOfDay() (LocalTime, error) {
	var t LocalTime
	h, ok1 := p.twoDigits()
	if !ok1 || p.peek() != ':' {
		return t, errDateTime
	}
	p.pos++
	m, ok2 := p.twoDigits()
	if !ok2 {
		return t, errDateTime
	}
	s := 0
	if p.peek() == ':' {
		p.pos++
		var ok bool
		if s, ok = p.twoDigits(); !ok {
			return t, errDateTime
		}
		if p.peek() == '.' {
			p.pos++
			if !isDigit(p.peek()) {
				return t, fmt.Errorf("expected digits after the decimal point in time")
			}
			ns, scale := 0, 100000000
			for isDigit(p.peek()) {
				ns += int(p.peek()-'0') * scale
				scale /= 10
				p.pos++
			}
			t.Nanosecond = ns
		}
	} else if !p.v11 {
		return t, fmt.Errorf("seconds are required in times (optional from TOML 1.1)")
	}
	if h > 23 || m > 59 || s > 60 {
		return t, fmt.Errorf("invalid time %02d:%02d:%02d", h, m, s)
	}
	t.Hour, t.Minute, t.Second = h, m, s
	return t, nil
}

func daysIn(m time.Month, y int) int {
	switch m {
	case time.February:
		if y%4 == 0 && (y%100 != 0 || y%400 == 0) {
			return 29
		}
		return 28
	case time.April, time.June, time.September, time.November:
		return 30
	}
	return 31
}

// Flags, after Python's tomllib: per key path, whether a table was
// explicitly defined (header or dotted keys in an earlier section) and
// whether it is frozen (inline tables and static arrays, recursively).

const (
	flagExplicit = 1
	flagFrozen   = 2
)

type flagNode struct {
	flags, rflags uint8
	nested        map[string]*flagNode
}

func (f *flagNode) child(k string, create bool) *flagNode {
	if c := f.nested[k]; c != nil || !create {
		return c
	}
	if f.nested == nil {
		f.nested = map[string]*flagNode{}
	}
	c := &flagNode{}
	f.nested[k] = c
	return c
}

func (f *flagNode) set(key []string, flag uint8, recursive bool) {
	n := f
	for _, k := range key {
		n = n.child(k, true)
	}
	if recursive {
		n.rflags |= flag
	} else {
		n.flags |= flag
	}
}

func (f *flagNode) unsetAll(key []string) {
	n := f
	for _, k := range key[:len(key)-1] {
		if n = n.child(k, false); n == nil {
			return
		}
	}
	delete(n.nested, key[len(key)-1])
}

// node returns the node at key, creating the path as needed.
func (f *flagNode) node(key []string) *flagNode {
	n := f
	for _, k := range key {
		n = n.child(k, true)
	}
	return n
}

func (f *flagNode) is(key []string, flag uint8) bool {
	if len(key) == 0 {
		return false
	}
	n := f
	for _, k := range key[:len(key)-1] {
		if n = n.child(k, false); n == nil {
			return false
		}
		if n.rflags&flag != 0 {
			return true
		}
	}
	n = n.child(key[len(key)-1], false)
	return n != nil && (n.flags|n.rflags)&flag != 0
}
