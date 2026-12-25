package vcard

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// Default limits used when the matching Options field is zero. A
// negative field means no limit.
const (
	// DefaultMaxLineLength is the longest logical (unfolded) line, in
	// bytes: 8 MiB, room for a large embedded photo.
	DefaultMaxLineLength = 8 << 20
	// DefaultMaxCardSize is the most bytes of unfolded lines one card
	// may hold: 16 MiB.
	DefaultMaxCardSize = 16 << 20
	// DefaultMaxProperties is the most properties one card may hold.
	DefaultMaxProperties = 10000
	// DefaultMaxParams is the most parameters one card may hold, all
	// its properties together.
	DefaultMaxParams = 10000
	// DefaultMaxCards is the most cards Parse returns.
	DefaultMaxCards = 100000
	// DefaultMaxDepth is how many BEGIN:VCARD lines may be open at once,
	// the outer card included, before the input is rejected. Nested
	// cards (vCard 2.1 AGENT) are skipped.
	DefaultMaxDepth = 8
)

// Options sets the limits for reading untrusted input. A nil *Options
// means all defaults. In every field zero means the default and a
// negative value means no limit.
type Options struct {
	// MaxLineLength is the longest logical line in bytes, after
	// unfolding. Zero means DefaultMaxLineLength, negative no limit.
	MaxLineLength int
	// MaxCardSize is the most bytes of unfolded lines per card. Zero
	// means DefaultMaxCardSize, negative no limit.
	MaxCardSize int
	// MaxProperties is the most properties per card. Zero means
	// DefaultMaxProperties, negative no limit.
	MaxProperties int
	// MaxParams is the most parameters per card, counting those of all
	// its properties: each non-empty ';'-separated field after the
	// property name counts once, and so does each further value of a
	// quoted list (TYPE="a","b"). Zero means DefaultMaxParams, negative no
	// limit.
	MaxParams int
	// MaxCards is the most cards Parse accepts; the Decoder does not use
	// it. Zero means DefaultMaxCards, negative no limit.
	MaxCards int
	// MaxDepth is how many BEGIN:VCARD lines may be open at once, the
	// outer card included. Zero means DefaultMaxDepth, negative no limit.
	MaxDepth int
}

// limits returns o with zero fields set to their defaults and negative
// ones to -1 (no limit).
func (o *Options) limits() Options {
	var l Options
	if o != nil {
		l = *o
	}
	set := func(v *int, def int) {
		switch {
		case *v == 0:
			*v = def
		case *v < 0:
			*v = -1
		}
	}
	set(&l.MaxLineLength, DefaultMaxLineLength)
	set(&l.MaxCardSize, DefaultMaxCardSize)
	set(&l.MaxProperties, DefaultMaxProperties)
	set(&l.MaxParams, DefaultMaxParams)
	set(&l.MaxCards, DefaultMaxCards)
	set(&l.MaxDepth, DefaultMaxDepth)
	return l
}

// over reports whether n is over the limit max, where -1 is no limit.
func over(n, max int) bool { return max >= 0 && n > max }

// Parse reads every card in b. It stops at the first error and returns
// it with no cards. It does not retain b.
func Parse(b []byte, opt *Options) ([]*Card, error) {
	l := opt.limits()
	d := NewDecoder(bytes.NewReader(b), opt)
	var cards []*Card
	for {
		c, err := d.Decode()
		if err == io.EOF {
			return cards, nil
		}
		if err != nil {
			return nil, err
		}
		if over(len(cards)+1, l.MaxCards) {
			return nil, fmt.Errorf("vcard: more than %d cards: %w", l.MaxCards, ErrTooLarge)
		}
		cards = append(cards, c)
	}
}

// Decoder reads cards one at a time from a stream, such as a phone's
// whole phonebook. Use it from one goroutine.
type Decoder struct {
	r        *bufio.Reader
	lim      Options
	line     int    // physical lines read
	pending  []byte // a physical line read ahead, not yet used
	havePend bool
	pendLine int
	err      error // sticky error (I/O or ErrTooLarge)
}

// NewDecoder returns a Decoder reading from r with the limits in opt
// (nil means the defaults). It reads ahead, buffering up to one line.
func NewDecoder(r io.Reader, opt *Options) *Decoder {
	return &Decoder{r: bufio.NewReader(r), lim: opt.limits()}
}

