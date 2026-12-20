package jwt

import (
	"errors"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/auth/jose"
)

// Parse's documented errors: a bad signature or tag matches
// jose.ErrVerification.
func TestParseVerificationError(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	tok, err := Sign(Claims{Subject: "a"}, jose.HS256, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	bad := tok[:len(tok)-2] + strings.Map(func(r rune) rune {
		if r == 'A' {
			return 'B'
		}
		return 'A'
	}, tok[len(tok)-2:])
	p := &Parser{Algorithms: []string{jose.HS256}, Key: key}
	if _, err := p.Parse(bad, nil); !errors.Is(err, jose.ErrVerification) {
		t.Errorf("bad signature: %v", err)
	}
	ek := make([]byte, 16)
	enc, err := SignAndEncrypt(Claims{Subject: "a"}, jose.HS256, key, nil, EncryptOptions{Algorithm: jose.A128KW, Encryption: jose.A128GCM, Key: ek})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(enc, ".")
	parts[4] = strings.Repeat("A", len(parts[4]))
	p.DecryptionKey, p.KeyAlgorithms = ek, []string{jose.A128KW}
	if _, err := p.Parse(strings.Join(parts, "."), nil); !errors.Is(err, jose.ErrVerification) {
		t.Errorf("bad tag: %v", err)
	}
}
