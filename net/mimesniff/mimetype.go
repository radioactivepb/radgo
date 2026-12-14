// Package mimesniff implements the WHATWG MIME Sniffing Standard: parsing
// and serializing MIME types, and determining the computed MIME type of a
// resource from its supplied Content-Type and its first bytes.
//
// # Quick start
//
//	body := []byte("<!DOCTYPE html><p>hi")
//	fmt.Println(mimesniff.Sniff(body, "", mimesniff.Options{})) // text/html
//	m, _ := mimesniff.ParseMIMEType("Text/HTML; Charset=UTF-8")
//	fmt.Println(m.Essence(), m.IsHTML()) // text/html true
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package mimesniff

import "strings"

// Param is one MIME type parameter.
type Param struct{ Name, Value string }

// MIMEType is a parsed MIME type. Type, Subtype and parameter names are
// ASCII lowercase; parameter values keep their case.
type MIMEType struct {
	Type, Subtype string
	Params        []Param
}

func isHTTPWhitespace(c rune) bool { return c == '\t' || c == '\n' || c == '\r' || c == ' ' }

func isTokenCP(c rune) bool {
	if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
		return true
	}
	return strings.ContainsRune("!#$%&'*+-.^_`|~", c)
}

func isQuotedStringCP(c rune) bool {
	return c == '\t' || c >= 0x20 && c <= 0x7E || c >= 0x80 && c <= 0xFF
}

func allOf(s string, f func(rune) bool) bool {
	for _, c := range s {
		if !f(c) {
			return false
		}
	}
	return true
}

// ParseMIMEType implements "parse a MIME type". It reports false on
// failure.
func ParseMIMEType(input string) (*MIMEType, bool) {
	in := []rune(strings.TrimFunc(input, isHTTPWhitespace))
	p := 0
	collect := func(stop func(rune) bool) string {
		s := p
		for p < len(in) && !stop(in[p]) {
			p++
		}
		return string(in[s:p])
	}
	typ := collect(func(c rune) bool { return c == '/' })
	if typ == "" || !allOf(typ, isTokenCP) || p >= len(in) {
		return nil, false
	}
	p++
	sub := strings.TrimRightFunc(collect(func(c rune) bool { return c == ';' }), isHTTPWhitespace)
	if sub == "" || !allOf(sub, isTokenCP) {
		return nil, false
	}
	m := &MIMEType{Type: strings.ToLower(typ), Subtype: strings.ToLower(sub)}
	for p < len(in) {
		p++ // ';'
		collect(func(c rune) bool { return !isHTTPWhitespace(c) })
		name := strings.ToLower(collect(func(c rune) bool { return c == ';' || c == '=' }))
		if p < len(in) {
			if in[p] == ';' {
				continue
			}
			p++ // '='
		}
		if p >= len(in) {
			break
		}
		var value string
		if in[p] == '"' {
			value = collectQuoted(in, &p)
			collect(func(c rune) bool { return c == ';' })
		} else {
			value = strings.TrimRightFunc(collect(func(c rune) bool { return c == ';' }), isHTTPWhitespace)
			if value == "" {
				continue
			}
		}
		if name != "" && allOf(name, isTokenCP) && allOf(value, isQuotedStringCP) {
			if _, dup := m.Param(name); !dup {
				m.Params = append(m.Params, Param{name, value})
			}
		}
	}
	return m, true
}

// collectQuoted implements "collect an HTTP quoted string" with the
// extract-value flag set. in[*p] must be '"'.
func collectQuoted(in []rune, p *int) string {
	var b strings.Builder
	*p++
	for {
		for *p < len(in) && in[*p] != '"' && in[*p] != '\\' {
			b.WriteRune(in[*p])
			*p++
		}
		if *p >= len(in) {
			break
		}
		q := in[*p]
		*p++
		if q == '\\' {
			if *p >= len(in) {
				b.WriteByte('\\')
				break
			}
			b.WriteRune(in[*p])
			*p++
		} else {
			break
		}
	}
	return b.String()
}

// Essence returns "type/subtype".
func (m *MIMEType) Essence() string { return m.Type + "/" + m.Subtype }

// Param returns the value of the named parameter (name in lowercase).
func (m *MIMEType) Param(name string) (string, bool) {
	for _, p := range m.Params {
		if p.Name == name {
			return p.Value, true
		}
	}
	return "", false
}