// Decode returns the next card, or io.EOF when there are no more.
//
// A malformed card returns a *SyntaxError; the rest of that card is
// skipped and Decode may be called again for the next one. Going over
// a limit returns an error wrapping ErrTooLarge, and read errors are
// returned as they are; after either, every call returns the same
// error.
func (d *Decoder) Decode() (*Card, error) {
	if d.err != nil {
		return nil, d.err
	}
	// Find BEGIN:VCARD, ignoring anything before it.
	for {
		s, _, err := d.logical(false)
		if err != nil {
			return nil, d.fail(err)
		}
		if name, val, ok := beginEnd(s); ok && name == "BEGIN" && strings.EqualFold(val, "VCARD") {
			break
		}
	}
	c := &Card{}
	size := 0
	params := 0 // parameters in c so far
	version := ""
	var synErr *SyntaxError
	depth := 0 // nested BEGIN:VCARD being skipped
	type early struct {
		i int
		s string
	}
	var beforeVersion []early // lines read before VERSION, re-read for 4.0
	for {
		s, ln, err := d.logical(version != "" && version != "2.1")
		if err == io.EOF {
			if synErr != nil {
				return nil, synErr
			}
			return nil, &SyntaxError{Line: d.line, Msg: "missing END:VCARD"}
		}
		if err != nil {
			return nil, d.fail(err)
		}
		if name, val, ok := beginEnd(s); ok && strings.EqualFold(val, "VCARD") {
			if name == "BEGIN" {
				depth++
				if over(depth+1, d.lim.MaxDepth) {
					return nil, d.fail(fmt.Errorf("vcard: line %d: cards nested more than %d deep: %w", ln, d.lim.MaxDepth, ErrTooLarge))
				}
				continue
			}
			if depth > 0 {
				depth--
				continue
			}
			if synErr != nil {
				return nil, synErr
			}
			if version == "4.0" {
				// RFC 6868 escapes apply to the whole card, also to
				// lines that came before VERSION.
				for _, e := range beforeVersion {
					c.Properties[e.i], _, _ = parseLine(e.s, true, -1)
				}
			}
			return c, nil
		}
		if depth > 0 || synErr != nil {
			continue
		}
		if strings.TrimSpace(s) == "" {
			continue
		}
		size += len(s)
		if over(size, d.lim.MaxCardSize) {
			return nil, d.fail(fmt.Errorf("vcard: line %d: card larger than %d bytes: %w", ln, d.lim.MaxCardSize, ErrTooLarge))
		}
		if over(len(c.Properties)+1, d.lim.MaxProperties) {
			return nil, d.fail(fmt.Errorf("vcard: line %d: card has more than %d properties: %w", ln, d.lim.MaxProperties, ErrTooLarge))
		}
		left := -1
		if d.lim.MaxParams >= 0 {
			left = d.lim.MaxParams - params
		}
		p, msg, n := parseLine(s, version == "4.0", left)
		if over(n, left) {
			return nil, d.fail(fmt.Errorf("vcard: line %d: card has more than %d parameters: %w", ln, d.lim.MaxParams, ErrTooLarge))
		}
		params += n
		if p == nil {
			synErr = &SyntaxError{Line: ln, Msg: msg}
			continue
		}
		if version == "" {
			if p.Name == "VERSION" {
				version = strings.TrimSpace(p.Text())
			} else {
				beforeVersion = append(beforeVersion, early{len(c.Properties), s})
			}
		}
		c.Properties = append(c.Properties, p)
	}
}

func (d *Decoder) fail(err error) error {
	d.err = err
	return err
}

// beginEnd reports whether s is a BEGIN or END line, returning the
// upper-case name and the trimmed value.
func beginEnd(s string) (string, string, bool) {
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return "", "", false
	}
	name := strings.TrimSpace(s[:i])
	if len(name) > len("BEGIN") { // no upper-case copy of a long head
		return "", "", false
	}
	name = strings.ToUpper(name)
	if name != "BEGIN" && name != "END" {
		return "", "", false
	}
	return name, strings.TrimSpace(s[i+1:]), true
}

