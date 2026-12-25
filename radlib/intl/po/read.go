package po

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// readAll reads r up to max bytes, failing with ErrTooLarge past that.
func readAll(r io.Reader, max int64) ([]byte, error) {
	if max > math.MaxInt64-1 {
		max = math.MaxInt64 - 1
	}
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("po: input longer than %d bytes: %w", max, ErrTooLarge)
	}
	return data, nil
}

// ReadPO reads a PO file. It must be UTF-8 (a header naming another
// charset is an error wrapping ErrUnsupported); a byte order mark and
// CRLF line ends are accepted. As in GNU gettext, a string may be given
// in several pieces, on one line or on several, and may start on the line
// after its keyword. Each keyword must start a line, and the "domain"
// directive is not read. Duplicate entries are kept (WriteMO refuses
// them), and nothing is checked against format flags, as msgfmt -c would.
// Errors are a *SyntaxError, or wrap ErrTooLarge or ErrUnsupported, or
// come from r.
func ReadPO(r io.Reader, o *Options) (*File, error) {
	max, items := o.limits()
	data, err := readAll(r, max)
	if err != nil {
		return nil, err
	}
	p := &poParser{f: &File{}, items: items}
	if err := p.parse(data); err != nil {
		return nil, err
	}
	if err := p.f.checkCharset(); err != nil {
		return nil, err
	}
	return p.f, nil
}

type poParser struct {
	f     *File
	items int
	line  int

	cur      Entry
	seenID   bool // a msgctxt or msgid has been read for cur
	seenStr  bool // a msgstr has been read for cur
	plural   bool // a msgid_plural has been read for cur (it may be "")
	tgt      target
	want     bool            // the last keyword still has no string
	buf      strings.Builder // the target's text since the last flush
	obsolete bool            // the keyword lines of cur were "#~"
}

// target is the string a continuation line appends to.
type target uint8

const (
	tNone target = iota
	tContext
	tID
	tIDPlural
	tStr // the last element of cur.Str
	tPrevContext
	tPrevID
	tPrevIDPlural
)

func (p *poParser) ptr() *string {
	e := &p.cur
	switch p.tgt {
	case tContext:
		return &e.Context
	case tID:
		return &e.ID
	case tIDPlural:
		return &e.IDPlural
	case tStr:
		return &e.Str[len(e.Str)-1]
	case tPrevContext:
		return &e.PrevContext
	case tPrevID:
		return &e.PrevID
	case tPrevIDPlural:
		return &e.PrevIDPlural
	}
	return nil
}

func (p *poParser) inPrev() bool { return p.tgt >= tPrevContext }

func (p *poParser) fail(format string, a ...any) error {
	return &SyntaxError{Line: p.line, Msg: fmt.Sprintf(format, a...)}
}

func (p *poParser) item() error {
	p.items--
	if p.items < 0 {
		return fmt.Errorf("po: line %d: more items than the limit: %w", p.line, ErrTooLarge)
	}
	return nil
}

func (p *poParser) parse(data []byte) error {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	for len(data) > 0 {
		p.line++
		var line []byte
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			line, data = data, nil
		}
		if !utf8.Valid(line) {
			return p.fail("invalid UTF-8")
		}
		// A comment keeps its trailing spaces, as msgcat keeps them.
		s := strings.TrimLeftFunc(string(line), unicode.IsSpace)
		if strings.HasPrefix(s, "#") && !strings.HasPrefix(s, "#~") && !strings.HasPrefix(s, "#|") {
			s = strings.TrimRight(s, "\r")
		} else {
			s = strings.TrimRightFunc(s, unicode.IsSpace)
		}
		if err := p.parseLine(s); err != nil {
			return err
		}
	}
	return p.finish()
}

// flush moves the text read for the target into it. Continuation lines
// go to buf, so a string of many lines is not copied once per line.
func (p *poParser) flush() {
	if p.tgt != tNone && p.buf.Len() > 0 {
		*p.ptr() += p.buf.String()
	}
	p.buf.Reset()
}

