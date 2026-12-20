// Package dataurl decodes data: URLs with the Fetch Standard's data: URL
// processor, and implements forgiving-base64 (the Infra Standard's
// base64 used by data: URLs and atob).
//
// # Quick start
//
//	d, err := dataurl.Parse("data:text/plain;base64,aGk=")
//	if err != nil {
//		panic(err)
//	}
//	fmt.Println(d.MIMEType, string(d.Body)) // text/plain hi
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package dataurl

import (
	"encoding/base64"
	"errors"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/mimesniff"
	"git.radon.win/radon/radgo/radlib/net/url"
)

// ErrInvalid is returned for input that is not a valid data: URL.
var ErrInvalid = errors.New("dataurl: invalid data: URL")

// Data is a decoded data: URL.
type Data struct {
	MIMEType *mimesniff.MIMEType
	Body     []byte
}

// Parse parses s as a URL and decodes it.
func Parse(s string) (*Data, error) {
	u, err := url.Parse(s)
	if err != nil {
		return nil, ErrInvalid
	}
	return Decode(u)
}

func isASCIIWhitespace(c byte) bool {
	return c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' '
}

func trimASCIIWhitespace(s string) string {
	for len(s) > 0 && isASCIIWhitespace(s[0]) {
		s = s[1:]
	}
	for len(s) > 0 && isASCIIWhitespace(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	return s
}

// Decode runs the data: URL processor (Fetch Standard 4.2.1) on a parsed
// URL.
func Decode(u *url.URL) (*Data, error) {
	if u.Scheme != "data" {
		return nil, ErrInvalid
	}
	input := strings.TrimPrefix(u.StringNoFragment(), "data:")
	comma := strings.IndexByte(input, ',')
	if comma < 0 {
		return nil, ErrInvalid
	}
	mimeType := trimASCIIWhitespace(input[:comma])
	body := url.PercentDecode(input[comma+1:])
	if base, ok := cutBase64(mimeType); ok {
		dec, err := ForgivingBase64Decode(string(body)) // isomorphic decode: bytes are code points < 256
		if err != nil {
			return nil, ErrInvalid
		}
		body = dec
		mimeType = base
	}
	if strings.HasPrefix(mimeType, ";") {
		mimeType = "text/plain" + mimeType
	}
	mt, ok := mimesniff.ParseMIMEType(mimeType)
	if !ok {
		mt, _ = mimesniff.ParseMIMEType("text/plain;charset=US-ASCII")
	}
	return &Data{MIMEType: mt, Body: body}, nil
}

// cutBase64 removes a trailing ";" *" " "base64" (ASCII case-insensitive)
// from a data: URL's MIME type string.
func cutBase64(s string) (string, bool) {
	if len(s) < 6 || !strings.EqualFold(s[len(s)-6:], "base64") {
		return s, false
	}
	rest := s[:len(s)-6]
	rest = strings.TrimRight(rest, " ")
	if !strings.HasSuffix(rest, ";") {
		return s, false
	}
	return rest[:len(rest)-1], true
}

// ErrBase64 is returned by ForgivingBase64Decode for invalid input.
var ErrBase64 = errors.New("dataurl: invalid base64")

// ForgivingBase64Decode implements the Infra Standard's forgiving-base64
// decode: ASCII whitespace is ignored and padding is optional, but
// anything else outside the alphabet is an error. Each byte of s is one
// code point of the input; a caller with a Go string holding non-Latin-1
// text must reject it first.
func ForgivingBase64Decode(s string) ([]byte, error) {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if !isASCIIWhitespace(s[i]) {
			b = append(b, s[i])
		}
	}
	if len(b)%4 == 0 {
		if len(b) > 0 && b[len(b)-1] == '=' {
			b = b[:len(b)-1]
			if len(b) > 0 && b[len(b)-1] == '=' {
				b = b[:len(b)-1]
			}
		}
	}
	if len(b)%4 == 1 {
		return nil, ErrBase64
	}
	for _, c := range b {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/') {
			return nil, ErrBase64
		}
	}
	out := make([]byte, base64.RawStdEncoding.DecodedLen(len(b)))
	n, err := base64.RawStdEncoding.Decode(out, b)
	if err != nil {
		return nil, ErrBase64
	}
	return out[:n], nil
}
