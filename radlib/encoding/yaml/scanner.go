package yaml

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// The scanner turns a character stream into tokens. Its structure follows
// libyaml's (simple keys, an indentation stack, a token queue), with the
// YAML 1.2 rules where libyaml differs.

type tokenType int

const (
	tNone tokenType = iota
	tStreamStart
	tStreamEnd
	tVersionDirective
	tTagDirective
	tReservedDirective
	tDocumentStart
	tDocumentEnd
	tBlockSequenceStart
	tBlockMappingStart
	tBlockEnd
	tFlowSequenceStart
	tFlowSequenceEnd
	tFlowMappingStart
	tFlowMappingEnd
	tBlockEntry
	tFlowEntry
	tKey
	tValue
	tAlias
	tAnchor
	tTag
	tScalar
)

// ScalarStyle is how a scalar was written.
type ScalarStyle int

// Scalar styles. AnyStyle lets the encoder choose.
const (
	AnyStyle ScalarStyle = iota
	PlainStyle
	SingleQuotedStyle
	DoubleQuotedStyle
	LiteralStyle
	FoldedStyle
)

// Mark is a position in the input: 0-based rune offset, 1-based line and
// column.
type Mark struct {
	Index, Line, Column int
}

type token struct {
	typ        tokenType
	start, end Mark
	value      string // scalar value, anchor/alias name, tag suffix, directive prefix
	handle     string // tag handle (tag, %TAG)
	style      ScalarStyle
	major      int
	minor      int
}

type simpleKey struct {
	possible    bool
	required    bool
	tab         bool // preceded by a tab on its line
	tokenNumber int
	mark        Mark
}

// SyntaxError reports malformed YAML.
type SyntaxError struct {
	Mark Mark
	Msg  string
}

// Error returns the error message.
func (e *SyntaxError) Error() string {
	return fmt.Sprintf("yaml: line %d, column %d: %s", e.Mark.Line, e.Mark.Column, e.Msg)
}

type scanner struct {
	src  []rune
	mark Mark // 0-based line and column internally

	tokens       []token
	tokensParsed int

	streamStartProduced bool
	streamEndProduced   bool

	indent  int
	indents []int

	simpleKeyAllowed bool
	simpleKeys       []simpleKey
	flowLevel        int

	// For YAML 1.2 rules libyaml lacks.
	lastJSON  bool   // the last token ends a JSON-like node (quoted scalar, flow collection)
	flowSeq   []bool // per flow level: the collection is a sequence
	tabBefore bool   // the whitespace before the current token holds a tab
}

func (s *scanner) fail(m Mark, format string, args ...any) {
	m.Line++
	m.Column++
	panic(&SyntaxError{Mark: m, Msg: fmt.Sprintf(format, args...)})
}

// decodeInput detects the encoding (UTF-8, UTF-16 or UTF-32, by BOM or by
// the pattern of zero bytes the spec describes) and checks that every
// character is printable.
func decodeInput(b []byte) ([]rune, error) {
	var rs []rune
	switch {
	case len(b) >= 4 && b[0] == 0 && b[1] == 0 && b[2] == 0xfe && b[3] == 0xff,
		len(b) >= 4 && b[0] == 0 && b[1] == 0 && b[2] == 0 && b[3] != 0:
		rs = decode32(b, true)
	case len(b) >= 4 && b[0] == 0xff && b[1] == 0xfe && b[2] == 0 && b[3] == 0,
		len(b) >= 4 && b[0] != 0 && b[1] == 0 && b[2] == 0 && b[3] == 0:
		rs = decode32(b, false)
	case len(b) >= 2 && b[0] == 0xfe && b[1] == 0xff, len(b) >= 2 && b[0] == 0 && b[1] != 0:
		rs = decode16(b, true)
	case len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe, len(b) >= 2 && b[0] != 0 && b[1] == 0:
		rs = decode16(b, false)
	default:
		if !utf8.Valid(b) {
			i := 0
			for i < len(b) {
				r, n := utf8.DecodeRune(b[i:])
				if r == utf8.RuneError && n == 1 {
					break
				}
				i += n
			}
			line := 1 + strings.Count(string(b[:i]), "\n")
			return nil, &SyntaxError{Mark: Mark{Line: line}, Msg: "invalid UTF-8"}
		}
		rs = []rune(string(b))
	}
	if rs == nil && len(b) > 0 {
		return nil, &SyntaxError{Mark: Mark{Line: 1, Column: 1}, Msg: "invalid UTF-16 or UTF-32 input"}
	}
	line, col := 1, 1
	for i, r := range rs {
		if !isPrintable(r) {
			return nil, &SyntaxError{Mark: Mark{Index: i, Line: line, Column: col}, Msg: fmt.Sprintf("control character %U is not allowed", r)}
		}
		if r == '\n' {
			line, col = line+1, 1
		} else {
			col++
		}
	}
	return rs, nil
}

func decode16(b []byte, be bool) []rune {
	if len(b)%2 != 0 {
		return nil
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		if be {
			u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
		} else {
			u[i] = uint16(b[2*i+1])<<8 | uint16(b[2*i])
		}
	}
	rs := utf16.Decode(u)
	for _, r := range rs {
		if r == utf8.RuneError {
			return nil
		}
	}
	if rs == nil {
		rs = []rune{}
	}
	return rs
}

