package html

import (
	"io"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// TokenType is the kind of a Token.
type TokenType uint8

const (
	// EOFToken ends the token stream.
	EOFToken TokenType = iota
	// TextToken is a run of character tokens. Data is the text. It may
	// contain U+0000 where the spec emits a NULL character token.
	TextToken
	// StartTagToken is a start tag. Data is the lowercased tag name.
	StartTagToken
	// EndTagToken is an end tag. Data is the lowercased tag name.
	EndTagToken
	// CommentToken is a comment. Data is the comment text.
	CommentToken
	// DoctypeToken is a DOCTYPE. Data is the name.
	DoctypeToken
	// ProcessingInstructionToken is a processing instruction such as
	// <?target data?>. Data is the target and Value the data.
	ProcessingInstructionToken
)

// String returns the TokenType as readable text.
func (t TokenType) String() string {
	switch t {
	case EOFToken:
		return "EOF"
	case TextToken:
		return "Text"
	case StartTagToken:
		return "StartTag"
	case EndTagToken:
		return "EndTag"
	case CommentToken:
		return "Comment"
	case DoctypeToken:
		return "Doctype"
	case ProcessingInstructionToken:
		return "ProcessingInstruction"
	}
	return "Invalid"
}

// Attribute is an element attribute. Namespace is "" for ordinary
// attributes; for adjusted foreign attributes it is one of XLinkNS,
// XMLNS or XMLNSNS, with the prefix in Prefix.
type Attribute struct {
	Namespace string
	Prefix    string
	Key       string
	Val       string
}

// Token is a token produced by a Tokenizer.
type Token struct {
	Type TokenType
	// Data is the tag name, text, comment text or DOCTYPE name.
	Data string
	// Attr holds a start tag's attributes in source order. Duplicates are
	// dropped (the first wins), as the spec requires.
	Attr []Attribute
	// SelfClosing is set for a start tag written as <name/>.
	SelfClosing bool
	// Value is a processing instruction's data.
	Value string

	// DOCTYPE fields. The Has fields distinguish a missing identifier from
	// an empty one.
	PublicID, SystemID       string
	HasName                  bool
	HasPublicID, HasSystemID bool
	ForceQuirks              bool
}

// State is a tokenizer state that a tree builder (or a test) may set.
type State uint8

// Tokenizer states that callers may select with SetState.
const (
	DataState State = iota
	RCDATAState
	RAWTEXTState
	ScriptDataState
	PLAINTEXTState
	CDATASectionState

	tagOpenState
	endTagOpenState
	tagNameState
	rcdataLessThanState
	rcdataEndTagOpenState
	rcdataEndTagNameState
	rawtextLessThanState
	rawtextEndTagOpenState
	rawtextEndTagNameState
	scriptLessThanState
	scriptEndTagOpenState
	scriptEndTagNameState
	scriptEscapeStartState
	scriptEscapeStartDashState
	scriptEscapedState
	scriptEscapedDashState
	scriptEscapedDashDashState
	scriptEscapedLessThanState
	scriptEscapedEndTagOpenState
	scriptEscapedEndTagNameState
	scriptDoubleEscapeStartState
	scriptDoubleEscapedState
	scriptDoubleEscapedDashState
	scriptDoubleEscapedDashDashState
	scriptDoubleEscapedLessThanState
	scriptDoubleEscapeEndState
	beforeAttrNameState
	attrNameState
	afterAttrNameState
	beforeAttrValueState
	attrValueDoubleState
	attrValueSingleState
	attrValueUnquotedState
	afterAttrValueQuotedState
	selfClosingStartTagState
	bogusCommentState
	markupDeclarationOpenState
	commentStartState
	commentStartDashState
	commentState
	commentLessThanState
	commentLessThanBangState
	commentLessThanBangDashState
	commentLessThanBangDashDashState
	commentEndDashState
	commentEndState
	commentEndBangState
	doctypeState
	beforeDoctypeNameState
	doctypeNameState
	afterDoctypeNameState
	afterDoctypePublicKeywordState
	beforeDoctypePublicIDState
	doctypePublicIDDoubleState
	doctypePublicIDSingleState
	afterDoctypePublicIDState
	betweenDoctypeIDsState
	afterDoctypeSystemKeywordState
	beforeDoctypeSystemIDState
	doctypeSystemIDDoubleState
	doctypeSystemIDSingleState
	afterDoctypeSystemIDState
	bogusDoctypeState
	cdataBracketState
	cdataEndState
	charRefState
	namedCharRefState
	ambiguousAmpersandState
	numericCharRefState
	hexCharRefStartState
	decCharRefStartState
	hexCharRefState
	decCharRefState
	numericCharRefEndState
	piOpenState
	piTargetState
	afterPITargetState
	piDataState
	piQuestionableState
)

const eof = -1

// Tokenizer splits HTML into tokens following the WHATWG tokenization
// algorithm (HTML Standard section 13.2.5). Parse errors are not
// reported; the token stream is what a browser produces.
type Tokenizer struct {
	src   string
	pos   int
	lastW int // width of the last consumed rune, for reconsume

	state       State
	returnState State
	lastStart   string
	// AllowCDATA reports whether <![CDATA[ opens a CDATA section (the
	// adjusted current node is not an HTML element). The tree builder
	// sets it; a bare tokenizer treats CDATA as a bogus comment.
	allowCDATA func() bool

	text  strings.Builder // pending character data
	queue []Token

	// Current tag, comment or doctype being built.
	cur      Token
	dacc     strings.Builder // comment/DOCTYPE/tag-name text of cur
	vacc     strings.Builder // processing instruction data of cur
	pacc     strings.Builder // public identifier of cur
	sacc     strings.Builder // system identifier of cur
	attrName strings.Builder
	attrVal  strings.Builder
	inAttr   bool
	// attrSeen indexes the names of cur.Attr once a tag has attrSetMin
	// attributes, so that duplicate checks stay constant time.
	attrSeen map[string]struct{}
	buf      strings.Builder // the spec's temporary buffer
	charCode int
	eofSent  bool
}

// NewTokenizer returns a tokenizer for UTF-8 input read from r (a BOM is
// stripped; invalid bytes become U+FFFD). It reads all of r into memory;
// input over DefaultMaxBytes gives ErrTooLarge (read larger input
// yourself and use NewTokenizerString). Use Decode or Parse for input in
// other encodings.
func NewTokenizer(r io.Reader) (*Tokenizer, error) {
	b, err := readAll(r, DefaultMaxBytes)
	if err != nil {
		return nil, err
	}
	return NewTokenizerString(textenc.UTF8Decode(b)), nil
}

// NewTokenizerString returns a tokenizer for already-decoded text.
func NewTokenizerString(s string) *Tokenizer {
	return &Tokenizer{src: preprocess(s)}
}

// preprocess normalizes newlines (CRLF and CR become LF) and replaces
// invalid UTF-8, as the input stream preprocessing step requires.
func preprocess(s string) string {
	if !utf8.ValidString(s) {
		s = textenc.UTF8DecodeWithoutBOM([]byte(s))
	}
	if strings.IndexByte(s, '\r') < 0 {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// SetState switches the tokenizer state, as the tree builder does after
// <title>, <script>, <plaintext> and similar tags.
func (z *Tokenizer) SetState(s State) { z.state = s }

// SetLastStartTag sets the name used to decide whether an end tag is an
// "appropriate end tag" in the RCDATA, RAWTEXT and script data states.
func (z *Tokenizer) SetLastStartTag(name string) { z.lastStart = name }

func (z *Tokenizer) consume() rune {
	if z.pos >= len(z.src) {
		z.lastW = 0
		return eof
	}
	c := z.src[z.pos]
	if c < utf8.RuneSelf {
		z.pos++
		z.lastW = 1
		return rune(c)
	}
	r, w := utf8.DecodeRuneInString(z.src[z.pos:])
	z.pos += w
	z.lastW = w
	return r
}

func (z *Tokenizer) reconsume(s State) {
	z.pos -= z.lastW
	z.lastW = 0
	z.state = s
}

func (z *Tokenizer) flushText() {
	if z.text.Len() > 0 {
		z.queue = append(z.queue, Token{Type: TextToken, Data: z.text.String()})
		z.text.Reset()
	}
}

func (z *Tokenizer) emitChar(r rune) { z.text.WriteRune(r) }

func (z *Tokenizer) emitString(s string) { z.text.WriteString(s) }

func (z *Tokenizer) emit(t Token) {
	z.flushText()
	if t.Type == StartTagToken {
		z.lastStart = t.Data
	}
	z.queue = append(z.queue, t)
}

func (z *Tokenizer) emitCurrent() {
	z.finishAttr()
	z.syncCur()
	t := z.cur
	z.setCur(Token{})
	if t.Type == EndTagToken {
		t.Attr = nil
		t.SelfClosing = false
	}
	z.emit(t)
}

// setCur starts a new current token. Text that grows one piece at a time
// (comment and DOCTYPE text, processing instruction data) accumulates in
// builders and is copied into z.cur when the token is emitted, so that a
// long comment costs linear time.
func (z *Tokenizer) setCur(t Token) {
	z.cur = t
	z.attrSeen = nil
	z.dacc.Reset()
	z.dacc.WriteString(t.Data)
	z.vacc.Reset()
	z.pacc.Reset()
	z.sacc.Reset()
}

// syncCur stores the accumulated text in z.cur.
func (z *Tokenizer) syncCur() {
	switch z.cur.Type {
	case CommentToken, DoctypeToken, ProcessingInstructionToken:
		z.cur.Data = z.dacc.String()
		if z.vacc.Len() > 0 {
			z.cur.Value = z.vacc.String()
		}
		if z.pacc.Len() > 0 {
			z.cur.PublicID = z.pacc.String()
		}
		if z.sacc.Len() > 0 {
			z.cur.SystemID = z.sacc.String()
		}
	}
}

func (z *Tokenizer) addData(s string)     { z.dacc.WriteString(s) }
func (z *Tokenizer) addValue(s string)    { z.vacc.WriteString(s) }
func (z *Tokenizer) addPublicID(s string) { z.pacc.WriteString(s) }
func (z *Tokenizer) addSystemID(s string) { z.sacc.WriteString(s) }

// attrSetMin is the attribute count from which names are indexed.
const attrSetMin = 16

func (z *Tokenizer) startAttr() {
	z.finishAttr()
	z.inAttr = true
}

func (z *Tokenizer) finishAttr() {
	if !z.inAttr {
		return
	}
	z.inAttr = false
	name := z.attrName.String()
	val := z.attrVal.String()
	z.attrName.Reset()
	z.attrVal.Reset()
	if n := len(z.cur.Attr); n >= attrSetMin {
		if z.attrSeen == nil {
			z.attrSeen = make(map[string]struct{}, 2*n)
			for _, a := range z.cur.Attr {
				z.attrSeen[a.Key] = struct{}{}
			}
		}
		if _, dup := z.attrSeen[name]; dup {
			return // duplicate-attribute: dropped
		}
		z.attrSeen[name] = struct{}{}
	} else {
		for _, a := range z.cur.Attr {
			if a.Key == name {
				return // duplicate-attribute: dropped
			}
		}
	}
	z.cur.Attr = append(z.cur.Attr, Attribute{Key: name, Val: val})
}

func (z *Tokenizer) appropriateEnd() bool {
	return z.lastStart != "" && z.cur.Data == z.lastStart
}

func isAlpha(c rune) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isDigit(c rune) bool { return c >= '0' && c <= '9' }
func isAlnum(c rune) bool { return isAlpha(c) || isDigit(c) }
func isHex(c rune) bool   { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
func isSpace(c rune) bool { return c == '\t' || c == '\n' || c == '\f' || c == ' ' }
func toLower(c rune) rune {
	if c >= 'A' && c <= 'Z' {
		return c + 32
	}
	return c
}

func (z *Tokenizer) lookingAt(s string, fold bool) bool {
	if len(z.src)-z.pos < len(s) {
		return false
	}
	t := z.src[z.pos : z.pos+len(s)]
	if fold {
		return strings.EqualFold(t, s)
	}
	return t == s
}

// Next returns the next token. After EOFToken it keeps returning
// EOFToken.
func (z *Tokenizer) Next() Token {
	for len(z.queue) == 0 {
		if z.eofSent {
			return Token{Type: EOFToken}
		}
		z.step()
	}
	t := z.queue[0]
	z.queue = z.queue[1:]
	if t.Type == EOFToken {
		z.eofSent = true
	}
	return t
}

func (z *Tokenizer) emitEOF() {
	z.flushText()
	z.queue = append(z.queue, Token{Type: EOFToken})
}

// step runs the state machine until at least one token is queued or the
// input ends. Character data accumulates in z.text across iterations.
func (z *Tokenizer) step() {
	for len(z.queue) == 0 {
		z.run1()
	}
}

func (z *Tokenizer) run1() {
	switch z.state {
	case DataState:
		// Fast path: copy plain text up to the next special byte.
		i := z.pos
		for i < len(z.src) && z.src[i] != '&' && z.src[i] != '<' && z.src[i] != 0 {
			i++
		}
		if i > z.pos {
			z.text.WriteString(z.src[z.pos:i])
			z.pos = i
		}
		switch c := z.consume(); c {
		case '&':
			z.returnState = DataState
			z.state = charRefState
		case '<':
			z.state = tagOpenState
		case 0:
			z.emitChar(0)
		case eof:
			z.emitEOF()
		default:
			z.emitChar(c)
		}

	case RCDATAState:
		switch c := z.consume(); c {
		case '&':
			z.returnState = RCDATAState
			z.state = charRefState
		case '<':
			z.state = rcdataLessThanState
		case 0:
			z.emitChar('�')
		case eof:
			z.emitEOF()
		default:
			z.emitChar(c)
		}

	case RAWTEXTState:
		switch c := z.consume(); c {
		case '<':
			z.state = rawtextLessThanState
		case 0:
			z.emitChar('�')
		case eof:
			z.emitEOF()
		default:
			z.emitChar(c)
		}

	case ScriptDataState:
		switch c := z.consume(); c {
		case '<':
			z.state = scriptLessThanState
		case 0:
			z.emitChar('�')
		case eof:
			z.emitEOF()
		default:
			z.emitChar(c)
		}

	case PLAINTEXTState:
		switch c := z.consume(); c {
		case 0:
			z.emitChar('�')
		case eof:
			z.emitEOF()
		default:
			z.emitChar(c)
		}

	case tagOpenState:
		switch c := z.consume(); {
		case c == '!':
			z.state = markupDeclarationOpenState
		case c == '/':
			z.state = endTagOpenState
		case isAlpha(c):
			z.setCur(Token{Type: StartTagToken})
			z.reconsume(tagNameState)
		case c == '?':
			z.buf.Reset()
			z.state = piOpenState
		case c == eof:
			z.emitChar('<')
			z.emitEOF()
		default:
			z.emitChar('<')
			z.reconsume(DataState)
		}

	case endTagOpenState:
		switch c := z.consume(); {
		case isAlpha(c):
			z.setCur(Token{Type: EndTagToken})
			z.reconsume(tagNameState)
		case c == '>':
			z.state = DataState
		case c == eof:
			z.emitString("</")
			z.emitEOF()
		default:
			z.setCur(Token{Type: CommentToken})
			z.reconsume(bogusCommentState)
		}

	case tagNameState:
		var name strings.Builder
		name.WriteString(z.cur.Data)
		for {
			c := z.consume()
			switch {
			case isSpace(c):
				z.cur.Data = name.String()
				z.state = beforeAttrNameState
				return
			case c == '/':
				z.cur.Data = name.String()
				z.state = selfClosingStartTagState
				return
			case c == '>':
				z.cur.Data = name.String()
				z.state = DataState
				z.emitCurrent()
				return
			case c == 0:
				name.WriteRune('�')
			case c == eof:
				z.emitEOF()
				return
			default:
				name.WriteRune(toLower(c))
			}
		}

	case rcdataLessThanState, rawtextLessThanState, scriptLessThanState:
		text := map[State]State{rcdataLessThanState: RCDATAState, rawtextLessThanState: RAWTEXTState, scriptLessThanState: ScriptDataState}[z.state]
		open := map[State]State{rcdataLessThanState: rcdataEndTagOpenState, rawtextLessThanState: rawtextEndTagOpenState, scriptLessThanState: scriptEndTagOpenState}[z.state]
		c := z.consume()
		switch {
		case c == '/':
			z.buf.Reset()
			z.state = open
		case c == '!' && z.state == scriptLessThanState:
			z.emitString("<!")
			z.state = scriptEscapeStartState
		default:
			z.emitChar('<')
			z.reconsume(text)
		}

	case rcdataEndTagOpenState, rawtextEndTagOpenState, scriptEndTagOpenState, scriptEscapedEndTagOpenState:
		var text, name State
		switch z.state {
		case rcdataEndTagOpenState:
			text, name = RCDATAState, rcdataEndTagNameState
		case rawtextEndTagOpenState:
			text, name = RAWTEXTState, rawtextEndTagNameState
		case scriptEndTagOpenState:
			text, name = ScriptDataState, scriptEndTagNameState
		default:
			text, name = scriptEscapedState, scriptEscapedEndTagNameState
		}
		if c := z.consume(); isAlpha(c) {
			z.setCur(Token{Type: EndTagToken})
			z.reconsume(name)
		} else {
			z.emitString("</")
			z.reconsume(text)
		}

	case rcdataEndTagNameState, rawtextEndTagNameState, scriptEndTagNameState, scriptEscapedEndTagNameState:
		var text State
		switch z.state {
		case rcdataEndTagNameState:
			text = RCDATAState
		case rawtextEndTagNameState:
			text = RAWTEXTState
		case scriptEndTagNameState:
			text = ScriptDataState
		default:
			text = scriptEscapedState
		}
		c := z.consume()
		switch {
		case isSpace(c) && z.appropriateEnd():
			z.state = beforeAttrNameState
		case c == '/' && z.appropriateEnd():
			z.state = selfClosingStartTagState
		case c == '>' && z.appropriateEnd():
			z.state = DataState
			z.emitCurrent()
		case isAlpha(c):
			if len(z.cur.Data) <= len(z.lastStart) { // longer names can never match
				z.addData(string(toLower(c)))
				z.cur.Data = z.dacc.String()
			}
			z.buf.WriteRune(c)
		default:
			// Not an appropriate end tag: "</" and the letters as typed
			// become text.
			z.emitString("</")
			z.emitString(z.buf.String())
			z.reconsume(text)
		}

	case scriptEscapeStartState:
		if c := z.consume(); c == '-' {
			z.emitChar('-')
			z.state = scriptEscapeStartDashState
		} else {
			z.reconsume(ScriptDataState)
		}

	case scriptEscapeStartDashState:
		if c := z.consume(); c == '-' {
			z.emitChar('-')
			z.state = scriptEscapedDashDashState
		} else {
			z.reconsume(ScriptDataState)
		}

	case scriptEscapedState:
		switch c := z.consume(); c {
		case '-':
			z.emitChar('-')
			z.state = scriptEscapedDashState
		case '<':
			z.state = scriptEscapedLessThanState
		case 0:
			z.emitChar('�')
		case eof:
			z.emitEOF()
		default:
			z.emitChar(c)
		}

	case scriptEscapedDashState:
		switch c := z.consume(); c {
		case '-':
			z.emitChar('-')
			z.state = scriptEscapedDashDashState
		case '<':
			z.state = scriptEscapedLessThanState
		case 0:
			z.emitChar('�')
			z.state = scriptEscapedState
		case eof:
			z.emitEOF()
		default:
			z.emitChar(c)
			z.state = scriptEscapedState
		}

	case scriptEscapedDashDashState:
		switch c := z.consume(); c {
		case '-':
			z.emitChar('-')
		case '<':
			z.state = scriptEscapedLessThanState
		case '>':
			z.emitChar('>')
			z.state = ScriptDataState
		case 0:
			z.emitChar('�')
			z.state = scriptEscapedState
		case eof:
			z.emitEOF()
		default:
			z.emitChar(c)
			z.state = scriptEscapedState
		}

	case scriptEscapedLessThanState:
		switch c := z.consume(); {
		case c == '/':
			z.buf.Reset()
			z.state = scriptEscapedEndTagOpenState
		case isAlpha(c):
			z.buf.Reset()
			z.emitChar('<')
			z.reconsume(scriptDoubleEscapeStartState)
		default:
			z.emitChar('<')
			z.reconsume(scriptEscapedState)
		}

	case scriptDoubleEscapeStartState, scriptDoubleEscapeEndState:
		yes, no := scriptDoubleEscapedState, scriptEscapedState
		if z.state == scriptDoubleEscapeEndState {
			yes, no = scriptEscapedState, scriptDoubleEscapedState
		}
		c := z.consume()
		switch {
		case isSpace(c) || c == '/' || c == '>':
			if z.buf.String() == "script" {
				z.state = yes
			} else {
				z.state = no
			}
			z.emitChar(c)
		case isAlpha(c):
			z.buf.WriteRune(toLower(c))
			z.emitChar(c)
		default:
			z.reconsume(no)
		}

	case scriptDoubleEscapedState:
		switch c := z.consume(); c {
		case '-':
			z.emitChar('-')
			z.state = scriptDoubleEscapedDashState
		case '<':
			z.emitChar('<')
			z.state = scriptDoubleEscapedLessThanState
		case 0:
			z.emitChar('�')
		case eof:
			z.emitEOF()
		default:
			z.emitChar(c)
		}

	case scriptDoubleEscapedDashState:
		switch c := z.consume(); c {
		case '-':
			z.emitChar('-')
			z.state = scriptDoubleEscapedDashDashState
		case '<':
			z.emitChar('<')
			z.state = scriptDoubleEscapedLessThanState
		case 0:
			z.emitChar('�')
			z.state = scriptDoubleEscapedState
		case eof:
			z.emitEOF()
		default:
			z.emitChar(c)
			z.state = scriptDoubleEscapedState
		}

	case scriptDoubleEscapedDashDashState:
		switch c := z.consume(); c {
		case '-':
			z.emitChar('-')
		case '<':
			z.emitChar('<')
			z.state = scriptDoubleEscapedLessThanState
		case '>':
			z.emitChar('>')
			z.state = ScriptDataState
		case 0:
			z.emitChar('�')
			z.state = scriptDoubleEscapedState
		case eof:
			z.emitEOF()
		default:
			z.emitChar(c)
			z.state = scriptDoubleEscapedState
		}

	case scriptDoubleEscapedLessThanState:
		if c := z.consume(); c == '/' {
			z.buf.Reset()
			z.emitChar('/')
			z.state = scriptDoubleEscapeEndState
		} else {
			z.reconsume(scriptDoubleEscapedState)
		}

	case beforeAttrNameState:
		switch c := z.consume(); {
		case isSpace(c):
		case c == '/' || c == '>' || c == eof:
			z.reconsume(afterAttrNameState)
		case c == '=':
			z.startAttr()
			z.attrName.WriteRune(c)
			z.state = attrNameState
		default:
			z.startAttr()
			z.reconsume(attrNameState)
		}

	case attrNameState:
		switch c := z.consume(); {
		case isSpace(c) || c == '/' || c == '>' || c == eof:
			z.reconsume(afterAttrNameState)
		case c == '=':
			z.state = beforeAttrValueState
		case c == 0:
			z.attrName.WriteRune('�')
		default:
			// '"', '\'' and '<' are parse errors but still appended.
			z.attrName.WriteRune(toLower(c))
		}

	case afterAttrNameState:
		switch c := z.consume(); {
		case isSpace(c):
		case c == '/':
			z.state = selfClosingStartTagState
		case c == '=':
			z.state = beforeAttrValueState
		case c == '>':
			z.state = DataState
			z.emitCurrent()
		case c == eof:
			z.emitEOF()
		default:
			z.startAttr()
			z.reconsume(attrNameState)
		}

	case beforeAttrValueState:
		switch c := z.consume(); {
		case isSpace(c):
		case c == '"':
			z.state = attrValueDoubleState
		case c == '\'':
			z.state = attrValueSingleState
		case c == '>':
			z.state = DataState
			z.emitCurrent()
		default:
			z.reconsume(attrValueUnquotedState)
		}

	case attrValueDoubleState, attrValueSingleState:
		q := '"'
		if z.state == attrValueSingleState {
			q = '\''
		}
		for {
			c := z.consume()
			switch c {
			case q:
				z.state = afterAttrValueQuotedState
				return
			case '&':
				z.returnState = z.state
				z.state = charRefState
				return
			case 0:
				z.attrVal.WriteRune('�')
			case eof:
				z.emitEOF()
				return
			default:
				z.attrVal.WriteRune(c)
			}
		}

	case attrValueUnquotedState:
		switch c := z.consume(); {
		case isSpace(c):
			z.state = beforeAttrNameState
		case c == '&':
			z.returnState = attrValueUnquotedState
			z.state = charRefState
		case c == '>':
			z.state = DataState
			z.emitCurrent()
		case c == 0:
			z.attrVal.WriteRune('�')
		case c == eof:
			z.emitEOF()
		default:
			z.attrVal.WriteRune(c)
		}

	case afterAttrValueQuotedState:
		switch c := z.consume(); {
		case isSpace(c):
			z.state = beforeAttrNameState
		case c == '/':
			z.state = selfClosingStartTagState
		case c == '>':
			z.state = DataState
			z.emitCurrent()
		case c == eof:
			z.emitEOF()
		default:
			z.reconsume(beforeAttrNameState)
		}

	case selfClosingStartTagState:
		switch c := z.consume(); c {
		case '>':
			z.cur.SelfClosing = true
			z.state = DataState
			z.emitCurrent()
		case eof:
			z.emitEOF()
		default:
			z.reconsume(beforeAttrNameState)
		}

	case bogusCommentState:
		for {
			switch c := z.consume(); c {
			case '>':
				z.state = DataState
				z.emitCurrent()
				return
			case eof:
				z.emitCurrent()
				z.emitEOF()
				return
			case 0:
				z.dacc.WriteRune('�')
			default:
				z.dacc.WriteRune(c)
			}
		}

	case markupDeclarationOpenState:
		switch {
		case z.lookingAt("--", false):
			z.pos += 2
			z.setCur(Token{Type: CommentToken})
			z.state = commentStartState
		case z.lookingAt("DOCTYPE", true):
			z.pos += 7
			z.state = doctypeState
		case z.lookingAt("[CDATA[", false):
			z.pos += 7
			if z.allowCDATA != nil && z.allowCDATA() {
				z.state = CDATASectionState
			} else {
				z.setCur(Token{Type: CommentToken, Data: "[CDATA["})
				z.state = bogusCommentState
			}
		default:
			z.setCur(Token{Type: CommentToken})
			z.state = bogusCommentState
		}

	case commentStartState:
		switch c := z.consume(); c {
		case '-':
			z.state = commentStartDashState
		case '>':
			z.state = DataState
			z.emitCurrent()
		default:
			z.reconsume(commentState)
		}

	case commentStartDashState:
		switch c := z.consume(); c {
		case '-':
			z.state = commentEndState
		case '>':
			z.state = DataState
			z.emitCurrent()
		case eof:
			z.emitCurrent()
			z.emitEOF()
		default:
			z.addData("-")
			z.reconsume(commentState)
		}

	case commentState:
		for {
			switch c := z.consume(); c {
			case '<':
				z.dacc.WriteRune(c)
				z.state = commentLessThanState
				return
			case '-':
				z.state = commentEndDashState
				return
			case 0:
				z.dacc.WriteRune('�')
			case eof:
				z.emitCurrent()
				z.emitEOF()
				return
			default:
				z.dacc.WriteRune(c)
			}
		}

	case commentLessThanState:
		switch c := z.consume(); c {
		case '!':
			z.addData("!")
			z.state = commentLessThanBangState
		case '<':
			z.addData("<")
		default:
			z.reconsume(commentState)
		}

	case commentLessThanBangState:
		if c := z.consume(); c == '-' {
			z.state = commentLessThanBangDashState
		} else {
			z.reconsume(commentState)
		}

	case commentLessThanBangDashState:
		if c := z.consume(); c == '-' {
			z.state = commentLessThanBangDashDashState
		} else {
			z.reconsume(commentEndDashState)
		}

	case commentLessThanBangDashDashState:
		z.consume()
		z.reconsume(commentEndState)

	case commentEndDashState:
		switch c := z.consume(); c {
		case '-':
			z.state = commentEndState
		case eof:
			z.emitCurrent()
			z.emitEOF()
		default:
			z.addData("-")
			z.reconsume(commentState)
		}

	case commentEndState:
		switch c := z.consume(); c {
		case '>':
			z.state = DataState
			z.emitCurrent()
		case '!':
			z.state = commentEndBangState
		case '-':
			z.addData("-")
		case eof:
			z.emitCurrent()
			z.emitEOF()
		default:
			z.addData("--")
			z.reconsume(commentState)
		}

	case commentEndBangState:
		switch c := z.consume(); c {
		case '-':
			z.addData("--!")
			z.state = commentEndDashState
		case '>':
			z.state = DataState
			z.emitCurrent()
		case eof:
			z.emitCurrent()
			z.emitEOF()
		default:
			z.addData("--!")
			z.reconsume(commentState)
		}

	case doctypeState:
		switch c := z.consume(); {
		case isSpace(c):
			z.state = beforeDoctypeNameState
		case c == '>':
			z.reconsume(beforeDoctypeNameState)
		case c == eof:
			z.emit(Token{Type: DoctypeToken, ForceQuirks: true})
			z.emitEOF()
		default:
			z.reconsume(beforeDoctypeNameState)
		}

	case beforeDoctypeNameState:
		switch c := z.consume(); {
		case isSpace(c):
		case c == 0:
			z.setCur(Token{Type: DoctypeToken, HasName: true, Data: "�"})
			z.state = doctypeNameState
		case c == '>':
			z.emit(Token{Type: DoctypeToken, ForceQuirks: true})
			z.state = DataState
		case c == eof:
			z.emit(Token{Type: DoctypeToken, ForceQuirks: true})
			z.emitEOF()
		default:
			z.setCur(Token{Type: DoctypeToken, HasName: true, Data: string(toLower(c))})
			z.state = doctypeNameState
		}

	case doctypeNameState:
		switch c := z.consume(); {
		case isSpace(c):
			z.state = afterDoctypeNameState
		case c == '>':
			z.state = DataState
			z.emitCurrent()
		case c == 0:
			z.addData("�")
		case c == eof:
			z.cur.ForceQuirks = true
			z.emitCurrent()
			z.emitEOF()
		default:
			z.addData(string(toLower(c)))
		}

	case afterDoctypeNameState:
		switch c := z.consume(); {
		case isSpace(c):
		case c == '>':
			z.state = DataState
			z.emitCurrent()
		case c == eof:
			z.cur.ForceQuirks = true
			z.emitCurrent()
			z.emitEOF()
		default:
			z.pos -= z.lastW
			switch {
			case z.lookingAt("PUBLIC", true):
				z.pos += 6
				z.state = afterDoctypePublicKeywordState
			case z.lookingAt("SYSTEM", true):
				z.pos += 6
				z.state = afterDoctypeSystemKeywordState
			default:
				z.consume()
				z.cur.ForceQuirks = true
				z.reconsume(bogusDoctypeState)
			}
		}

	case afterDoctypePublicKeywordState, beforeDoctypePublicIDState,
		afterDoctypeSystemKeywordState, beforeDoctypeSystemIDState:
		system := z.state == afterDoctypeSystemKeywordState || z.state == beforeDoctypeSystemIDState
		after := z.state == afterDoctypePublicKeywordState || z.state == afterDoctypeSystemKeywordState
		c := z.consume()
		switch {
		case isSpace(c):
			if after {
				if system {
					z.state = beforeDoctypeSystemIDState
				} else {
					z.state = beforeDoctypePublicIDState
				}
			}
		case c == '"' || c == '\'':
			if system {
				z.cur.HasSystemID, z.cur.SystemID = true, ""
				z.state = doctypeSystemIDDoubleState
				if c == '\'' {
					z.state = doctypeSystemIDSingleState
				}
			} else {
				z.cur.HasPublicID, z.cur.PublicID = true, ""
				z.state = doctypePublicIDDoubleState
				if c == '\'' {
					z.state = doctypePublicIDSingleState
				}
			}
		case c == '>':
			z.cur.ForceQuirks = true
			z.state = DataState
			z.emitCurrent()
		case c == eof:
			z.cur.ForceQuirks = true
			z.emitCurrent()
			z.emitEOF()
		default:
			z.cur.ForceQuirks = true
			z.reconsume(bogusDoctypeState)
		}

	case doctypePublicIDDoubleState, doctypePublicIDSingleState,
		doctypeSystemIDDoubleState, doctypeSystemIDSingleState:
		system := z.state == doctypeSystemIDDoubleState || z.state == doctypeSystemIDSingleState
		q := '"'
		if z.state == doctypePublicIDSingleState || z.state == doctypeSystemIDSingleState {
			q = '\''
		}
		add := func(s string) {
			if system {
				z.addSystemID(s)
			} else {
				z.addPublicID(s)
			}
		}
		switch c := z.consume(); c {
		case q:
			if system {
				z.state = afterDoctypeSystemIDState
			} else {
				z.state = afterDoctypePublicIDState
			}
		case 0:
			add("�")
		case '>':
			z.cur.ForceQuirks = true
			z.state = DataState
			z.emitCurrent()
		case eof:
			z.cur.ForceQuirks = true
			z.emitCurrent()
			z.emitEOF()
		default:
			add(string(c))
		}

	case afterDoctypePublicIDState, betweenDoctypeIDsState:
		c := z.consume()
		switch {
		case isSpace(c):
			if z.state == afterDoctypePublicIDState {
				z.state = betweenDoctypeIDsState
			}
		case c == '>':
			z.state = DataState
			z.emitCurrent()
		case c == '"' || c == '\'':
			z.cur.HasSystemID, z.cur.SystemID = true, ""
			z.state = doctypeSystemIDDoubleState
			if c == '\'' {
				z.state = doctypeSystemIDSingleState
			}
		case c == eof:
			z.cur.ForceQuirks = true
			z.emitCurrent()
			z.emitEOF()
		default:
			z.cur.ForceQuirks = true
			z.reconsume(bogusDoctypeState)
		}

	case afterDoctypeSystemIDState:
		switch c := z.consume(); {
		case isSpace(c):
		case c == '>':
			z.state = DataState
			z.emitCurrent()
		case c == eof:
			z.cur.ForceQuirks = true
			z.emitCurrent()
			z.emitEOF()
		default:
			// Does not set force-quirks.
			z.reconsume(bogusDoctypeState)
		}

	case bogusDoctypeState:
		switch c := z.consume(); c {
		case '>':
			z.state = DataState
			z.emitCurrent()
		case eof:
			z.emitCurrent()
			z.emitEOF()
		}

	case CDATASectionState:
		i := strings.Index(z.src[z.pos:], "]]>")
		if i < 0 {
			z.emitString(z.src[z.pos:])
			z.pos = len(z.src)
			z.emitEOF()
			return
		}
		z.emitString(z.src[z.pos : z.pos+i])
		z.pos += i + 3
		z.state = DataState

	case piOpenState:
		switch c := z.consume(); {
		case isAlpha(c) || c == '_':
			z.reconsume(piTargetState)
		case c == eof:
			z.emitEOF()
		default:
			z.piToComment()
			z.reconsume(bogusCommentState)
		}

	case piTargetState:
		switch c := z.consume(); {
		case isSpace(c) || c == '?' || c == '>':
			target := z.buf.String()
			if strings.EqualFold(target, "xml") || strings.EqualFold(target, "xml-stylesheet") {
				z.piToComment()
				z.reconsume(bogusCommentState)
			} else {
				z.setCur(Token{Type: ProcessingInstructionToken, Data: target})
				z.reconsume(afterPITargetState)
			}
		case isAlnum(c) || c == '-' || c == '_':
			z.buf.WriteRune(c)
		case c == eof:
			z.emitEOF()
		default:
			z.piToComment()
			z.reconsume(bogusCommentState)
		}

	case afterPITargetState:
		if c := z.consume(); !isSpace(c) {
			z.reconsume(piDataState)
		}

	case piDataState:
		switch c := z.consume(); c {
		case '?':
			z.state = piQuestionableState
		case '>':
			z.state = DataState
			z.emitCurrent()
		case eof:
			z.emitEOF()
		default:
			z.addValue(string(c))
		}

	case piQuestionableState:
		switch c := z.consume(); c {
		case '>':
			z.state = DataState
			z.emitCurrent()
		case eof:
			z.emitEOF()
		default:
			z.addValue("?")
			z.reconsume(piDataState)
		}

	case charRefState:
		z.buf.Reset()
		z.buf.WriteByte('&')
		switch c := z.consume(); {
		case isAlnum(c):
			z.reconsume(namedCharRefState)
		case c == '#':
			z.buf.WriteByte('#')
			z.state = numericCharRefState
		default:
			z.flushCharRef()
			z.reconsume(z.returnState)
		}

	case namedCharRefState:
		z.namedCharRef()

	case ambiguousAmpersandState:
		switch c := z.consume(); {
		case isAlnum(c):
			if z.charRefInAttr() {
				z.attrVal.WriteRune(c)
			} else {
				z.emitChar(c)
			}
		default:
			z.reconsume(z.returnState)
		}

	case numericCharRefState:
		z.charCode = 0
		switch c := z.consume(); c {
		case 'x', 'X':
			z.buf.WriteRune(c)
			z.state = hexCharRefStartState
		default:
			z.reconsume(decCharRefStartState)
		}

	case hexCharRefStartState:
		if c := z.consume(); isHex(c) {
			z.reconsume(hexCharRefState)
		} else {
			z.flushCharRef()
			z.reconsume(z.returnState)
		}

	case decCharRefStartState:
		if c := z.consume(); isDigit(c) {
			z.reconsume(decCharRefState)
		} else {
			z.flushCharRef()
			z.reconsume(z.returnState)
		}

	case hexCharRefState, decCharRefState:
		hex := z.state == hexCharRefState
		c := z.consume()
		switch {
		case isDigit(c):
			z.addDigit(c-'0', hex)
		case hex && c >= 'a' && c <= 'f':
			z.addDigit(c-'a'+10, hex)
		case hex && c >= 'A' && c <= 'F':
			z.addDigit(c-'A'+10, hex)
		case c == ';':
			z.state = numericCharRefEndState
		default:
			z.reconsume(numericCharRefEndState)
		}

	case numericCharRefEndState:
		z.buf.Reset()
		z.buf.WriteRune(numericRef(z.charCode))
		z.flushCharRef()
		z.state = z.returnState
	}
}

// piToComment is "convert the temporary buffer to a comment".
func (z *Tokenizer) piToComment() {
	z.setCur(Token{Type: CommentToken, Data: "?" + z.buf.String()})
}

func (z *Tokenizer) addDigit(d rune, hex bool) {
	base := 10
	if hex {
		base = 16
	}
	if z.charCode <= 0x10FFFF {
		z.charCode = z.charCode*base + int(d)
	}
}

var c1Replacements = [32]rune{
	0x20AC, 0x81, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x8D, 0x017D, 0x8F,
	0x90, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x9D, 0x017E, 0x0178,
}

func numericRef(n int) rune {
	switch {
	case n == 0, n > 0x10FFFF, n >= 0xD800 && n <= 0xDFFF:
		return '�'
	case n >= 0x80 && n <= 0x9F:
		return c1Replacements[n-0x80]
	}
	return rune(n)
}

func (z *Tokenizer) charRefInAttr() bool {
	switch z.returnState {
	case attrValueDoubleState, attrValueSingleState, attrValueUnquotedState:
		return true
	}
	return false
}

// flushCharRef writes the temporary buffer to the attribute value or the
// text, as "flush code points consumed as a character reference".
func (z *Tokenizer) flushCharRef() {
	if z.charRefInAttr() {
		z.attrVal.WriteString(z.buf.String())
	} else {
		z.emitString(z.buf.String())
	}
	z.buf.Reset()
}

func (z *Tokenizer) namedCharRef() {
	// Gather the longest run that could be a name, then find the longest
	// name in the table that is a prefix of it.
	end := z.pos
	for end < len(z.src) && end-z.pos < maxEntityLen && isAlnum(rune(z.src[end])) {
		end++
	}
	if end < len(z.src) && z.src[end] == ';' && end-z.pos < maxEntityLen {
		end++
	}
	cand := z.src[z.pos:end]
	match := ""
	for l := len(cand); l > 0; l-- {
		if _, ok := entities[cand[:l]]; ok {
			match = cand[:l]
			break
		}
	}
	if match == "" {
		z.flushCharRef() // just "&"
		z.state = ambiguousAmpersandState
		return
	}
	z.pos += len(match)
	if match[len(match)-1] != ';' && z.charRefInAttr() && z.pos < len(z.src) {
		if n := rune(z.src[z.pos]); n == '=' || isAlnum(n) {
			z.buf.WriteString(match)
			z.flushCharRef()
			z.state = z.returnState
			return
		}
	}
	z.buf.Reset()
	z.buf.WriteString(entities[match])
	z.flushCharRef()
	z.state = z.returnState
}