// SetParam sets or adds a parameter.
func (m *MIMEType) SetParam(name, value string) {
	name = strings.ToLower(name)
	for i := range m.Params {
		if m.Params[i].Name == name {
			m.Params[i].Value = value
			return
		}
	}
	m.Params = append(m.Params, Param{name, value})
}

// String implements "serialize a MIME type".
func (m *MIMEType) String() string {
	var b strings.Builder
	b.WriteString(m.Essence())
	for _, p := range m.Params {
		b.WriteByte(';')
		b.WriteString(p.Name)
		b.WriteByte('=')
		if p.Value == "" || !allOf(p.Value, isTokenCP) {
			b.WriteByte('"')
			for _, c := range p.Value {
				if c == '"' || c == '\\' {
					b.WriteByte('\\')
				}
				b.WriteRune(c)
			}
			b.WriteByte('"')
		} else {
			b.WriteString(p.Value)
		}
	}
	return b.String()
}

// IsImage reports whether the type is image/*.
func (m *MIMEType) IsImage() bool { return m.Type == "image" }

// IsAudioOrVideo reports audio/*, video/* or application/ogg.
func (m *MIMEType) IsAudioOrVideo() bool {
	return m.Type == "audio" || m.Type == "video" || m.Essence() == "application/ogg"
}

// IsFont reports font/* and the legacy application font types.
func (m *MIMEType) IsFont() bool {
	if m.Type == "font" {
		return true
	}
	switch m.Essence() {
	case "application/font-cff", "application/font-off", "application/font-sfnt",
		"application/font-ttf", "application/font-woff", "application/vnd.ms-fontobject",
		"application/vnd.ms-opentype":
		return true
	}
	return false
}

// IsZIP reports a subtype ending in "+zip" or application/zip.
func (m *MIMEType) IsZIP() bool {
	return strings.HasSuffix(m.Subtype, "+zip") || m.Essence() == "application/zip"
}

// IsArchive reports application/x-rar-compressed, application/zip or
// application/x-gzip.
func (m *MIMEType) IsArchive() bool {
	switch m.Essence() {
	case "application/x-rar-compressed", "application/zip", "application/x-gzip":
		return true
	}
	return false
}

// IsXML reports a subtype ending in "+xml", text/xml or application/xml.
func (m *MIMEType) IsXML() bool {
	return strings.HasSuffix(m.Subtype, "+xml") || m.Essence() == "text/xml" || m.Essence() == "application/xml"
}

// IsHTML reports text/html.
func (m *MIMEType) IsHTML() bool { return m.Essence() == "text/html" }

// IsScriptable reports XML, HTML and application/pdf.
func (m *MIMEType) IsScriptable() bool {
	return m.IsXML() || m.IsHTML() || m.Essence() == "application/pdf"
}

// IsJavaScript reports the JavaScript MIME type essences.
func (m *MIMEType) IsJavaScript() bool {
	switch m.Essence() {
	case "application/ecmascript", "application/javascript", "application/x-ecmascript",
		"application/x-javascript", "text/ecmascript", "text/javascript", "text/javascript1.0",
		"text/javascript1.1", "text/javascript1.2", "text/javascript1.3", "text/javascript1.4",
		"text/javascript1.5", "text/jscript", "text/livescript", "text/x-ecmascript", "text/x-javascript":
		return true
	}
	return false
}

// IsJSON reports a subtype ending in "+json", application/json or
// text/json.
func (m *MIMEType) IsJSON() bool {
	return strings.HasSuffix(m.Subtype, "+json") || m.Essence() == "application/json" || m.Essence() == "text/json"
}

// Minimize implements "minimize a supported MIME type" for a user agent
// that supports the types it is asked about (supported reports whether
// an essence is supported; nil means all are).
func (m *MIMEType) Minimize(supported func(essence string) bool) string {
	switch {
	case m.IsJavaScript():
		return "text/javascript"
	case m.IsJSON():
		return "application/json"
	case m.Essence() == "image/svg+xml":
		return "image/svg+xml"
	case m.IsXML():
		return "application/xml"
	}
	if supported == nil || supported(m.Essence()) {
		return m.Essence()
	}
	return ""
}
