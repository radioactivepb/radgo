package pagemeta

// headScanner finds where the body starts in a page that arrives piece
// by piece: the first <body start tag as an HTML tokenizer sees it, so
// "<body" in a comment, an attribute value, a script, a style sheet or
// the title does not count, nor does a tag inside a <template>, which
// the parser ignores. It looks at every byte once. (A <script>
// that writes another <script> inside an HTML comment may end its raw
// text early here.)
type headScanner struct {
	state scanState
	pos   int    // the next byte to look at
	tag   int    // the offset of the current tag's "<"
	name  []byte // the current tag name, lowercased
	end   bool   // the current tag is an end tag
	raw   string // the element whose raw text we are in, or ""
	quote byte   // the quote of the current attribute value
	dash  int    // the "-" run that may end a comment
	// templates is how many <template> elements are open.
	templates int
}

type scanState uint8

const (
	scanData     scanState = iota
	scanOpen               // after "<"
	scanBang               // after "<!"
	scanBangDash           // after "<!-"
	scanComment
	scanCommentBang // after "--!"
	scanBogus       // a doctype or bogus comment, up to ">"
	scanEndOpen     // after "</"
	scanName
	scanBeforeAttr
	scanAttrName
	scanAfterAttrName
	scanBeforeValue
	scanQuoted
	scanUnquoted
	scanRaw
	scanRawOpen // after "<" in raw text
	scanRawName // after "</" in raw text
)

// rawTextElements hold text, not markup, up to their end tag
// (noscript because web/html parses with scripting enabled).
var rawTextElements = map[string]bool{
	"iframe": true, "noembed": true, "noframes": true, "noscript": true,
	"plaintext": true, "script": true, "style": true, "textarea": true,
	"title": true, "xmp": true,
}

// bodyStart returns the offset of the page's <body start tag in b, or
// -1 when b has none yet. Each call takes the whole page read so far.
func (s *headScanner) bodyStart(b []byte) int {
	for ; s.pos < len(b); s.pos++ {
		c := b[s.pos]
		space := c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
		lower := c
		if c >= 'A' && c <= 'Z' {
			lower = c + 'a' - 'A'
		}
		letter := lower >= 'a' && lower <= 'z'
		switch s.state {
		case scanData:
			if c == '<' {
				s.tag, s.state = s.pos, scanOpen
			}
		case scanOpen:
			switch {
			case c == '!':
				s.state = scanBang
			case c == '/':
				s.state = scanEndOpen
			case c == '?':
				s.state = scanBogus
			case letter:
				s.name, s.end, s.state = append(s.name[:0], lower), false, scanName
			default:
				s.reconsume(scanData)
			}
		case scanBang:
			if c == '-' {
				s.state = scanBangDash
			} else {
				s.reconsume(scanBogus)
			}
		case scanBangDash:
			if c == '-' {
				// The two dashes of "<!--" count, so that "<!-->" ends
				// the comment it starts.
				s.dash, s.state = 2, scanComment
			} else {
				s.reconsume(scanBogus)
			}
		case scanComment, scanCommentBang:
			switch {
			case c == '>' && (s.dash >= 2 || s.state == scanCommentBang):
				s.state = scanData
			case c == '-':
				if s.state == scanCommentBang {
					s.dash, s.state = 0, scanComment
				}
				s.dash++
			case c == '!' && s.dash >= 2 && s.state == scanComment:
				s.dash, s.state = 0, scanCommentBang
			default:
				s.dash, s.state = 0, scanComment
			}
		case scanBogus:
			if c == '>' {
				s.state = scanData
			}
		case scanEndOpen:
			switch {
			case letter:
				s.name, s.end, s.state = append(s.name[:0], lower), true, scanName
			case c == '>':
				s.state = scanData
			default:
				s.reconsume(scanBogus)
			}
		case scanName:
			if !space && c != '/' && c != '>' {
				if len(s.name) < 16 { // longer than any name looked for
					s.name = append(s.name, lower)
				}
				continue
			}
			switch string(s.name) {
			case "body":
				if !s.end && s.templates == 0 {
					return s.tag
				}
			case "template":
				if !s.end {
					s.templates++
				} else if s.templates > 0 {
					s.templates--
				}
			}
			if c == '>' {
				s.closeTag()
			} else {
				s.state = scanBeforeAttr
			}
		case scanBeforeAttr:
			switch {
			case c == '>':
				s.closeTag()
			case !space && c != '/':
				s.state = scanAttrName
			}
		case scanAttrName, scanAfterAttrName:
			switch {
			case c == '>':
				s.closeTag()
			case c == '=':
				s.state = scanBeforeValue
			case c == '/':
				s.state = scanBeforeAttr
			case space:
				s.state = scanAfterAttrName
			default:
				s.state = scanAttrName
			}
		case scanBeforeValue:
			switch {
			case c == '"' || c == '\'':
				s.quote, s.state = c, scanQuoted
			case c == '>':
				s.closeTag()
			case !space:
				s.state = scanUnquoted
			}
		case scanQuoted:
			if c == s.quote {
				s.state = scanBeforeAttr
			}
		case scanUnquoted:
			switch {
			case c == '>':
				s.closeTag()
			case space:
				s.state = scanBeforeAttr
			}
		case scanRaw:
			if c == '<' && s.raw != "plaintext" {
				s.state = scanRawOpen
			}
		case scanRawOpen:
			if c == '/' {
				s.name, s.state = s.name[:0], scanRawName
			} else {
				s.reconsume(scanRaw)
			}
		case scanRawName:
			switch {
			case letter && len(s.name) < len(s.raw):
				s.name = append(s.name, lower)
			case string(s.name) == s.raw && (space || c == '/' || c == '>'):
				s.raw, s.end = "", true
				if c == '>' {
					s.closeTag()
				} else {
					s.state = scanBeforeAttr
				}
			default:
				s.reconsume(scanRaw)
			}
		}
	}
	return -1
}

// reconsume makes the current byte be looked at again in state st.
func (s *headScanner) reconsume(st scanState) {
	s.state = st
	s.pos--
}

// closeTag ends the current tag at its ">".
func (s *headScanner) closeTag() {
	s.state = scanData
	if !s.end && rawTextElements[string(s.name)] {
		s.raw, s.state = string(s.name), scanRaw
	}
}