func decode32(b []byte, be bool) []rune {
	if len(b)%4 != 0 {
		return nil
	}
	rs := make([]rune, len(b)/4)
	for i := range rs {
		var r uint32
		if be {
			r = uint32(b[4*i])<<24 | uint32(b[4*i+1])<<16 | uint32(b[4*i+2])<<8 | uint32(b[4*i+3])
		} else {
			r = uint32(b[4*i+3])<<24 | uint32(b[4*i+2])<<16 | uint32(b[4*i+1])<<8 | uint32(b[4*i])
		}
		if r > utf8.MaxRune || r >= 0xd800 && r <= 0xdfff {
			return nil
		}
		rs[i] = rune(r)
	}
	return rs
}

func isPrintable(r rune) bool {
	return r == 0x09 || r == 0x0a || r == 0x0d || r >= 0x20 && r <= 0x7e || r == 0x85 ||
		r >= 0xa0 && r <= 0xd7ff || r >= 0xe000 && r <= 0xfffd || r >= 0x10000 && r <= 0x10ffff
}

// Character access; 0 means end of input (NUL is not printable, so it
// never appears in valid input).

func (s *scanner) at(i int) rune {
	if j := s.mark.Index + i; j < len(s.src) {
		return s.src[j]
	}
	return 0
}

func (s *scanner) ch() rune  { return s.at(0) }
func (s *scanner) eof() bool { return s.mark.Index >= len(s.src) }

func isBlank(r rune) bool  { return r == ' ' || r == '\t' }
func isBreak(r rune) bool  { return r == '\n' || r == '\r' }
func isBlankz(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == 0 }
func isBreakz(r rune) bool { return r == '\n' || r == '\r' || r == 0 }

func isFlowIndicator(r rune) bool {
	return r == ',' || r == '[' || r == ']' || r == '{' || r == '}'
}

func (s *scanner) skip() {
	s.mark.Index++
	s.mark.Column++
}

// skipBreak consumes one line break (CRLF counts as one).
func (s *scanner) skipBreak() {
	if s.ch() == '\r' && s.at(1) == '\n' {
		s.mark.Index++
	}
	s.mark.Index++
	s.mark.Line++
	s.mark.Column = 0
}

// readBreak consumes a line break and returns it normalized to "\n".
func (s *scanner) readBreak() string {
	s.skipBreak()
	return "\n"
}

// next returns the next token, scanning more input if needed.
func (s *scanner) peek() *token {
	s.fetchMore()
	return &s.tokens[0]
}

func (s *scanner) next() token {
	s.fetchMore()
	t := s.tokens[0]
	s.tokens = s.tokens[1:]
	s.tokensParsed++
	if t.typ == tStreamEnd {
		s.streamEndProduced = true
	}
	return t
}

func (s *scanner) fetchMore() {
	for {
		need := len(s.tokens) == 0
		if !need {
			s.staleSimpleKeys()
			for i := range s.simpleKeys {
				k := &s.simpleKeys[i]
				if k.possible && k.tokenNumber == s.tokensParsed {
					need = true
					break
				}
			}
		}
		if !need {
			return
		}
		if s.streamEndProduced || len(s.tokens) > 0 && s.tokens[len(s.tokens)-1].typ == tStreamEnd {
			return
		}
		s.fetchNext()
	}
}

func (s *scanner) push(t token) {
	s.tokens = append(s.tokens, t)
	s.lastJSON = t.typ == tFlowSequenceEnd || t.typ == tFlowMappingEnd ||
		t.typ == tScalar && (t.style == SingleQuotedStyle || t.style == DoubleQuotedStyle)
}

func (s *scanner) insert(at int, t token) {
	s.tokens = append(s.tokens, token{})
	copy(s.tokens[at+1:], s.tokens[at:])
	s.tokens[at] = t
}

