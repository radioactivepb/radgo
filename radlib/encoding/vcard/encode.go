package vcard

import (
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// maxLineOctets is where lines are folded, as RFC 6350 section 3.2
// recommends (75 octets, not counting the line break).
const maxLineOctets = 75

// WriteTo writes the card to w as BEGIN:VCARD, its properties in order,
// and END:VCARD, with CRLF line endings. It implements io.WriterTo.
//
// The card's VERSION property decides the dialect. For "2.1", which has
// no \n escape, a value with line breaks (real ones or \n) is written
// quoted-printable with =0D=0A, non-ASCII values get CHARSET=UTF-8, and
// only binary values are folded, each followed by the blank line 2.1
// ends them with. 2.1 writes backslashes as they are, so a value with a
// backslash that starts no escape, such as C:\new\dir, is taken as such
// text and its \n is not a line break. One whose backslashes all look
// like escapes, such as C:\new, cannot be told apart: its \n is written
// as a line break. For other versions, line breaks in Value are written
// as \n, parameter values
// are quoted where needed (with RFC 6868 escapes for "4.0"), and lines
// are folded at 75 octets without splitting a UTF-8 sequence. Binary
// values (ENCODING=B or BASE64) are written without their CR and LF
// characters, which base64 decoders skip, in every version.
//
// The bytes written are UTF-8. A CHARSET parameter that would read them
// as something else is written as CHARSET=UTF-8 in 2.1 and left out of
// other versions. The card itself is not changed.
//
// WriteTo returns an error, and writes nothing, if a property name or
// group is not made of letters, digits, '-' and '_', or a parameter
// value contains a double quote or line break in a version that cannot
// express it.
func (c *Card) WriteTo(w io.Writer) (int64, error) {
	v := c.Version()
	var b strings.Builder
	b.WriteString("BEGIN:VCARD\r\n")
	for _, p := range c.Properties {
		if err := writeProp(&b, p, v); err != nil {
			return 0, err
		}
	}
	b.WriteString("END:VCARD\r\n")
	n, err := io.WriteString(w, b.String())
	return int64(n), err
}

// Bytes returns the card as WriteTo writes it, or nil and the error.
func (c *Card) Bytes() ([]byte, error) {
	var b strings.Builder
	if _, err := c.WriteTo(&b); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

func writeProp(b *strings.Builder, p *Property, version string) error {
	if !validName(p.Name) || (p.Group != "" && !validName(p.Group)) {
		return errors.New("vcard: bad property name " + quoteForErr(p.Group+"."+p.Name))
	}
	v21 := version == "2.1"
	v4 := version == "4.0"
	val := p.Value
	params := p.Params
	enc := strings.ToUpper(params.Get("ENCODING"))
	binary := enc == "B" || enc == "BASE64"
	if binary {
		// Base64 ignores line breaks, and a raw one would end the line
		// and let the rest of the value pass as a new property.
		val = strings.NewReplacer("\r", "", "\n", "").Replace(val)
	}
	// The bytes written are UTF-8, whatever a CHARSET parameter says.
	cs := textenc.Lookup(params.Get("CHARSET"))
	misread := !binary && cs != nil && cs.DecodeString([]byte(p.Value)) != p.Value
	if misread && !v21 {
		others := Params{}
		for k, vs := range params {
			if k != "CHARSET" {
				others[k] = vs
			}
		}
		params = others
	}
	if v21 && !binary {
		extra := Params{}
		val = v21Breaks(val)
		if strings.ContainsAny(val, "\r\n") || enc == "QUOTED-PRINTABLE" {
			extra["ENCODING"] = []string{"QUOTED-PRINTABLE"}
			val = encodeQP(val)
		}
		if misread || !isASCII(p.Value) && params.Get("CHARSET") == "" {
			extra["CHARSET"] = []string{"UTF-8"}
		}
		if len(extra) > 0 {
			merged := Params{}
			for k, vs := range params {
				merged[k] = vs
			}
			for k, vs := range extra {
				merged[k] = vs
			}
			params = merged
		}
	} else if !v21 {
		val = strings.ReplaceAll(strings.ReplaceAll(val, "\r\n", `\n`), "\n", `\n`)
		val = strings.ReplaceAll(val, "\r", `\n`)
	}
	var line strings.Builder
	if p.Group != "" {
		line.WriteString(p.Group)
		line.WriteByte('.')
	}
	line.WriteString(strings.ToUpper(p.Name))
	for _, k := range sortedKeys(params) {
		if !validName(k) {
			return errors.New("vcard: bad parameter name " + quoteForErr(k))
		}
		// TYPE and PID are lists: their commas are not quoted, or a
		// reader takes "home,voice" for one type.
		list := k == "TYPE" || k == "PID"
		for _, pv := range params[k] {
			if v21 && k == "TYPE" && bareTypes(&line, pv) {
				continue
			}
			s, err := paramValue(pv, v4, list)
			if err != nil {
				return err
			}
			line.WriteString(";" + k + "=" + s)
		}
	}
	line.WriteByte(':')
	line.WriteString(val)
	if v21 {
		if binary {
			fold(b, line.String())
		} else {
			b.WriteString(line.String())
		}
		b.WriteString("\r\n")
		return nil
	}
	fold(b, line.String())
	return nil
}

// bareTypes writes the types in v as vCard 2.1 bare parameters
// (;CELL;PREF), which is what 2.1 readers expect. It writes nothing and
// returns false if one of them cannot be written that way.
func bareTypes(b *strings.Builder, v string) bool {
	types := strings.Split(v, ",")
	for _, t := range types {
		if !validName(t) || isEncodingWord(t) {
			return false
		}
	}
	for _, t := range types {
		b.WriteString(";" + t)
	}
	return true
}

// v21Breaks turns every line break of a value, real or written as \n,
// into CRLF, which vCard 2.1 carries in quoted-printable. A value with a
// backslash that starts no escape was not escaped, as 2.1 allows: its
// backslashes, those before an n included, stay as they are.
func v21Breaks(s string) string {
	if !strings.ContainsAny(s, "\\\r\n") {
		return s
	}
	escaped := onlyEscapes(s)
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && escaped:
			i++
			if s[i] == 'n' || s[i] == 'N' {
				b.WriteString("\r\n")
			} else {
				b.WriteByte('\\')
				b.WriteByte(s[i])
			}
		case c == '\r' || c == '\n':
			if c == '\r' && i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			b.WriteString("\r\n")
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// onlyEscapes reports whether every backslash in s starts an escape that
// Text removes.
func onlyEscapes(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			continue
		}
		i++
		if i == len(s) || strings.IndexByte(`nN\,;:`, s[i]) < 0 {
			return false
		}
	}
	return true
}

func paramValue(v string, v4, list bool) (string, error) {
	if v4 {
		v = strings.NewReplacer("^", "^^", "\r\n", "^n", "\n", "^n", "\r", "^n", `"`, "^'").Replace(v)
	} else if strings.ContainsAny(v, "\"\r\n") {
		return "", errors.New("vcard: parameter value " + quoteForErr(v) + " cannot be written in this version")
	}
	if strings.ContainsAny(v, ":;") || !list && strings.Contains(v, ",") || strings.TrimSpace(v) != v {
		return `"` + v + `"`, nil
	}
	return v, nil
}

// fold writes s with CRLF line breaks every 75 octets, never inside a
// UTF-8 sequence.
func fold(b *strings.Builder, s string) {
	limit := maxLineOctets
	for len(s) > limit {
		i := limit
		for i > 0 && !utf8.RuneStart(s[i]) {
			i--
		}
		if i == 0 {
			i = limit
		}
		b.WriteString(s[:i])
		b.WriteString("\r\n ")
		s = s[i:]
		limit = maxLineOctets - 1
	}
	b.WriteString(s)
	b.WriteString("\r\n")
}

func encodeQP(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '=' || c < ' ' || c >= 0x7f {
			b.WriteByte('=')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func quoteForErr(s string) string { return `"` + truncate(s) + `"` }

// isEncodingWord reports whether a bare 2.1 parameter would be read as
// an ENCODING rather than a TYPE.
func isEncodingWord(s string) bool {
	switch strings.ToUpper(s) {
	case "QUOTED-PRINTABLE", "BASE64", "7BIT", "8BIT", "B":
		return true
	}
	return false
}
