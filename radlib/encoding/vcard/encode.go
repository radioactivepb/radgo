package vcard

import (
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// maxLineOctets is where lines are folded, as RFC 6350 section 3.2
// recommends (75 octets, not counting the line break).
const maxLineOctets = 75

// WriteTo writes the card to w as BEGIN:VCARD, its properties in order,
// and END:VCARD, with CRLF line endings. It implements io.WriterTo.
//
// The card's VERSION property decides the dialect. For "2.1", values
// containing line breaks are written quoted-printable and non-ASCII
// values get CHARSET=UTF-8, and lines are not folded. For other
// versions, line breaks in Value are written as \n, parameter values
// are quoted where needed (with RFC 6868 escapes for "4.0"), and lines
// are folded at 75 octets without splitting a UTF-8 sequence. Binary
// values (ENCODING=B or BASE64) are written without their CR and LF
// characters, which base64 decoders skip, in every version.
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
	if v21 && !binary {
		extra := Params{}
		if strings.ContainsAny(val, "\r\n") || enc == "QUOTED-PRINTABLE" {
			extra["ENCODING"] = []string{"QUOTED-PRINTABLE"}
			val = encodeQP(val)
		}
		if !isASCII(p.Value) && params.Get("CHARSET") == "" {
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
		for _, pv := range params[k] {
			if v21 && k == "TYPE" && pv != "" && validName(pv) && !isEncodingWord(pv) {
				line.WriteString(";" + pv) // bare types are what 2.1 readers expect
				continue
			}
			s, err := paramValue(pv, v4)
			if err != nil {
				return err
			}
			line.WriteString(";" + k + "=" + s)
		}
	}
	line.WriteByte(':')
	line.WriteString(val)
	if v21 {
		b.WriteString(line.String())
		b.WriteString("\r\n")
		return nil
	}
	fold(b, line.String())
	return nil
}

func paramValue(v string, v4 bool) (string, error) {
	if v4 {
		v = strings.NewReplacer("^", "^^", "\r\n", "^n", "\n", "^n", "\r", "^n", `"`, "^'").Replace(v)
	} else if strings.ContainsAny(v, "\"\r\n") {
		return "", errors.New("vcard: parameter value " + quoteForErr(v) + " cannot be written in this version")
	}
	if strings.ContainsAny(v, ":;,") || strings.TrimSpace(v) != v {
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
