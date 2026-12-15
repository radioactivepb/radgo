package html

import (
	"bytes"
	"strings"

	"git.radon.win/radon/radlib-go/v2/text/textenc"
)

// Decode decodes an HTML byte stream following the encoding sniffing
// algorithm (HTML Standard 13.2.3.2): a BOM wins, then the transport
// layer's label (if non-empty and known), then a <meta> charset found by
// the prescan, then windows-1252. It returns the text and the encoding
// used.
func Decode(b []byte, transport string) (string, *textenc.Encoding) {
	s, enc, _ := sniffDecode(b, transport)
	return s, enc
}

// sniffDecode also reports whether the encoding is only tentative (it
// came from the prescan or the default), in which case a <meta> seen
// during parsing may change it.
func sniffDecode(b []byte, transport string) (string, *textenc.Encoding, bool) {
	if enc, n := textenc.BOMSniff(b); enc != nil {
		return enc.DecodeString(b[n:]), enc, false
	}
	if enc := textenc.Lookup(transport); enc != nil {
		return enc.DecodeString(b), enc, false
	}
	enc := Prescan(b)
	if enc == nil {
		enc = textenc.Lookup("windows-1252")
	}
	return enc.DecodeString(b), enc, true
}

// metaEncoding returns the encoding label a meta element declares with
// charset, or with http-equiv=content-type and content.
func metaEncoding(n *Node) string {
	if v, ok := n.Attrib("charset"); ok {
		return strings.TrimSpace(v)
	}
	if he, ok := n.Attrib("http-equiv"); ok && strings.EqualFold(he, "content-type") {
		if c, ok := n.Attrib("content"); ok {
			if label, ok := charsetFromContent(c); ok {
				return label
			}
		}
	}
	return ""
}

// fixMetaEncoding applies the substitutions of "change the encoding".
func fixMetaEncoding(enc *textenc.Encoding) *textenc.Encoding {
	switch enc.Name() {
	case "UTF-16BE", "UTF-16LE":
		return textenc.UTF8
	case "x-user-defined":
		return textenc.Lookup("windows-1252")
	}
	return enc
}

// Prescan runs the "prescan a byte stream to determine its encoding"
// algorithm over the first 1024 bytes of b and returns the encoding a
// <meta> element declares, or nil.
func Prescan(b []byte) *textenc.Encoding {
	if len(b) > 1024 {
		b = b[:1024]
	}
	i := 0
	for i < len(b) {
		switch {
		case bytes.HasPrefix(b[i:], []byte("<!--")):
			j := bytes.Index(b[i+2:], []byte("-->"))
			if j < 0 {
				return nil
			}
			i += 2 + j + 3
		case len(b)-i >= 6 && b[i] == '<' && (b[i+1]|0x20) == 'm' && (b[i+2]|0x20) == 'e' && (b[i+3]|0x20) == 't' && (b[i+4]|0x20) == 'a' && (isPrescanSpace(b[i+5]) || b[i+5] == '/'):
			i += 6
			var seen = map[string]bool{}
			gotPragma := false
			needPragma := 0 // 0 null, 1 false, 2 true
			var charset *textenc.Encoding
			for {
				name, val, n := getAttr(b[i:])
				if n == 0 && name == "" {
					break
				}
				i += n
				if name == "" {
					break
				}
				if seen[name] {
					continue
				}
				seen[name] = true
				switch name {
				case "http-equiv":
					if val == "content-type" {
						gotPragma = true
					}
				case "content":
					if charset == nil {
						if label, ok := charsetFromContent(val); ok {
							charset = textenc.Lookup(label)
							needPragma = 2
						}
					}
				case "charset":
					// Only while charset is still null (HTML 13.2.3.2):
					// an earlier content= keeps its encoding and its
					// need for an http-equiv pragma.
					if charset == nil {
						charset = textenc.Lookup(val)
						needPragma = 1
					}
				}
			}
			if needPragma == 0 || needPragma == 2 && !gotPragma || charset == nil {
				continue
			}
			return fixMetaEncoding(charset)
		case b[i] == '<' && i+1 < len(b) && (b[i+1] == '/' && i+2 < len(b) && isASCIIAlphaByte(b[i+2]) || isASCIIAlphaByte(b[i+1])):
			// A tag: skip its name and attributes.
			j := i + 1
			if b[j] == '/' {
				j++
			}
			for j < len(b) && !isPrescanSpace(b[j]) && b[j] != '>' {
				j++
			}
			if j >= len(b) {
				return nil
			}
			i = j
			for {
				name, _, n := getAttr(b[i:])
				i += n
				if name == "" {
					break
				}
			}
		case b[i] == '<' && i+1 < len(b) && (b[i+1] == '!' || b[i+1] == '/' || b[i+1] == '?'):
			j := bytes.IndexByte(b[i+1:], '>')
			if j < 0 {
				return nil
			}
			i += 1 + j + 1
		default:
			i++
		}
	}
	return nil
}