func (s *scanner) fetchNext() {
	if !s.streamStartProduced {
		s.streamStartProduced = true
		s.indent = -1
		s.simpleKeyAllowed = true
		s.simpleKeys = append(s.simpleKeys, simpleKey{})
		s.push(token{typ: tStreamStart, start: s.mark, end: s.mark})
		return
	}
	s.scanToNextToken()
	s.staleSimpleKeys()
	s.unrollIndent(s.mark.Column)

	if s.eof() {
		s.fetchStreamEnd()
		return
	}
	c := s.ch()
	if s.mark.Column == 0 {
		if c == '%' {
			s.fetchDirective()
			return
		}
		if s.atDocumentMarker('-') {
			s.fetchDocumentIndicator(tDocumentStart)
			return
		}
		if s.atDocumentMarker('.') {
			s.fetchDocumentIndicator(tDocumentEnd)
			return
		}
	}
	// Content at or before the indentation of an enclosing block
	// collection's parent is checked by the parser; tabs used as block
	// indentation are an error.
	switch c {
	case '[':
		s.fetchFlowCollectionStart(tFlowSequenceStart)
		return
	case '{':
		s.fetchFlowCollectionStart(tFlowMappingStart)
		return
	case ']':
		s.fetchFlowCollectionEnd(tFlowSequenceEnd)
		return
	case '}':
		s.fetchFlowCollectionEnd(tFlowMappingEnd)
		return
	case ',':
		s.fetchFlowEntry()
		return
	}
	n := s.at(1)
	if c == '-' && isBlankz(n) {
		s.fetchBlockEntry()
		return
	}
	if c == '?' && (isBlankz(n) || s.flowLevel > 0 && isFlowIndicator(n)) {
		s.fetchKey()
		return
	}
	if c == ':' && (isBlankz(n) || s.flowLevel > 0 && (isFlowIndicator(n) || s.adjacentValue())) {
		s.fetchValue()
		return
	}
	switch c {
	case '*':
		s.fetchAnchor(tAlias)
		return
	case '&':
		s.fetchAnchor(tAnchor)
		return
	case '!':
		s.fetchTag()
		return
	case '|', '>':
		if s.flowLevel == 0 {
			s.fetchBlockScalar(c == '|')
			return
		}
	case '\'', '"':
		s.fetchFlowScalar(c == '\'')
		return
	}
	// Plain scalar: not an indicator, or '-', '?', ':' followed by a
	// "safe" character.
	if !isBlankz(c) && !strings.ContainsRune("-?:,[]{}#&*!|>'\"%@`", c) ||
		(c == '-' || c == '?' || c == ':') && !isBlankz(n) && !(s.flowLevel > 0 && isFlowIndicator(n)) {
		s.fetchPlainScalar()
		return
	}
	s.fail(s.mark, "unexpected character %q", c)
}

// adjacentValue reports whether ':' directly follows a JSON-like node
// (quoted scalar or flow collection) on the same line, where YAML 1.2 lets
// a flow value start without a space.
func (s *scanner) adjacentValue() bool {
	return s.lastJSON
}

func (s *scanner) atDocumentMarker(c rune) bool {
	return s.mark.Column == 0 && s.at(0) == c && s.at(1) == c && s.at(2) == c && isBlankz(s.at(3))
}

func (s *scanner) scanToNextToken() {
	s.tabBefore = false
	lineStart := false
	lineSpaces := 0
	for {
		if s.mark.Index == 0 && s.ch() == 0xfeff {
			s.skip()
		}
		spaces := 0
		for s.ch() == ' ' || s.ch() == '\t' {
			if s.ch() == '\t' {
				s.tabBefore = true
			} else if lineStart && !s.tabBefore {
				spaces++
			}
			s.skip()
		}
		lineSpaces = spaces
		if s.ch() == '#' && (s.mark.Index == 0 || isBlank(s.at(-1)) || isBreak(s.at(-1))) {
			for !isBreakz(s.ch()) {
				s.skip()
			}
		}
		if isBreak(s.ch()) {
			s.skipBreak()
			if s.flowLevel == 0 {
				s.simpleKeyAllowed = true
			}
			s.tabBefore = false
			lineStart = true
			continue
		}
		// A tab cannot supply the indentation a token needs in block
		// context ("foo:\n\tbar").
		if lineStart && s.tabBefore && s.flowLevel == 0 && !s.eof() && lineSpaces <= s.indent {
			s.fail(s.mark, "a tab character cannot be used as indentation")
		}
		// Lines inside a flow collection must be indented past the
		// enclosing block collection.
		if lineStart && s.flowLevel > 0 && !s.eof() && spaces <= s.indent &&
			!(s.mark.Column == 0 && (s.atDocumentMarker('-') || s.atDocumentMarker('.'))) {
			s.fail(s.mark, "flow content is not indented enough")
		}
		return
	}
}

func (s *scanner) staleSimpleKeys() {
	for i := range s.simpleKeys {
		k := &s.simpleKeys[i]
		// Implicit keys are single-line in block context and in flow
		// sequences (single-pair mappings); in flow mappings they may
		// span lines.
		singleLine := i == 0 || s.flowSeq[i-1]
		if k.possible && (singleLine && k.mark.Line < s.mark.Line || k.mark.Index+1024 < s.mark.Index) {
			if k.required {
				s.fail(k.mark, "could not find expected ':'")
			}
			k.possible = false
		}
	}
}

func (s *scanner) saveSimpleKey() {
	required := s.flowLevel == 0 && s.indent == s.mark.Column
	if s.simpleKeyAllowed {
		s.removeSimpleKey()
		s.simpleKeys[len(s.simpleKeys)-1] = simpleKey{
			possible:    true,
			required:    required,
			tab:         s.tabBefore,
			tokenNumber: s.tokensParsed + len(s.tokens),
			mark:        s.mark,
		}
	}
}

func (s *scanner) removeSimpleKey() {
	k := &s.simpleKeys[len(s.simpleKeys)-1]
	if k.possible && k.required {
		s.fail(k.mark, "could not find expected ':'")
	}
	k.possible = false
}

func (s *scanner) rollIndent(column, number int, typ tokenType, m Mark, tab bool) {
	if s.flowLevel > 0 {
		return
	}
	if s.indent < column {
		if tab {
			s.fail(m, "a tab character cannot indent a block collection")
		}
		s.indents = append(s.indents, s.indent)
		s.indent = column
		t := token{typ: typ, start: m, end: m}
		if number == -1 {
			s.push(t)
		} else {
			s.insert(number-s.tokensParsed, t)
		}
	}
}