func (p *poParser) parseLine(s string) error {
	rest := s
	if strings.HasPrefix(rest, "#~") {
		rest = strings.TrimSpace(rest[2:])
		rest = strings.TrimSpace(strings.TrimPrefix(rest, "|"))
	} else if strings.HasPrefix(rest, "#|") {
		rest = strings.TrimSpace(rest[2:])
	}
	if !strings.HasPrefix(rest, "\"") {
		p.flush()
	}
	switch {
	case s == "":
		return nil // the next msgid or comment ends the entry
	case strings.HasPrefix(s, "#~"):
		s = strings.TrimSpace(s[2:])
		if strings.HasPrefix(s, "|") {
			return p.previous(strings.TrimSpace(s[1:]))
		}
		if s == "" {
			return nil
		}
		kw, _ := splitKeyword(s)
		if p.seenStr && (kw == "msgid" || kw == "msgctxt") {
			if err := p.finish(); err != nil {
				return err
			}
		}
		if p.seenID && !p.obsolete {
			return p.fail("obsolete line inside an entry")
		}
		p.obsolete = true
		return p.keyword(s)
	case strings.HasPrefix(s, "#|"):
		return p.previous(strings.TrimSpace(s[2:]))
	case strings.HasPrefix(s, "#"):
		if p.seenID {
			if err := p.finish(); err != nil {
				return err
			}
		}
		p.tgt = tNone
		return p.comment(s)
	}
	if p.obsolete && p.seenID {
		if !p.seenStr || strings.HasPrefix(s, "\"") {
			return p.fail("entry mixes obsolete and current lines")
		}
		if err := p.finish(); err != nil {
			return err
		}
	}
	return p.keyword(s)
}

func (p *poParser) comment(s string) error {
	e := &p.cur
	kind := byte(' ')
	if len(s) > 1 {
		kind = s[1]
	}
	switch kind {
	case '.':
		if err := p.item(); err != nil {
			return err
		}
		e.ExtractedComments = append(e.ExtractedComments, trimOne(s[2:]))
	case ':':
		for _, ref := range strings.Fields(s[2:]) {
			if err := p.item(); err != nil {
				return err
			}
			e.References = append(e.References, ref)
		}
	case ',':
		for _, fl := range strings.Split(s[2:], ",") {
			if fl = strings.TrimSpace(fl); fl != "" {
				if err := p.item(); err != nil {
					return err
				}
				e.Flags = append(e.Flags, fl)
			}
		}
	default:
		if err := p.item(); err != nil {
			return err
		}
		e.Comments = append(e.Comments, trimOne(s[1:]))
	}
	return nil
}

// trimOne removes one leading space.
func trimOne(s string) string { return strings.TrimPrefix(s, " ") }

// previous reads a "#|" line: msgctxt, msgid, msgid_plural or a
// continuation string.
func (p *poParser) previous(s string) error {
	if p.seenID {
		if err := p.finish(); err != nil {
			return err
		}
	}
	if strings.HasPrefix(s, "\"") {
		if !p.inPrev() {
			return p.fail("string continues nothing")
		}
		return p.appendString(s)
	}
	if p.want {
		return p.fail("missing string")
	}
	kw, rest := splitKeyword(s)
	switch kw {
	case "msgctxt":
		p.tgt = tPrevContext
	case "msgid":
		p.tgt = tPrevID
	case "msgid_plural":
		p.tgt = tPrevIDPlural
	default:
		return p.fail("unknown previous keyword %q", kw)
	}
	return p.strings(rest)
}

func splitKeyword(s string) (kw, rest string) {
	i := strings.IndexAny(s, " \t\"")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}

func (p *poParser) keyword(s string) error {
	if strings.HasPrefix(s, "\"") {
		if p.tgt == tNone || p.inPrev() {
			return p.fail("string continues nothing")
		}
		return p.appendString(s)
	}
	if p.want {
		return p.fail("missing string")
	}
	kw, rest := splitKeyword(s)
	index := ""
	// gettext allows space around the index: msgstr [ 0 ].
	if after, ok := strings.CutPrefix(s, "msgstr"); ok {
		if after = strings.TrimSpace(after); strings.HasPrefix(after, "[") {
			n, tail, ok := strings.Cut(after[1:], "]")
			if !ok {
				return p.fail("bad keyword %q", kw)
			}
			kw, index, rest = "msgstr[", strings.TrimSpace(n), strings.TrimSpace(tail)
		}
	}
	switch {
	case kw == "msgctxt" || kw == "msgid":
		if p.seenStr {
			if err := p.finish(); err != nil {
				return err
			}
		} else if p.seenID && (kw == "msgctxt" || p.tgt != tContext) {
			return p.fail("unexpected %s", kw)
		}
		p.seenID = true
		if kw == "msgctxt" {
			p.tgt = tContext
		} else {
			p.tgt = tID
		}
	case kw == "msgid_plural":
		if p.tgt != tID {
			return p.fail("msgid_plural not after msgid")
		}
		p.tgt, p.plural = tIDPlural, true
	case kw == "msgstr" || kw == "msgstr[":
		if !p.seenID || p.tgt == tContext {
			return p.fail("msgstr without msgid")
		}
		e := &p.cur
		idx := -1
		if kw != "msgstr" {
			n, err := strconv.Atoi(index)
			if err != nil || n < 0 {
				return p.fail("bad plural index %q", index)
			}
			idx = n
		}
		if p.plural != (idx >= 0) {
			if p.plural {
				return p.fail("plural entry needs msgstr[N]")
			}
			return p.fail("msgstr[N] without msgid_plural")
		}
		if idx < 0 {
			if len(e.Str) > 0 {
				return p.fail("second msgstr")
			}
			idx = 0
		}
		if idx != len(e.Str) {
			return p.fail("msgstr[%d] out of order", idx)
		}
		if idx >= MaxPlurals {
			return p.fail("more than %d plural forms", MaxPlurals)
		}
		if err := p.item(); err != nil {
			return err
		}
		e.Str = append(e.Str, "")
		p.tgt = tStr
		p.seenStr = true
	default:
		return p.fail("unknown keyword %q", kw)
	}
	return p.strings(rest)
}