// physical reads one physical line without its line ending.
func (d *Decoder) physical() ([]byte, int, error) {
	if d.havePend {
		d.havePend = false
		return d.pending, d.pendLine, nil
	}
	var line []byte
	for {
		chunk, err := d.r.ReadSlice('\n')
		// The line may carry a CRLF beyond the limit. Subtract rather
		// than add, so a limit near MaxInt cannot wrap.
		if over(len(line)+len(chunk)-2, d.lim.MaxLineLength) {
			return nil, 0, fmt.Errorf("vcard: line %d: longer than %d bytes: %w", d.line+1, d.lim.MaxLineLength, ErrTooLarge)
		}
		line = append(line, chunk...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF {
			if len(line) == 0 {
				return nil, 0, io.EOF
			}
			break
		}
		if err != nil {
			return nil, 0, err
		}
		break
	}
	d.line++
	line = bytes.TrimSuffix(line, []byte("\n"))
	// Every CR: files that went through a text-mode conversion twice
	// end their lines in CR CR LF.
	line = bytes.TrimRight(line, "\r")
	if d.line == 1 {
		line = bytes.TrimPrefix(line, []byte("\ufeff"))
	}
	return line, d.line, nil
}

func (d *Decoder) unread(b []byte, ln int) {
	d.pending, d.pendLine, d.havePend = b, ln, true
}

// logical reads one unfolded line and the number of its first physical
// line. Continuation lines start with a space or tab, which is removed.
// vCard 2.1 quoted-printable values that end in "=" continue on the
// next line whatever it starts with (soft line break), unless noQP.
func (d *Decoder) logical(noQP bool) (string, int, error) {
	first, ln, err := d.physical()
	if err != nil {
		return "", 0, err
	}
	buf := append([]byte(nil), first...)
	qp := !noQP && isQP(buf)
	for {
		next, nln, err := d.physical()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", 0, err
		}
		softBreak := qp && bytes.HasSuffix(buf, []byte("=")) && !isCardBoundary(next)
		switch {
		case softBreak:
			// The next line is content as it stands, leading
			// whitespace included.
			buf = append(buf[:len(buf)-1], next...)
		case len(next) > 0 && (next[0] == ' ' || next[0] == '\t'):
			buf = append(buf, next[1:]...)
		default:
			d.unread(next, nln)
			return string(buf), ln, nil
		}
		if over(len(buf), d.lim.MaxLineLength) {
			return "", 0, fmt.Errorf("vcard: line %d: unfolded line longer than %d bytes: %w", ln, d.lim.MaxLineLength, ErrTooLarge)
		}
	}
	return string(buf), ln, nil
}

// isCardBoundary reports whether a physical line is BEGIN:VCARD or
// END:VCARD, which a quoted-printable soft break never swallows: some
// phones end a value with a stray "=".
func isCardBoundary(b []byte) bool {
	name, val, ok := beginEnd(string(b))
	return ok && strings.EqualFold(val, "VCARD") && (name == "BEGIN" || name == "END")
}

// isQP reports whether the line's parameters mark it quoted-printable. It
// reads the parameters the way parseLine does (the colon and the semicolons
// outside quotes; the first ENCODING parameter, whether written
// ENCODING=QUOTED-PRINTABLE or as the bare 2.1 word), so that line joining
// and decoding agree.
func isQP(b []byte) bool {
	s := string(b)
	colon := -1
	inQ := false
	for i := 0; i < len(s) && colon < 0; i++ {
		switch s[i] {
		case '"':
			inQ = !inQ
		case ':':
			if !inQ {
				colon = i
			}
		}
	}
	if colon < 0 {
		return false
	}
	_, rest, more := cutQuoted(s[:colon], ';')
	for more {
		var f string
		f, rest, more = cutQuoted(rest, ';')
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		k, v, ok := strings.Cut(f, "=")
		k = strings.ToUpper(strings.TrimSpace(k))
		if !ok {
			switch k {
			case "QUOTED-PRINTABLE", "BASE64", "7BIT", "8BIT", "B":
				return k == "QUOTED-PRINTABLE"
			}
			continue
		}
		if k != "ENCODING" {
			continue
		}
		first, _ := paramValues(strings.TrimSpace(v), 1)
		return strings.EqualFold(first[0], "QUOTED-PRINTABLE")
	}
	return false
}