func (s *scanner) unrollIndent(column int) {
	if s.flowLevel > 0 {
		return
	}
	for s.indent > column {
		s.push(token{typ: tBlockEnd, start: s.mark, end: s.mark})
		s.indent = s.indents[len(s.indents)-1]
		s.indents = s.indents[:len(s.indents)-1]
	}
}

func (s *scanner) fetchStreamEnd() {
	if s.mark.Column != 0 {
		s.mark.Column = 0
		s.mark.Line++
	}
	s.unrollIndent(-1)
	s.removeSimpleKey()
	s.simpleKeyAllowed = false
	s.push(token{typ: tStreamEnd, start: s.mark, end: s.mark})
}

func (s *scanner) fetchDocumentIndicator(typ tokenType) {
	s.unrollIndent(-1)
	s.removeSimpleKey()
	s.simpleKeyAllowed = false
	start := s.mark
	s.skip()
	s.skip()
	s.skip()
	s.push(token{typ: typ, start: start, end: s.mark})
}

func (s *scanner) fetchFlowCollectionStart(typ tokenType) {
	s.saveSimpleKey()
	s.simpleKeys = append(s.simpleKeys, simpleKey{})
	s.flowSeq = append(s.flowSeq, typ == tFlowSequenceStart)
	s.flowLevel++
	if s.flowLevel > maxDepth {
		s.fail(s.mark, "flow collections nested too deeply")
	}
	s.simpleKeyAllowed = true
	start := s.mark
	s.skip()
	s.push(token{typ: typ, start: start, end: s.mark})
}

func (s *scanner) fetchFlowCollectionEnd(typ tokenType) {
	s.removeSimpleKey()
	if s.flowLevel > 0 {
		s.flowLevel--
		s.simpleKeys = s.simpleKeys[:len(s.simpleKeys)-1]
		s.flowSeq = s.flowSeq[:len(s.flowSeq)-1]
	}
	s.simpleKeyAllowed = false
	start := s.mark
	s.skip()
	s.push(token{typ: typ, start: start, end: s.mark})
}

func (s *scanner) fetchFlowEntry() {
	s.removeSimpleKey()
	s.simpleKeyAllowed = true
	start := s.mark
	s.skip()
	s.push(token{typ: tFlowEntry, start: start, end: s.mark})
}

func (s *scanner) fetchBlockEntry() {
	if s.flowLevel == 0 {
		if !s.simpleKeyAllowed {
			s.fail(s.mark, "block sequence entries are not allowed in this context")
		}
		s.rollIndent(s.mark.Column, -1, tBlockSequenceStart, s.mark, s.tabBefore)
	}
	s.removeSimpleKey()
	s.simpleKeyAllowed = true
	start := s.mark
	s.skip()
	s.push(token{typ: tBlockEntry, start: start, end: s.mark})
}

func (s *scanner) fetchKey() {
	if s.flowLevel == 0 {
		if !s.simpleKeyAllowed {
			s.fail(s.mark, "mapping keys are not allowed in this context")
		}
		s.rollIndent(s.mark.Column, -1, tBlockMappingStart, s.mark, s.tabBefore)
	}
	s.removeSimpleKey()
	s.simpleKeyAllowed = s.flowLevel == 0
	start := s.mark
	s.skip()
	s.push(token{typ: tKey, start: start, end: s.mark})
}

func (s *scanner) fetchValue() {
	k := &s.simpleKeys[len(s.simpleKeys)-1]
	if k.possible {
		s.insert(k.tokenNumber-s.tokensParsed, token{typ: tKey, start: k.mark, end: k.mark})
		s.rollIndent(k.mark.Column, k.tokenNumber, tBlockMappingStart, k.mark, k.tab)
		k.possible = false
		s.simpleKeyAllowed = false
	} else {
		if s.flowLevel == 0 {
			if !s.simpleKeyAllowed {
				s.fail(s.mark, "mapping values are not allowed in this context")
			}
			s.rollIndent(s.mark.Column, -1, tBlockMappingStart, s.mark, s.tabBefore)
		}
		s.simpleKeyAllowed = s.flowLevel == 0
	}
	start := s.mark
	s.skip()
	s.push(token{typ: tValue, start: start, end: s.mark})
}

func (s *scanner) fetchAnchor(typ tokenType) {
	s.saveSimpleKey()
	s.simpleKeyAllowed = false
	start := s.mark
	s.skip()
	b := s.mark.Index
	for c := s.ch(); !isBlankz(c) && !isFlowIndicator(c); c = s.ch() {
		s.skip()
	}
	if s.mark.Index == b {
		s.fail(start, "anchor or alias with no name")
	}
	s.push(token{typ: typ, start: start, end: s.mark, value: string(s.src[b:s.mark.Index])})
}

