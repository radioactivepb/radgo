package jose

import (
	"encoding/base64"
	"errors"
	"strings"
)

var b64 = base64.RawURLEncoding

func b64Encode(b []byte) string { return b64.EncodeToString(b) }

// b64Decode decodes unpadded base64url strictly: padding, whitespace and
// the standard alphabet are rejected.
func b64Decode(s string) ([]byte, error) {
	if strings.ContainsAny(s, "=+/ \t\r\n") {
		return nil, errors.New("jose: invalid base64url")
	}
	b, err := b64.Strict().DecodeString(s)
	if err != nil {
		return nil, errors.New("jose: invalid base64url")
	}
	return b, nil
}