// parseLine parses one unfolded content line. It returns nil and a
// message if the line is malformed. n counts the parameters read; when
// there are more than maxParams (unless it is -1) parsing stops there,
// returning nil and n = maxParams+1, before the rest are split or kept.
func parseLine(s string, v4 bool, maxParams int) (p *Property, msg string, n int) {
	// Find the colon that ends the name and parameters, outside quotes.
	colon := -1
	inQ := false
	for i := 0; i < len(s) && colon < 0; i++ {
		switch s[i] {
		case '"':
			inQ = !inQ
		case ':':
			if !inQ {
				colon = i
			}
		}
	}
	if colon < 0 {
		return nil, "no colon in content line", 0
	}
	head, val := s[:colon], s[colon+1:]
	// Fields are cut one at a time, not split into a slice up front, so
	// a line of many empty or excess parameters allocates nothing for
	// them.
	rawName, rest, more := cutQuoted(head, ';')
	name := strings.TrimSpace(rawName)
	p = &Property{}
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		p.Group, name = name[:i], name[i+1:]
	}
	if !validName(name) || (p.Group != "" && !validName(p.Group)) {
		return nil, fmt.Sprintf("bad property name %q", truncate(rawName)), 0
	}
	p.Name = strings.ToUpper(name)
	for more {
		var f string
		f, rest, more = cutQuoted(rest, ';')
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if n == maxParams {
			return nil, "", n + 1
		}
		n++
		k, v, ok := strings.Cut(f, "=")
		k = strings.ToUpper(strings.TrimSpace(k))
		if !ok {
			// vCard 2.1 bare parameter.
			switch k {
			case "QUOTED-PRINTABLE", "BASE64", "7BIT", "8BIT", "B":
				p.addParam("ENCODING", k)
			default:
				p.addParam("TYPE", f)
			}
			continue
		}
		if k == "" {
			return nil, "empty parameter name", n
		}
		// The field has counted once; further values of a quoted list
		// count too.
		max := -1
		if maxParams >= 0 {
			max = maxParams - n + 1
		}
		values, over := paramValues(strings.TrimSpace(v), max)
		if over {
			return nil, "", maxParams + 1
		}
		n += len(values) - 1
		for _, v := range values {
			if v4 {
				v = caretDecode(v)
			}
			p.addParam(k, v)
		}
	}
	raw := []byte(val)
	qp := strings.EqualFold(p.Params.Get("ENCODING"), "QUOTED-PRINTABLE")
	if qp {
		raw = decodeQP(raw)
		p.delParam("ENCODING")
	}
	if cs := p.Params.Get("CHARSET"); cs != "" {
		if enc := textenc.Lookup(cs); enc != nil {
			p.Value = enc.DecodeString(raw)
			p.delParam("CHARSET")
		} else {
			p.Value = strings.ToValidUTF8(string(raw), "�")
		}
	} else if utf8.Valid(raw) {
		p.Value = string(raw)
	} else {
		p.Value = textenc.Lookup("windows-1252").DecodeString(raw)
	}
	if qp { // 2.1 writes line breaks as =0D=0A
		p.Value = strings.ReplaceAll(p.Value, "\r\n", "\n")
	}
	return p, "", n
}

func (p *Property) addParam(k, v string) {
	if p.Params == nil {
		p.Params = Params{}
	}
	p.Params[k] = append(p.Params[k], v)
}

func (p *Property) delParam(k string) {
	delete(p.Params, k)
	if len(p.Params) == 0 {
		p.Params = nil
	}
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func truncate(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}

// paramValues returns the values in a parameter's text: one, with its
// quotes removed, or several for a comma-separated list that has quoted
// members (RFC 6350 section 3.3). A list without quotes is left whole.
// It stops and reports over when there are more than max values (unless
// max is -1).
func paramValues(v string, max int) (values []string, over bool) {
	if strings.IndexByte(v, '"') < 0 {
		return []string{v}, false
	}
	rest, more := v, true
	for more {
		var f string
		f, rest, more = cutQuoted(rest, ',')
		switch {
		case len(f) >= 2 && f[0] == '"' && f[len(f)-1] == '"' && strings.Count(f, `"`) == 2:
			f = f[1 : len(f)-1]
		case strings.IndexByte(f, '"') >= 0:
			// Not a well-formed list: keep the text, without the
			// outer quotes.
			if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
				v = v[1 : len(v)-1]
			}
			return []string{v}, false
		}
		if len(values) == max {
			return nil, true
		}
		values = append(values, f)
	}
	return values, false
}

// cutQuoted cuts s at the first sep outside double quotes, returning
// the text before and after it and whether sep was found.
func cutQuoted(s string, sep byte) (before, after string, found bool) {
	inQ := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQ = !inQ
		case sep:
			if !inQ {
				return s[:i], s[i+1:], true
			}
		}
	}
	return s, "", false
}

// caretDecode undoes RFC 6868 parameter value escapes.
func caretDecode(s string) string {
	if strings.IndexByte(s, '^') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '^' && i+1 < len(s) {
			switch s[i+1] {
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			case '^':
				b.WriteByte('^')
				i++
				continue
			case '\'':
				b.WriteByte('"')
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// decodeQP decodes quoted-printable leniently: a "=" not followed by two
// hex digits is kept as it is.
func decodeQP(s []byte) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '=' && i+2 < len(s) {
			if hi, ok1 := unhex(s[i+1]); ok1 {
				if lo, ok2 := unhex(s[i+2]); ok2 {
					out = append(out, hi<<4|lo)
					i += 2
					continue
				}
			}
		}
		out = append(out, s[i])
	}
	return out
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	}
	return 0, false
}
