package css

import (
	"bytes"

	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// DecodeStylesheet decodes a stylesheet's bytes (CSS Syntax 3.2). A
// byte order mark wins; otherwise the fallback is the protocol encoding
// label (such as a Content-Type charset), then an exact
// `@charset "label";` at the very start, then the environment encoding
// label (the referring document's encoding), then UTF-8. Empty or
// unknown labels are ignored. It returns the text and the encoding used.
func DecodeStylesheet(b []byte, protocolEncoding, environmentEncoding string) (string, *textenc.Encoding) {
	return textenc.Decode(b, fallbackEncoding(b, protocolEncoding, environmentEncoding))
}

func fallbackEncoding(b []byte, protocol, environment string) *textenc.Encoding {
	if e := textenc.Lookup(protocol); e != nil {
		return e
	}
	if label, ok := charsetLabel(b); ok {
		if e := textenc.Lookup(label); e != nil {
			if n := e.Name(); n == "UTF-16BE" || n == "UTF-16LE" {
				return textenc.UTF8
			}
			return e
		}
	}
	if e := textenc.Lookup(environment); e != nil {
		return e
	}
	return textenc.UTF8
}

// charsetLabel matches the byte pattern `@charset "XX*";` within the
// first 1024 bytes, where each X is 0x01-0x21 or 0x23-0x7F.
func charsetLabel(b []byte) (string, bool) {
	const prefix = `@charset "`
	if len(b) > 1024 {
		b = b[:1024]
	}
	if !bytes.HasPrefix(b, []byte(prefix)) {
		return "", false
	}
	rest := b[len(prefix):]
	for i, c := range rest {
		if c == '"' {
			if i+1 < len(rest) && rest[i+1] == ';' {
				return string(rest[:i]), true
			}
			return "", false
		}
		if c == 0 || c > 0x7F {
			return "", false
		}
	}
	return "", false
}

// ParseStylesheetBytes decodes b with [DecodeStylesheet] and parses the
// result with [ParseStylesheet].
func ParseStylesheetBytes(b []byte, protocolEncoding, environmentEncoding string) ([]*Rule, *textenc.Encoding) {
	s, enc := DecodeStylesheet(b, protocolEncoding, environmentEncoding)
	return ParseStylesheet(s), enc
}
