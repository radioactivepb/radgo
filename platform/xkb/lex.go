package xkb

import (
	"fmt"
	"strings"
)

type tokKind uint8

const (
	tEOF tokKind = iota
	tIdent
	tString
	tKeyName
	tNumber
	tPunct
)

type token struct {
	kind tokKind
	text string // identifier, string contents, key name, number, or punctuation
	line int
}

func (t token) String() string {
	switch t.kind {
	case tEOF:
		return "end of keymap"
	case tString:
		return fmt.Sprintf("%q", t.text)
	case tKeyName:
		return "<" + t.text + ">"
	}
	return t.text
}

// lex splits keymap text into tokens. Comments start with // or #.
func lex(src string) ([]token, error) {
	var toks []token
	line := 1
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '#' || (c == '/' && i+1 < len(src) && src[i+1] == '/'):
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return nil, fmt.Errorf("xkb: line %d: unterminated comment", line)
			}
			line += strings.Count(src[i:i+2+end], "\n")
			i += end + 4
		case c == '"':
			j := i + 1
			var b strings.Builder
			for ; j < len(src) && src[j] != '"'; j++ {
				if src[j] == '\\' && j+1 < len(src) {
					j++
					switch src[j] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					default:
						b.WriteByte(src[j])
					}
					continue
				}
				if src[j] == '\n' {
					line++
				}
				b.WriteByte(src[j])
			}
			if j >= len(src) {
				return nil, fmt.Errorf("xkb: line %d: unterminated string", line)
			}
			toks = append(toks, token{tString, b.String(), line})
			i = j + 1
		case c == '<':
			j := strings.IndexByte(src[i:], '>')
			if j < 0 || strings.ContainsAny(src[i+1:i+j], " \t\n") {
				return nil, fmt.Errorf("xkb: line %d: bad key name", line)
			}
			toks = append(toks, token{tKeyName, src[i+1 : i+j], line})
			i += j + 1
		case isDigit(c):
			j := i
			for j < len(src) && (isIdentChar(src[j]) || src[j] == '.') {
				j++
			}
			toks = append(toks, token{tNumber, src[i:j], line})
			i = j
		case isIdentStart(c):
			j := i
			for j < len(src) && isIdentChar(src[j]) {
				j++
			}
			toks = append(toks, token{tIdent, src[i:j], line})
			i = j
		case strings.IndexByte("{}[]();,=+-!~.*", c) >= 0:
			toks = append(toks, token{tPunct, string(c), line})
			i++
		default:
			return nil, fmt.Errorf("xkb: line %d: unexpected character %q", line, c)
		}
	}
	toks = append(toks, token{tEOF, "", line})
	return toks, nil
}

func isDigit(c byte) bool      { return c >= '0' && c <= '9' }
func isIdentStart(c byte) bool { return c == '_' || (c|0x20 >= 'a' && c|0x20 <= 'z') }
func isIdentChar(c byte) bool  { return isIdentStart(c) || isDigit(c) }