func (s *scanner) fetchDirective() {
	s.unrollIndent(-1)
	s.removeSimpleKey()
	s.simpleKeyAllowed = false
	start := s.mark
	s.skip()
	name := s.scanWhile(func(c rune) bool { return !isBlankz(c) })
	switch name {
	case "YAML":
		s.skipBlanksRequired()
		major := s.scanVersionNumber()
		if s.ch() != '.' {
			s.fail(s.mark, "expected '.' in %%YAML directive")
		}
		s.skip()
		minor := s.scanVersionNumber()
		if !isBlankz(s.ch()) {
			s.fail(s.mark, "unexpected characters after %%YAML version")
		}
		s.push(token{typ: tVersionDirective, start: start, end: s.mark, major: major, minor: minor})
	case "TAG":
		s.skipBlanksRequired()
		handle := s.scanTagHandle(true)
		s.skipBlanksRequired()
		prefix := s.scanTagURI(true, "")
		if !isBlankz(s.ch()) {
			s.fail(s.mark, "unexpected characters after %%TAG prefix")
		}
		s.push(token{typ: tTagDirective, start: start, end: s.mark, handle: handle, value: prefix})
	default:
		// Reserved directive: ignored, but it still needs a "---" after it.
		for !isBreakz(s.ch()) && !(s.ch() == '#' && isBlank(s.at(-1))) {
			s.skip()
		}
		s.push(token{typ: tReservedDirective, start: start, end: s.mark})
		s.skipDirectiveTail()
		return
	}
	s.skipDirectiveTail()
}

func (s *scanner) skipDirectiveTail() {
	for isBlank(s.ch()) {
		s.skip()
	}
	if s.ch() == '#' {
		if !isBlank(s.at(-1)) {
			s.fail(s.mark, "comment must be separated by whitespace")
		}
		for !isBreakz(s.ch()) {
			s.skip()
		}
	}
	if !isBreakz(s.ch()) {
		s.fail(s.mark, "expected a comment or line break after directive")
	}
}

func (s *scanner) skipBlanksRequired() {
	if !isBlank(s.ch()) {
		s.fail(s.mark, "expected whitespace in directive")
	}
	for isBlank(s.ch()) {
		s.skip()
	}
}

func (s *scanner) scanWhile(f func(rune) bool) string {
	b := s.mark.Index
	for c := s.ch(); c != 0 && f(c); c = s.ch() {
		s.skip()
	}
	return string(s.src[b:s.mark.Index])
}

func (s *scanner) scanVersionNumber() int {
	d := s.scanWhile(func(c rune) bool { return c >= '0' && c <= '9' })
	if d == "" || len(d) > 9 {
		s.fail(s.mark, "invalid version number in %%YAML directive")
	}
	n, _ := strconv.Atoi(d)
	return n
}

func isWordChar(c rune) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-'
}

// scanTagHandle scans "!", "!!" or "!word!".
func (s *scanner) scanTagHandle(directive bool) string {
	if s.ch() != '!' {
		s.fail(s.mark, "expected '!' to start a tag handle")
	}
	b := s.mark.Index
	s.skip()
	for isWordChar(s.ch()) {
		s.skip()
	}
	if s.ch() == '!' {
		s.skip()
	} else if directive && s.mark.Index-b > 1 {
		s.fail(s.mark, "expected '!' to end a tag handle")
	}
	return string(s.src[b:s.mark.Index])
}

func isURIChar(c rune, verbatim bool) bool {
	if c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
		return true
	}
	if strings.ContainsRune("-#;/?:@&=+$_.~*'()%!", c) {
		return true
	}
	if verbatim || true {
		// Flow indicators are allowed in tag prefixes and verbatim tags,
		// not in shorthand suffixes (callers check).
		return strings.ContainsRune(",[]", c)
	}
	return false
}

// scanTagURI scans URI characters, decoding %-escapes. In shorthand tag
// suffixes (directive false, verbatim false) flow indicators end the tag.
func (s *scanner) scanTagURI(allowFlow bool, head string) string {
	var b []byte
	b = append(b, head...)
	for {
		c := s.ch()
		if c == 0 || !isURIChar(c, allowFlow) || !allowFlow && (isFlowIndicator(c) || c == '!') {
			break
		}
		if c == '%' {
			var bs []byte
			for s.ch() == '%' {
				h, ok := hexVal(s.at(1), s.at(2))
				if !ok {
					s.fail(s.mark, "invalid %%-escape in tag")
				}
				bs = append(bs, h)
				s.skip()
				s.skip()
				s.skip()
			}
			if !utf8.Valid(bs) {
				s.fail(s.mark, "invalid UTF-8 in %%-escaped tag")
			}
			b = append(b, bs...)
			continue
		}
		b = utf8.AppendRune(b, c)
		s.skip()
	}
	if len(b) == 0 {
		s.fail(s.mark, "expected a tag URI")
	}
	return string(b)
}

func hexVal(a, b rune) (byte, bool) {
	h := func(c rune) (byte, bool) {
		switch {
		case c >= '0' && c <= '9':
			return byte(c - '0'), true
		case c >= 'a' && c <= 'f':
			return byte(c - 'a' + 10), true
		case c >= 'A' && c <= 'F':
			return byte(c - 'A' + 10), true
		}
		return 0, false
	}
	x, ok1 := h(a)
	y, ok2 := h(b)
	return x<<4 | y, ok1 && ok2
}