// strings reads the strings that follow a keyword on its line. There may
// be none there, when they start on the next line.
func (p *poParser) strings(s string) error {
	if s == "" {
		p.want = true
		return nil
	}
	p.want = false
	return p.appendString(s)
}

// appendString adds the quoted strings of s, one or more, to the target.
func (p *poParser) appendString(s string) error {
	p.want = false
	for s != "" {
		n := stringEnd(s)
		if n == 0 {
			return p.fail("bad string %s", strconv.Quote(s))
		}
		u, err := unquote(s[:n])
		if err != nil {
			return p.fail("%v", err)
		}
		if p.tgt == tNone {
			return p.fail("string continues nothing")
		}
		p.buf.WriteString(u)
		s = strings.TrimSpace(s[n:])
	}
	return nil
}

// stringEnd returns the length of the quoted string s begins with, or 0
// when s does not begin with a whole one.
func stringEnd(s string) int {
	if s == "" || s[0] != '"' {
		return 0
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return 0
}

// finish ends the current entry, if it has keywords; an entry needs a
// msgstr.
func (p *poParser) finish() error {
	p.flush()
	if p.want {
		return p.fail("missing string")
	}
	defer func() {
		p.cur, p.seenID, p.seenStr, p.plural, p.tgt, p.obsolete = Entry{}, false, false, false, tNone, false
	}()
	if !p.seenID {
		return nil // comments with no entry are dropped
	}
	if !p.seenStr {
		return p.fail("entry for msgid %q has no msgstr", p.cur.ID)
	}
	e := p.cur
	for _, s := range e.Str {
		if !utf8.ValidString(s) {
			return p.fail("invalid UTF-8 in msgstr")
		}
	}
	if !utf8.ValidString(e.ID) || !utf8.ValidString(e.IDPlural) || !utf8.ValidString(e.Context) ||
		!utf8.ValidString(e.PrevID) || !utf8.ValidString(e.PrevIDPlural) || !utf8.ValidString(e.PrevContext) {
		return p.fail("invalid UTF-8 in msgid")
	}
	e.Obsolete = p.obsolete
	if e.ID == "" && e.Context == "" && !e.Obsolete {
		if p.f.Header.Str != nil || len(p.f.Entries) > 0 || p.plural {
			return p.fail("header entry (empty msgid) not first")
		}
		p.f.Header = e
		return nil
	}
	if err := p.item(); err != nil {
		return err
	}
	p.f.Entries = append(p.f.Entries, &e)
	return nil
}

// unquote decodes one C-style quoted string as PO files write them, with
// its quotes, as stringEnd found it.
func unquote(s string) (string, error) {
	s = s[1 : len(s)-1]
	if !strings.Contains(s, "\\") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		i++
		if i >= len(s) {
			return "", fmt.Errorf("string ends in a backslash")
		}
		switch c = s[i]; c {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'v':
			b.WriteByte('\v')
		case '\\', '"', '\'', '?':
			b.WriteByte(c)
		case 'x':
			j := i + 1
			for j < len(s) && j < i+3 && isHex(s[j]) {
				j++
			}
			if j == i+1 {
				return "", fmt.Errorf("\\x without digits")
			}
			v, _ := strconv.ParseUint(s[i+1:j], 16, 8)
			b.WriteByte(byte(v))
			i = j - 1
		default:
			if c < '0' || c > '7' {
				return "", fmt.Errorf("unknown escape \\%c", c)
			}
			j := i
			for j < len(s) && j < i+3 && s[j] >= '0' && s[j] <= '7' {
				j++
			}
			v, _ := strconv.ParseUint(s[i:j], 8, 16)
			if v > 0xff {
				return "", fmt.Errorf("octal escape out of range")
			}
			b.WriteByte(byte(v))
			i = j - 1
		}
	}
	return b.String(), nil
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
