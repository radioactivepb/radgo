// Package ini reads and writes INI files.
//
// INI has no standard; this package follows the conventions that most
// readers share and lets Options choose where they differ. By default a
// file is a list of "[section]" headers and "key = value" or "key: value"
// lines, whole-line comments start with ";" or "#", surrounding blanks are
// trimmed, keys before the first header belong to an unnamed global
// section, lines end at "\n" or "\r\n", a key may repeat (all values are kept), a key with no delimiter
// is allowed (Key.HasValue is false), and lines indented deeper than their
// key continue its value after a newline, as in Python's configparser.
//
// Parse returns the ordered tree; Unmarshal and Marshal map files to Go
// structs and maps. The default dialect agrees with configparser on a
// corpus of mutated files (see TestDiffConfigparser).
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package ini

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Options selects the INI dialect. The zero value is the default described
// in the package comment.
type Options struct {
	// Comments lists the characters that start a comment line; default ";#".
	Comments string
	// Delimiters lists the characters that separate a key from its value;
	// the first one on a line counts. Default "=:".
	Delimiters string
	// InlineComments ends a value at a comment character that follows
	// whitespace ("key = value ; note").
	InlineComments bool
	// NoContinuation turns off continuation lines: an indented line is a
	// new key.
	NoContinuation bool
	// NoGlobal makes keys before the first section header an error.
	NoGlobal bool
	// NoBareKeys makes a line without a delimiter an error.
	NoBareKeys bool
	// Strict makes a repeated section or a repeated key an error.
	Strict bool
	// Quotes unquotes values written in double quotes (with the escapes
	// \\ \" \n \r \t \0) or single quotes (verbatim), and lets Marshal
	// quote values that would not survive otherwise. Quoted values may
	// keep leading and trailing blanks and, with double quotes, newlines.
	Quotes bool
	// CaseInsensitive folds section and key names to lower case.
	CaseInsensitive bool
}

func (o Options) comments() string {
	if o.Comments == "" {
		return ";#"
	}
	return o.Comments
}

func (o Options) delimiters() string {
	if o.Delimiters == "" {
		return "=:"
	}
	return o.Delimiters
}

// File is a parsed INI file.
type File struct {
	// Sections in order of first appearance. The first is the global
	// section (Name ""), which is present even when empty.
	Sections []*Section
}

// Section is a "[name]" block and its keys in file order.
type Section struct {
	Name string
	Line int // line of the header, 0 for the global section
	Keys []*Key
}

// Key is one "name = value" line.
type Key struct {
	Name     string
	Value    string
	HasValue bool // false for a bare key without a delimiter
	Line     int
}

// Section returns the first section with the given name ("" is the global
// section), or nil.
func (f *File) Section(name string) *Section {
	for _, s := range f.Sections {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// Get returns the value of the last key with the given name.
func (s *Section) Get(name string) (string, bool) {
	for i := len(s.Keys) - 1; i >= 0; i-- {
		if s.Keys[i].Name == name {
			return s.Keys[i].Value, true
		}
	}
	return "", false
}

// All returns the values of every key with the given name, in order.
func (s *Section) All(name string) []string {
	var v []string
	for _, k := range s.Keys {
		if k.Name == name {
			v = append(v, k.Value)
		}
	}
	return v
}

// ParseError reports a malformed line.
type ParseError struct {
	Line int // 1-based
	Msg  string
}

// Error returns the error message.
func (e *ParseError) Error() string { return fmt.Sprintf("ini: line %d: %s", e.Line, e.Msg) }

// maxKeys bounds the number of keys in one section.
const maxKeys = 1 << 24

// Parse parses an INI file.
func Parse(data []byte, o Options) (*File, error) {
	data = trimBOM(data)
	if !utf8.Valid(data) {
		i := 0
		for i < len(data) {
			r, n := utf8.DecodeRune(data[i:])
			if r == utf8.RuneError && n == 1 {
				break
			}
			i += n
		}
		return nil, &ParseError{Line: 1 + strings.Count(string(data[:i]), "\n"), Msg: "invalid UTF-8"}
	}
	p := &iniParser{o: o, comments: o.comments(), delims: o.delimiters()}
	global := &Section{}
	p.f = &File{Sections: []*Section{global}}
	p.cur = global
	text := string(data)
	lineNo := 0
	for len(text) > 0 {
		var line string
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			line, text = text[:i], text[i+1:]
		} else {
			line, text = text, ""
		}
		line = strings.TrimSuffix(line, "\r")
		lineNo++
		if err := p.line(line, lineNo); err != nil {
			return nil, err
		}
	}
	p.flush()
	return p.f, nil
}

func trimBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xef && b[1] == 0xbb && b[2] == 0xbf {
		return b[3:]
	}
	return b
}

