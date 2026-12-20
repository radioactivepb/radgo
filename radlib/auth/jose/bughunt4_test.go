package jose

import (
	"crypto/rand"
	"encoding/json"
	"math/big"
	"testing"
)

// TestB4HugeRSAModulusJWK: a JWK RSA modulus over 16384 bits is rejected,
// so verifying with an attacker-supplied "jwk" header stays cheap (#301).
func TestB4HugeRSAModulusJWK(t *testing.T) {
	for _, bits := range []int{16385, 65536, 262144} {
		n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), uint(bits)))
		n.SetBit(n, bits-1, 1)
		n.SetBit(n, 0, 1)
		jwk, _ := json.Marshal(map[string]string{"kty": "RSA", "n": b64Encode(n.Bytes()), "e": "AQAB"})
		if _, err := ParseKey(jwk); err == nil {
			t.Errorf("%d-bit modulus: ParseKey accepted it", bits)
		}
		hdr, _ := json.Marshal(map[string]json.RawMessage{"alg": json.RawMessage(`"RS256"`), "jwk": jwk})
		sig := make([]byte, len(n.Bytes()))
		sig[len(sig)-1] = 2
		tok := b64Encode(hdr) + "." + b64Encode([]byte("{}")) + "." + b64Encode(sig)
		if j, err := ParseJWS([]byte(tok)); err == nil {
			if _, _, err := j.Verify(j.Signatures[0].Protected.JWK, &VerifyOptions{Algorithms: []string{RS256}}); err == nil {
				t.Errorf("%d-bit modulus: Verify succeeded", bits)
			}
		}
	}
}
