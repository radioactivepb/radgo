package pdf

import (
	"strings"
	"unicode/utf16"
)

// TextString decodes a PDF text string: UTF-16BE with a byte order mark,
// UTF-8 with a BOM (PDF 2.0), or PDFDocEncoding. Other objects give "".
func TextString(o Object) string {
	s, ok := o.(String)
	if !ok {
		return ""
	}
	b := []byte(s)
	switch {
	case len(b) >= 2 && b[0] == 0xfe && b[1] == 0xff:
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		}
		return stripLangEscapes(string(utf16.Decode(u)))
	case len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe:
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
		}
		return string(utf16.Decode(u))
	case len(b) >= 3 && b[0] == 0xef && b[1] == 0xbb && b[2] == 0xbf:
		return string(b[3:])
	}
	rs := make([]rune, len(b))
	for i, c := range b {
		rs[i] = pdfDocEncoding[c]
	}
	return string(rs)
}

// stripLangEscapes removes the U+001B language tags that may appear in
// UTF-16 text strings.
func stripLangEscapes(s string) string {
	i := strings.IndexByte(s, 0x1b)
	if i < 0 {
		return s
	}
	// One pass: copy the text between tags once (#407). U+001B is the
	// byte 0x1b in UTF-8 and occurs in no other rune's encoding.
	var b strings.Builder
	b.Grow(len(s))
	for i >= 0 {
		b.WriteString(s[:i])
		j := strings.IndexByte(s[i+1:], 0x1b)
		if j < 0 {
			return b.String() // an unterminated tag runs to the end
		}
		s = s[i+1+j+1:]
		i = strings.IndexByte(s, 0x1b)
	}
	b.WriteString(s)
	return b.String()
}

// pdfDocEncoding maps PDFDocEncoding bytes to Unicode (Annex D).
var pdfDocEncoding = func() [256]rune {
	var t [256]rune
	for i := range t {
		t[i] = rune(i)
	}
	hi := map[int]rune{
		0x18: 0x02d8, 0x19: 0x02c7, 0x1a: 0x02c6, 0x1b: 0x02d9, 0x1c: 0x02dd, 0x1d: 0x02db, 0x1e: 0x02da, 0x1f: 0x02dc,
		0x80: 0x2022, 0x81: 0x2020, 0x82: 0x2021, 0x83: 0x2026, 0x84: 0x2014, 0x85: 0x2013, 0x86: 0x0192, 0x87: 0x2044,
		0x88: 0x2039, 0x89: 0x203a, 0x8a: 0x2212, 0x8b: 0x2030, 0x8c: 0x201e, 0x8d: 0x201c, 0x8e: 0x201d, 0x8f: 0x2018,
		0x90: 0x2019, 0x91: 0x201a, 0x92: 0x2122, 0x93: 0xfb01, 0x94: 0xfb02, 0x95: 0x0141, 0x96: 0x0152, 0x97: 0x0160,
		0x98: 0x0178, 0x99: 0x017d, 0x9a: 0x0131, 0x9b: 0x0142, 0x9c: 0x0153, 0x9d: 0x0161, 0x9e: 0x017e, 0x9f: 0xfffd,
		0xa0: 0x20ac, 0xad: 0xfffd,
	}
	for k, v := range hi {
		t[k] = v
	}
	return t
}()