type iniParser struct {
	o        Options
	f        *File
	cur      *Section
	comments string
	delims   string

	key       *Key     // the key whose value is being read
	lines     []string // its value lines
	indent    int      // indentation of the key line
	sections  map[string]*Section
	keyNames  map[*Section]map[string]bool
	quoteOpen bool // inside a multi-line double-quoted value
	quoteEsc  bool // the last character scanned was an unescaped backslash
}

func (p *iniParser) fold(s string) string {
	if p.o.CaseInsensitive {
		return strings.ToLower(s)
	}
	return s
}

// flush finishes the value of the current key.
func (p *iniParser) flush() {
	if p.key == nil {
		return
	}
	if p.key.HasValue {
		v := strings.TrimRight(strings.Join(p.lines, "\n"), blanks+"\n")
		if p.o.Quotes {
			v = unquoteValue(v)
		}
		p.key.Value = v
	}
	p.key, p.lines = nil, nil
}

// blanks are the characters trimmed around names, values and lines: the
// ASCII whitespace other than the line feed (Python's str.strip also
// trims Unicode spaces, which this package leaves alone).
const blanks = " \t\r\f\v"

func isBlank(c byte) bool { return strings.IndexByte(blanks, c) >= 0 }

// stripComment returns the line without its comment and whether the line
// is a whole-line comment.
func (p *iniParser) stripComment(line string) (string, bool) {
	t := strings.TrimLeft(line, blanks)
	if t != "" && strings.IndexByte(p.comments, t[0]) >= 0 {
		return "", true
	}
	if !p.o.InlineComments {
		return line, false
	}
	// A quote opens a value when only blanks lie between the line's
	// first delimiter and it. Find that span once: a
	// test per quote made a line of quotes quadratic (#252).
	delim, valStart := -1, -1
	if p.o.Quotes {
		if delim = strings.IndexAny(line, p.delims); delim >= 0 {
			valStart = len(line) - len(strings.TrimLeft(line[delim+1:], blanks))
		}
	}
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if p.o.Quotes {
			if quote != 0 {
				if c == '\\' && quote == '"' {
					i++
				} else if c == quote {
					quote = 0
				}
				continue
			}
			if (c == '"' || c == '\'') && delim >= 0 && delim < i && i <= valStart {
				quote = c
				continue
			}
		}
		if strings.IndexByte(p.comments, c) >= 0 && (i == 0 || isBlank(line[i-1])) {
			return line[:i], false
		}
	}
	return line, false
}