func (s *scanner) fetchTag() {
	s.saveSimpleKey()
	s.simpleKeyAllowed = false
	start := s.mark
	var handle, suffix string
	if s.at(1) == '<' {
		s.skip()
		s.skip()
		suffix = s.scanTagURI(true, "")
		if s.ch() != '>' {
			s.fail(s.mark, "expected '>' to end a verbatim tag")
		}
		s.skip()
	} else {
		// "!" alone, "!suffix", "!!suffix" or "!handle!suffix".
		h := s.scanTagHandleLoose()
		if len(h) > 1 && h[len(h)-1] == '!' {
			handle = h
			if isBlankz(s.ch()) || isFlowIndicator(s.ch()) && s.flowLevel > 0 {
				s.fail(s.mark, "tag %s has no suffix", h)
			}
			suffix = s.scanTagURI(false, "")
		} else {
			// h is "!" plus word characters: a primary-handle tag.
			handle = "!"
			rest := h[1:]
			if c := s.ch(); !isBlankz(c) && !(s.flowLevel > 0 && isFlowIndicator(c)) {
				suffix = s.scanTagURI(false, rest)
			} else {
				suffix = rest
			}
			if suffix == "" {
				handle = ""
				suffix = "!"
			}
		}
	}
	c := s.ch()
	if !isBlankz(c) && !(s.flowLevel > 0 && isFlowIndicator(c)) {
		s.fail(s.mark, "expected whitespace after tag")
	}
	s.push(token{typ: tTag, start: start, end: s.mark, handle: handle, value: suffix})
}

// scanTagHandleLoose reads '!' plus word characters and an optional
// closing '!'.
func (s *scanner) scanTagHandleLoose() string {
	b := s.mark.Index
	s.skip()
	for isWordChar(s.ch()) {
		s.skip()
	}
	if s.ch() == '!' {
		s.skip()
	}
	return string(s.src[b:s.mark.Index])
}

func (s *scanner) fetchBlockScalar(literal bool) {
	if s.mark.Column <= s.indent {
		s.fail(s.mark, "block scalar is not indented enough")
	}
	s.removeSimpleKey()
	s.simpleKeyAllowed = true
	s.scanBlockScalar(literal)
}

func (s *scanner) scanBlockScalar(literal bool) {
	start := s.mark
	s.skip()
	chomp, increment := 0, 0
	for i := 0; i < 2; i++ {
		c := s.ch()
		switch {
		case (c == '+' || c == '-') && chomp == 0:
			if c == '+' {
				chomp = 1
			} else {
				chomp = -1
			}
			s.skip()
		case c >= '1' && c <= '9' && increment == 0:
			increment = int(c - '0')
			s.skip()
		case c == '0':
			s.fail(s.mark, "block scalar indentation indicator must be 1-9")
		}
	}
	if !isBlankz(s.ch()) {
		s.fail(s.mark, "unexpected character after block scalar header")
	}
	for isBlank(s.ch()) {
		s.skip()
	}
	if s.ch() == '#' {
		if !isBlank(s.at(-1)) {
			s.fail(s.mark, "comment must be separated by whitespace")
		}
		for !isBreakz(s.ch()) {
			s.skip()
		}
	}
	if !isBreakz(s.ch()) {
		s.fail(s.mark, "expected a comment or line break after block scalar header")
	}
	if isBreak(s.ch()) {
		s.skipBreak()
	}
	end := s.mark

	parentIndent := s.indent
	indent := -1 // not yet known
	if increment > 0 {
		if parentIndent >= 0 {
			indent = parentIndent + increment
		} else {
			indent = increment
		}
	}
	var out, leadingBreak, trailingBreaks strings.Builder
	trailingBlank, leadingBlank := false, false

	indent, end = s.blockScalarBreaks(indent, parentIndent, &trailingBreaks, start, end)

	for s.mark.Column == indent && !s.eof() {
		if s.atDocumentMarker('-') || s.atDocumentMarker('.') {
			break
		}
		trailingBlank = isBlank(s.ch())
		if !literal && leadingBreak.String() == "\n" && !leadingBlank && !trailingBlank {
			if trailingBreaks.Len() == 0 {
				out.WriteByte(' ')
			}
			leadingBreak.Reset()
		} else {
			out.WriteString(leadingBreak.String())
			leadingBreak.Reset()
		}
		out.WriteString(trailingBreaks.String())
		trailingBreaks.Reset()
		leadingBlank = isBlank(s.ch())
		b := s.mark.Index
		for !isBreakz(s.ch()) {
			s.skip()
		}
		out.WriteString(string(s.src[b:s.mark.Index]))
		if s.eof() {
			// The end of input ends the last line like a line break.
			leadingBreak.WriteString("\n")
			break
		}
		leadingBreak.WriteString(s.readBreak())
		indent, end = s.blockScalarBreaks(indent, parentIndent, &trailingBreaks, start, end)
	}
	if chomp != -1 {
		out.WriteString(leadingBreak.String())
	}
	if chomp == 1 {
		out.WriteString(trailingBreaks.String())
	}
	style := FoldedStyle
	if literal {
		style = LiteralStyle
	}
	s.push(token{typ: tScalar, start: start, end: end, value: out.String(), style: style})
}

