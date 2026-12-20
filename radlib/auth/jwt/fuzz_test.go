package jwt

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/auth/jose"
)

// fuzzKey is the RFC 7515 appendix A.1 HMAC key, as in TestRFC7519Example.
const fuzzKey = `{"kty":"oct","k":"AyM1SysPpbyDfgZld3umj1qzKObwVMkoqQ-EstJQLr_T-1qS0gZH75aKtMN3Yj0iPS4hcgUuTwjAzZr1Z9CAow"}`

// rfcToken is the RFC 7519 section 3.1 token.
const rfcToken = "eyJ0eXAiOiJKV1QiLA0KICJhbGciOiJIUzI1NiJ9.eyJpc3MiOiJqb2UiLA0KICJleHAiOjEzMDA4MTkzODAsDQogImh0dHA6Ly9leGFtcGxlLmNvbS9pc19yb290Ijp0cnVlfQ.dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"

func fuzzParser(t testing.TB) *Parser {
	key, err := jose.ParseKey([]byte(fuzzKey))
	if err != nil {
		t.Fatal(err)
	}
	return &Parser{Algorithms: []string{jose.HS256}, Key: key,
		Now: func() time.Time { return time.Unix(1300819379, 0) }}
}

// FuzzParseMutated checks that Parse never accepts a signed token that was
// changed: any accepted token has the same three decoded segments as the
// original (surrounding whitespace is trimmed by design).
func FuzzParseMutated(f *testing.F) {
	f.Add(uint16(0), byte(1), uint8(0))
	f.Add(uint16(10), byte('A'), uint8(1))
	f.Add(uint16(200), byte('.'), uint8(2))
	f.Add(uint16(len(rfcToken)-1), byte(1), uint8(0))
	f.Fuzz(func(t *testing.T, pos uint16, v byte, op uint8) {
		p := fuzzParser(t)
		b := []byte(rfcToken)
		i := int(pos) % (len(b) + 1)
		switch op % 3 {
		case 0: // xor a byte
			if i == len(b) {
				return
			}
			b[i] ^= v
		case 1: // insert a byte
			b = append(b[:i], append([]byte{v}, b[i:]...)...)
		case 2: // delete a byte
			if i == len(b) {
				return
			}
			b = append(b[:i], b[i+1:]...)
		}
		tok := string(b)
		if _, err := p.Parse(tok, nil); err != nil {
			return
		}
		if strings.TrimSpace(tok) != rfcToken {
			t.Fatalf("mutated token accepted: %q", tok)
		}
	})
}

// FuzzParseClaims signs arbitrary claims and checks that an accepted claim
// set agrees with a case-sensitive reading of the JSON: no other member
// can stand in for a registered claim, and the time checks hold.
func FuzzParseClaims(f *testing.F) {
	f.Add([]byte(`{"iss":"joe","exp":1300819380,"http://example.com/is_root":true}`))
	f.Add([]byte(`{"sub":"a","sub":"b"}`))
	f.Add([]byte(`{"exp":"1"}`))
	f.Add([]byte(`{"aud":["a","b"],"exp":1.5e10}`))
	f.Add([]byte(`{"exp":1,"EXP":1e10}`))
	f.Add([]byte(`{"iſs":"x","nbf":-62135596800,"iat":253402300799}`))
	f.Add([]byte(`[1]`))
	f.Fuzz(func(t *testing.T, payload []byte) {
		p := fuzzParser(t)
		key := p.Key
		tok, err := jose.SignCompact(payload, jose.HS256, key, nil)
		if err != nil {
			return
		}
		var dst map[string]any
		tk, err := p.Parse(tok, &dst)
		if _, uerr := ParseUnverified(tok, nil); uerr != nil {
			t.Fatalf("ParseUnverified of a signed token: %v", uerr)
		}
		if err != nil {
			return
		}
		if !bytes.Equal(tk.Raw, payload) {
			t.Fatalf("Raw %q, signed %q", tk.Raw, payload)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(payload, &raw); err != nil {
			t.Fatalf("accepted claims that are not an object: %v", err)
		}
		want := func(name string, dst any) bool {
			v, ok := raw[name]
			if !ok {
				return false
			}
			if err := json.Unmarshal(v, dst); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return true
		}
		for _, c := range []struct{ name, got string }{
			{"iss", tk.Claims.Issuer}, {"sub", tk.Claims.Subject}, {"jti", tk.Claims.ID},
		} {
			var s string
			if want(c.name, &s); s != c.got {
				t.Fatalf("%s %q, claims %q", c.name, s, c.got)
			}
		}
		var aud Audience
		if want("aud", &aud); len(aud) != len(tk.Claims.Audience) || strings.Join(aud, "\x00") != strings.Join(tk.Claims.Audience, "\x00") {
			t.Fatalf("aud %q, claims %q", aud, tk.Claims.Audience)
		}
		now := p.Now()
		for _, c := range []struct {
			name string
			got  *NumericDate
		}{{"exp", tk.Claims.ExpiresAt}, {"nbf", tk.Claims.NotBefore}, {"iat", tk.Claims.IssuedAt}} {
			var d *NumericDate
			want(c.name, &d)
			if (d == nil) != (c.got == nil) || d != nil && !d.Equal(c.got.Time) {
				t.Fatalf("%s %v, claims %v", c.name, d, c.got)
			}
		}
		if e := tk.Claims.ExpiresAt; e != nil && !now.Before(e.Time) {
			t.Fatalf("expired token accepted: exp %v", e)
		}
		if n := tk.Claims.NotBefore; n != nil && now.Before(n.Time) {
			t.Fatalf("token accepted before nbf %v", n)
		}
		if i := tk.Claims.IssuedAt; i != nil && now.Before(i.Time) {
			t.Fatalf("token accepted with iat in the future %v", i)
		}
	})
}

// FuzzParseToken feeds arbitrary strings to Parse (signed and encrypted
// forms) and ParseUnverified: they must not panic, and Parse must accept
// only what verifies under the key.
func FuzzParseToken(f *testing.F) {
	f.Add(rfcToken)
	f.Add("eyJhbGciOiJub25lIn0.eyJzdWIiOiJ4In0.")
	f.Add("eyJhbGciOiJBMTI4S1ciLCJlbmMiOiJBMTI4R0NNIn0.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAA.AA.AAAAAAAAAAAAAAAAAAAAAA")
	f.Add("a.b")
	f.Add("a.b.c.d")
	f.Fuzz(func(t *testing.T, tok string) {
		p := fuzzParser(t)
		p.DecryptionKey = make([]byte, 16)
		p.KeyAlgorithms = []string{jose.A128KW, jose.Direct}
		if tk, err := p.Parse(tok, nil); err == nil {
			// Re-verify independently: the signed form must verify under
			// the key with HS256.
			if strings.Count(strings.TrimSpace(tok), ".") == 2 {
				if _, _, err := jose.VerifyCompact(strings.TrimSpace(tok), p.Key, jose.HS256); err != nil {
					t.Fatalf("accepted a token that does not verify: %v", err)
				}
			}
			if tk.Header == nil {
				t.Fatal("accepted token without header")
			}
		}
		var m map[string]any
		ParseUnverified(tok, &m)
	})
}