func isPrescanSpace(c byte) bool {
	return c == 0x09 || c == 0x0A || c == 0x0C || c == 0x0D || c == 0x20
}

func isASCIIAlphaByte(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// getAttr is the prescan's "get an attribute" algorithm. It returns the
// lowercased name and value and the bytes consumed; a "" name means no
// attribute (n then covers what was skipped, including a final '>').
func getAttr(b []byte) (name, val string, n int) {
	i := 0
	for i < len(b) && (isPrescanSpace(b[i]) || b[i] == '/') {
		i++
	}
	if i >= len(b) || b[i] == '>' {
		if i < len(b) {
			i++
		}
		return "", "", i
	}
	var nb, vb []byte
	for {
		if i >= len(b) {
			return "", "", i
		}
		c := b[i]
		if c == '=' && len(nb) > 0 {
			i++
			goto value
		}
		if isPrescanSpace(c) {
			break
		}
		if c == '/' || c == '>' {
			return string(nb), "", i
		}
		nb = append(nb, lowerByte(c))
		i++
	}
	for i < len(b) && isPrescanSpace(b[i]) {
		i++
	}
	if i >= len(b) || b[i] != '=' {
		return string(nb), "", i
	}
	i++
value:
	for i < len(b) && isPrescanSpace(b[i]) {
		i++
	}
	if i >= len(b) {
		return "", "", i
	}
	if q := b[i]; q == '"' || q == '\'' {
		i++
		for {
			if i >= len(b) {
				return "", "", i
			}
			if b[i] == q {
				i++
				return string(nb), string(vb), i
			}
			vb = append(vb, lowerByte(b[i]))
			i++
		}
	}
	if b[i] == '>' {
		return string(nb), "", i
	}
	for i < len(b) && !isPrescanSpace(b[i]) && b[i] != '>' {
		vb = append(vb, lowerByte(b[i]))
		i++
	}
	if i >= len(b) {
		return "", "", i
	}
	return string(nb), string(vb), i
}

func lowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 32
	}
	return c
}

// charsetFromContent is "extracting a character encoding from a meta
// element".
func charsetFromContent(s string) (string, bool) {
	i := 0
	for {
		j := strings.Index(strings.ToLower(s[i:]), "charset")
		if j < 0 {
			return "", false
		}
		i += j + 7
		k := i
		for k < len(s) && isPrescanSpace(s[k]) {
			k++
		}
		if k < len(s) && s[k] == '=' {
			i = k + 1
			break
		}
	}
	for i < len(s) && isPrescanSpace(s[i]) {
		i++
	}
	if i >= len(s) {
		return "", false
	}
	if q := s[i]; q == '"' || q == '\'' {
		end := strings.IndexByte(s[i+1:], q)
		if end < 0 {
			return "", false
		}
		return s[i+1 : i+1+end], true
	}
	end := i
	for end < len(s) && !isPrescanSpace(s[end]) && s[end] != ';' {
		end++
	}
	return s[i:end], true
}