// blockScalarBreaks consumes indentation and empty lines before block
// scalar content, determining the indentation when it is not yet known.
func (s *scanner) blockScalarBreaks(indent, parentIndent int, breaks *strings.Builder, start, end Mark) (int, Mark) {
	min := parentIndent + 1
	if min < 0 {
		min = 0
	}
	maxIndent := 0
	for {
		for (indent < 0 || s.mark.Column < indent) && s.ch() == ' ' {
			s.skip()
		}
		if s.mark.Column > maxIndent {
			maxIndent = s.mark.Column
		}
		if s.ch() == '\t' && (indent < 0 || s.mark.Column < indent) {
			i := 0
			for isBlank(s.at(i)) {
				i++
			}
			blankLine := isBreakz(s.at(i))
			switch {
			case indent < 0 && s.mark.Column >= min && s.mark.Column >= maxIndent:
				// The tab is content; the spaces before it are the
				// indentation.
			case indent >= 0 && blankLine:
				// Ends the scalar; the line is plain whitespace.
			default:
				s.fail(s.mark, "found a tab character where an indentation space is expected")
			}
		}
		if s.eof() && s.mark.Column > 0 && breaks.Len() == 0 && s.mark.Line > start.Line {
			// A block scalar made of one line of spaces with no line
			// break (yaml-test-suite JEF9/02).
			breaks.WriteString("\n")
			end = s.mark
			break
		}
		if !isBreak(s.ch()) {
			break
		}
		breaks.WriteString(s.readBreak())
		end = s.mark
	}
	if indent < 0 {
		indent = maxIndent
		if indent < min {
			indent = min
		}
		if indent < 1 && parentIndent >= 0 {
			indent = 1
		}
		// Leading empty lines must not be more indented than the first
		// content line.
		if !s.eof() && !isBreakz(s.ch()) && s.mark.Column < maxIndent && s.mark.Column >= min {
			s.fail(s.mark, "leading empty lines of a block scalar are indented more than its content")
		}
	}
	return indent, end
}

func (s *scanner) fetchFlowScalar(single bool) {
	s.saveSimpleKey()
	s.simpleKeyAllowed = false
	s.scanFlowScalar(single)
}

func (s *scanner) scanFlowScalar(single bool) {
	start := s.mark
	s.skip()
	var out strings.Builder
	var leadingBreak, trailingBreaks, whitespaces strings.Builder
	for {
		if s.mark.Column == 0 && (s.atDocumentMarker('-') || s.atDocumentMarker('.')) {
			s.fail(s.mark, "document marker inside a quoted scalar")
		}
		if s.eof() {
			s.fail(start, "unterminated quoted scalar")
		}
		leadingBlanks := false
		for !isBlankz(s.ch()) {
			c := s.ch()
			if single && c == '\'' && s.at(1) == '\'' {
				out.WriteByte('\'')
				s.skip()
				s.skip()
				continue
			}
			if single && c == '\'' || !single && c == '"' {
				break
			}
			if !single && c == '\\' && isBreak(s.at(1)) {
				s.skip()
				s.skipBreak()
				leadingBlanks = true
				// The continuation line must be indented like any other.
				j := 0
				for s.at(j) == ' ' {
					j++
				}
				for isBlank(s.at(j)) {
					j++
				}
				if !isBreakz(s.at(j)) && s.at(j) != '"' && s.mark.Column+countSpaces(s, j) <= s.indent {
					s.fail(s.mark, "quoted scalar continuation line is not indented enough")
				}
				break
			}
			if !single && c == '\\' {
				s.escape(&out)
				continue
			}
			out.WriteRune(c)
			s.skip()
		}
		c := s.ch()
		if single && c == '\'' || !single && c == '"' {
			break
		}
		for isBlank(s.ch()) || isBreak(s.ch()) {
			if isBlank(s.ch()) {
				if !leadingBlanks {
					whitespaces.WriteRune(s.ch())
				}
				s.skip()
				continue
			}
			if !leadingBlanks {
				whitespaces.Reset()
				leadingBreak.WriteString(s.readBreak())
				leadingBlanks = true
			} else {
				trailingBreaks.WriteString(s.readBreak())
			}
			// Continuation lines must be indented past the enclosing
			// block's indentation.
			for s.ch() == ' ' || s.ch() == '\t' && s.mark.Column > s.indent {
				if !leadingBlanks {
					whitespaces.WriteRune(s.ch())
				}
				s.skip()
			}
			if !isBreakz(s.ch()) && s.mark.Column <= s.indent {
				s.fail(s.mark, "quoted scalar continuation line is not indented enough")
			}
		}
		if leadingBlanks {
			if leadingBreak.Len() > 0 {
				if trailingBreaks.Len() == 0 {
					out.WriteByte(' ')
				} else {
					out.WriteString(trailingBreaks.String())
				}
			} else {
				out.WriteString(trailingBreaks.String())
			}
			leadingBreak.Reset()
			trailingBreaks.Reset()
		} else {
			out.WriteString(whitespaces.String())
			whitespaces.Reset()
		}
	}
	s.skip()
	style := DoubleQuotedStyle
	if single {
		style = SingleQuotedStyle
	}
	s.push(token{typ: tScalar, start: start, end: s.mark, value: out.String(), style: style})
}

