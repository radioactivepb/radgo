package ics

import (
	"errors"
	"io"
	"sort"
	"strings"
	"unicode/utf8"
)

// maxLineOctets is where lines are folded, as RFC 5545 section 3.1
// requires (75 octets, not counting the line break).
const maxLineOctets = 75

// maxWriteDepth is how deeply nested components WriteTo accepts, so a
// tree that contains itself is an error, not a stack overflow.
const maxWriteDepth = 64

// WriteTo writes the component to w as BEGIN:NAME, its properties, its
// nested components and END:NAME, with CRLF line endings and lines
// folded at 75 octets without splitting a UTF-8 sequence. It implements
// io.WriterTo; nothing is written if it returns an error.
//
// Parameter values are quoted where RFC 5545 requires it, and ^, line
// breaks and double quotes in them are written as RFC 6868 escapes. A
// Value is written as it is, so TEXT values must already be escaped (see
// EscapeText and Component.AddText).
//
// WriteTo returns an error if a component, property or parameter name is
// not made of letters, digits, '-' and '_', if a value or parameter
// value contains a control character other than a tab, or if components
// are nested more than 64 deep.
func (c *Component) WriteTo(w io.Writer) (int64, error) {
	var b strings.Builder
	if err := writeComp(&b, c, 0); err != nil {
		return 0, err
	}
	n, err := io.WriteString(w, b.String())
	return int64(n), err
}

// Bytes returns the component as WriteTo writes it, or nil and the error.
func (c *Component) Bytes() ([]byte, error) {
	var b strings.Builder
	if err := writeComp(&b, c, 0); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

func writeComp(b *strings.Builder, c *Component, depth int) error {
	if c == nil {
		return errors.New("ics: nil component")
	}
	if depth >= maxWriteDepth {
		return errors.New("ics: components nested more than 64 deep")
	}
	if !validName(c.Name) {
		return errors.New("ics: bad component name " + quote(c.Name))
	}
	name := strings.ToUpper(c.Name)
	fold(b, "BEGIN:"+name)
	for _, p := range c.Properties {
		if err := writeProp(b, p); err != nil {
			return err
		}
	}
	for _, s := range c.Components {
		if err := writeComp(b, s, depth+1); err != nil {
			return err
		}
	}
	fold(b, "END:"+name)
	return nil
}

func writeProp(b *strings.Builder, p *Property) error {
	if p == nil || !validName(p.Name) {
		name := ""
		if p != nil {
			name = p.Name
		}
		return errors.New("ics: bad property name " + quote(name))
	}
	if n := strings.ToUpper(p.Name); n == "BEGIN" || n == "END" {
		// written, it would read back as a component boundary
		return errors.New("ics: property name " + quote(p.Name) + " is reserved for component boundaries")
	}
	if badChars(p.Value) {
		return errors.New("ics: value of " + p.Name + " contains a control character")
	}
	var line strings.Builder
	line.WriteString(strings.ToUpper(p.Name))
	keys := make([]string, 0, len(p.Params))
	for k := range p.Params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !validName(k) {
			return errors.New("ics: bad parameter name " + quote(k))
		}
		vals := p.Params[k]
		if len(vals) == 0 {
			continue
		}
		line.WriteString(";" + strings.ToUpper(k) + "=")
		for i, v := range vals {
			if badChars(strings.NewReplacer("\r", "", "\n", "").Replace(v)) {
				return errors.New("ics: parameter " + k + " contains a control character")
			}
			if i > 0 {
				line.WriteByte(',')
			}
			line.WriteString(paramValue(v))
		}
	}
	line.WriteByte(':')
	line.WriteString(p.Value)
	fold(b, line.String())
	return nil
}

// badChars reports whether s has a control character other than a tab,
// which cannot appear in a content line.
func badChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < ' ' && c != '\t') || c == 0x7f {
			return true
		}
	}
	return false
}

func paramValue(v string) string {
	v = strings.NewReplacer("^", "^^", "\r\n", "^n", "\n", "^n", "\r", "^n", `"`, "^'").Replace(v)
	if strings.ContainsAny(v, ":;,") || strings.TrimSpace(v) != v {
		return `"` + v + `"`
	}
	return v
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