func (p *iniParser) line(line string, no int) error {
	if p.quoteOpen {
		// Inside a multi-line quoted value everything belongs to it.
		p.lines = append(p.lines, line)
		p.quoteOpen = !p.scanQuote(line, 0)
		return nil
	}
	body, whole := p.stripComment(line)
	value := strings.Trim(body, blanks)
	if value == "" {
		// An empty line may sit inside a multi-line value and is kept;
		// comment lines are skipped without ending it.
		if !whole && p.key != nil && p.key.HasValue && !p.o.NoContinuation {
			p.lines = append(p.lines, "")
		}
		return nil
	}
	cur := len(body) - len(strings.TrimLeft(body, blanks))
	if p.key != nil && !p.o.NoContinuation && cur > p.indent {
		if !p.key.HasValue {
			return &ParseError{no, "continuation line after a key without a value"}
		}
		p.lines = append(p.lines, value)
		return nil
	}
	p.flush()
	p.indent = cur
	// "[]" has no name, so (as in configparser) it is an ordinary key.
	if value[0] == '[' && value != "[]" {
		if value[len(value)-1] != ']' || len(value) < 3 {
			return &ParseError{no, "malformed section header"}
		}
		name := p.fold(value[1 : len(value)-1])
		if p.o.Strict {
			if p.sections[name] != nil {
				return &ParseError{no, fmt.Sprintf("section %q is defined more than once", name)}
			}
		}
		if s := p.sections[name]; s != nil {
			p.cur = s
		} else {
			p.cur = &Section{Name: name, Line: no}
			p.f.Sections = append(p.f.Sections, p.cur)
			if p.sections == nil {
				p.sections = map[string]*Section{}
			}
			p.sections[name] = p.cur
		}
		return nil
	}
	if p.cur.Name == "" && p.cur.Line == 0 && p.o.NoGlobal {
		return &ParseError{no, "key outside any section"}
	}
	var name, val string
	has := false
	if i := strings.IndexAny(value, p.delims); i >= 0 {
		name, val, has = strings.TrimRight(value[:i], blanks), strings.TrimLeft(value[i+1:], blanks), true
	} else {
		if p.o.NoBareKeys {
			return &ParseError{no, "expected a delimiter"}
		}
		name = strings.TrimRight(value, blanks)
	}
	if name == "" {
		return &ParseError{no, "empty key name"}
	}
	name = p.fold(name)
	if p.o.Strict {
		if p.keyNames[p.cur][name] {
			return &ParseError{no, fmt.Sprintf("key %q is defined more than once", name)}
		}
		if p.keyNames == nil {
			p.keyNames = map[*Section]map[string]bool{}
		}
		if p.keyNames[p.cur] == nil {
			p.keyNames[p.cur] = map[string]bool{}
		}
		p.keyNames[p.cur][name] = true
	}
	if len(p.cur.Keys) >= maxKeys {
		return &ParseError{no, "too many keys"}
	}
	k := &Key{Name: name, HasValue: has, Line: no}
	p.cur.Keys = append(p.cur.Keys, k)
	p.key, p.lines = k, []string{val}
	if p.o.Quotes && has && strings.HasPrefix(val, `"`) {
		p.quoteEsc = false
		p.quoteOpen = !p.scanQuote(val, 1)
	}
	return nil
}

// scanQuote scans line from byte start for the closing double quote of a
// quoted value, carrying a backslash across the line break. It reports
// whether the quote closed.
func (p *iniParser) scanQuote(line string, start int) bool {
	for i := start; i < len(line); i++ {
		switch {
		case p.quoteEsc:
			p.quoteEsc = false
		case line[i] == '\\':
			p.quoteEsc = true
		case line[i] == '"':
			return true
		}
	}
	p.quoteEsc = false // the line break consumes a pending backslash
	return false
}

// unquoteValue removes the quotes of a value written entirely in "..." or
// '...'. Anything else is returned as is.
func unquoteValue(v string) string {
	if len(v) < 2 {
		return v
	}
	switch v[0] {
	case '\'':
		if v[len(v)-1] == '\'' {
			return v[1 : len(v)-1]
		}
	case '"':
		var b strings.Builder
		for i := 1; i < len(v); i++ {
			c := v[i]
			switch {
			case c == '"':
				if i == len(v)-1 {
					return b.String()
				}
				return v // text after the closing quote: not a quoted value
			case c == '\\' && i+1 < len(v):
				i++
				switch v[i] {
				case 'n':
					b.WriteByte('\n')
				case 'r':
					b.WriteByte('\r')
				case 't':
					b.WriteByte('\t')
				case '0':
					b.WriteByte(0)
				case '\\', '"', '\'':
					b.WriteByte(v[i])
				default:
					b.WriteByte('\\')
					b.WriteByte(v[i])
				}
			default:
				b.WriteByte(c)
			}
		}
	}
	return v
}