// countSpaces counts the spaces before the first tab among the next n
// characters.
func countSpaces(s *scanner, n int) int {
	i := 0
	for i < n && s.at(i) == ' ' {
		i++
	}
	return i
}

func (s *scanner) escape(out *strings.Builder) {
	at := s.mark
	c := s.at(1)
	n := 0
	switch c {
	case '0':
		out.WriteByte(0)
	case 'a':
		out.WriteByte('\a')
	case 'b':
		out.WriteByte('\b')
	case 't', '\t':
		out.WriteByte('\t')
	case 'n':
		out.WriteByte('\n')
	case 'v':
		out.WriteByte('\v')
	case 'f':
		out.WriteByte('\f')
	case 'r':
		out.WriteByte('\r')
	case 'e':
		out.WriteByte(0x1b)
	case ' ':
		out.WriteByte(' ')
	case '"':
		out.WriteByte('"')
	case '/':
		out.WriteByte('/')
	case '\\':
		out.WriteByte('\\')
	case 'N':
		out.WriteRune(0x85)
	case '_':
		out.WriteRune(0xa0)
	case 'L':
		out.WriteRune(0x2028)
	case 'P':
		out.WriteRune(0x2029)
	case 'x':
		n = 2
	case 'u':
		n = 4
	case 'U':
		n = 8
	default:
		s.fail(at, "invalid escape sequence \\%c", c)
	}
	s.skip()
	s.skip()
	if n > 0 {
		var r rune
		for i := 0; i < n; i++ {
			h, ok := hexVal('0', s.ch())
			if !ok {
				s.fail(at, "invalid hex digit in escape sequence")
			}
			r = r<<4 | rune(h)
			s.skip()
		}
		if r < 0 || r > utf8.MaxRune || r >= 0xd800 && r <= 0xdfff {
			s.fail(at, "escape is not a Unicode scalar value")
		}
		out.WriteRune(r)
	}
}

func (s *scanner) fetchPlainScalar() {
	s.saveSimpleKey()
	s.simpleKeyAllowed = false
	s.scanPlainScalar()
}

func (s *scanner) scanPlainScalar() {
	start := s.mark
	end := s.mark
	indent := s.indent + 1
	var out, leadingBreak, trailingBreaks, whitespaces strings.Builder
	leadingBlanks := false
	for {
		if s.mark.Column == 0 && (s.atDocumentMarker('-') || s.atDocumentMarker('.')) {
			break
		}
		if s.ch() == '#' {
			break
		}
		for !isBlankz(s.ch()) {
			c := s.ch()
			if c == ':' {
				n := s.at(1)
				if isBlankz(n) || s.flowLevel > 0 && isFlowIndicator(n) {
					break
				}
			}
			if s.flowLevel > 0 && isFlowIndicator(c) {
				break
			}
			if leadingBlanks || whitespaces.Len() > 0 {
				if leadingBlanks {
					if leadingBreak.Len() > 0 && trailingBreaks.Len() == 0 {
						out.WriteByte(' ')
					} else {
						out.WriteString(trailingBreaks.String())
					}
					leadingBreak.Reset()
					trailingBreaks.Reset()
					leadingBlanks = false
				} else {
					out.WriteString(whitespaces.String())
					whitespaces.Reset()
				}
			}
			out.WriteRune(c)
			s.skip()
			end = s.mark
		}
		if !(isBlank(s.ch()) || isBreak(s.ch())) {
			break
		}
		tabChecked := false // the tab lookahead was done for this line
		for isBlank(s.ch()) || isBreak(s.ch()) {
			if isBlank(s.ch()) {
				if leadingBlanks && s.mark.Column < indent && s.ch() == '\t' && !tabChecked {
					// A tab in indentation: allowed only if the line has
					// no further content. The lookahead covers every
					// blank up to the content, so one per line is enough;
					// one per tab made a line of tabs quadratic (#426).
					tabChecked = true
					i := 0
					for isBlank(s.at(i)) {
						i++
					}
					if !isBreakz(s.at(i)) && s.at(i) != '#' {
						s.fail(s.mark, "found a tab character that violates indentation")
					}
				}
				if !leadingBlanks {
					whitespaces.WriteRune(s.ch())
				}
				s.skip()
			} else {
				if !leadingBlanks {
					whitespaces.Reset()
					leadingBreak.WriteString(s.readBreak())
					leadingBlanks = true
				} else {
					trailingBreaks.WriteString(s.readBreak())
				}
				tabChecked = false
			}
		}
		if s.mark.Column < indent {
			if s.flowLevel > 0 && leadingBlanks && !s.eof() && !isBreakz(s.ch()) && s.ch() != '#' {
				s.fail(s.mark, "flow content is not indented enough")
			}
			break
		}
	}
	s.push(token{typ: tScalar, start: start, end: end, value: out.String(), style: PlainStyle})
	if leadingBlanks {
		s.simpleKeyAllowed = true
	}
}
