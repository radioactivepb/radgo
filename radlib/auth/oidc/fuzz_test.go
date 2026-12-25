package oidc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/jose"
	"git.radon.win/radon/radgo/radlib/auth/oauth2"
)

const fuzzIssuer = "https://op.example"

// FuzzDiscover serves arbitrary discovery documents. Discover must not
// panic, must keep the exact issuer, and the Verifier it builds must never
// accept HMAC or "none".
func FuzzDiscover(f *testing.F) {
	f.Add([]byte(`{"issuer":"https://op.example","authorization_endpoint":"https://op.example/auth","token_endpoint":"https://op.example/token","jwks_uri":"https://op.example/jwks","userinfo_endpoint":"https://op.example/userinfo","end_session_endpoint":"https://op.example/logout","id_token_signing_alg_values_supported":["ES256","HS256","none"]}`))
	f.Add([]byte(`{"issuer":"https://op.example","jwks_uri":"https://op.example/jwks","keys":[1,2]}`))
	f.Add([]byte(`{"issuer":"https://op.example/","jwks_uri":""}`))
	f.Add([]byte(`{"issuer":"https://op.example","jwks_uri":"x","id_token_signing_alg_values_supported":"RS256"}`))
	f.Fuzz(func(t *testing.T, body []byte) {
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
		})}
		ctx := context.WithValue(context.Background(), oauth2.HTTPClientKey, client)
		p, err := Discover(ctx, fuzzIssuer)
		if err != nil {
			return
		}
		if p.Issuer != fuzzIssuer || p.JWKSURI == "" || p.Keys == nil || p.Keys.URL != p.JWKSURI {
			t.Fatalf("provider %+v", p)
		}
		v := p.Verifier("client")
		for _, a := range v.Algorithms {
			ok := false
			for _, s := range allSigAlgs {
				ok = ok || a == s
			}
			if !ok {
				t.Fatalf("verifier accepts %q", a)
			}
		}
		p.EndSessionURL(&EndSessionOptions{IDTokenHint: "hint", ClientID: "client", PostLogoutRedirectURL: "https://app.example/", State: "st"})
		p.OAuth2Config("client", "", "https://app.example/cb")
	})
}

type fuzzOP struct {
	key *jose.Key
	alg string
	v   *Verifier
	now time.Time
}

// newFuzzOP returns a provider signing with ES256 or, for speed where the
// algorithm does not matter, HS256.
func newFuzzOP(f *testing.F, hmac bool) *fuzzOP {
	key, alg := newKey("k1"), jose.ES256
	pub := key.Public()
	if hmac {
		key, alg = &jose.Key{Key: make([]byte, 32), KeyID: "k1"}, jose.HS256
		pub = key
	}
	now := time.Unix(1_800_000_000, 0)
	return &fuzzOP{key: key, alg: alg, now: now, v: &Verifier{
		Issuer: fuzzIssuer, ClientID: "client", Algorithms: []string{alg},
		Keys: StaticKeySet(&jose.KeySet{Keys: []*jose.Key{pub}}),
		Now:  func() time.Time { return now },
	}}
}

func (o *fuzzOP) sign(t testing.TB, payload []byte) string {
	tok, err := jose.SignCompact(payload, o.alg, o.key, &jose.Header{Type: "JWT"})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

const fuzzClaims = `{"iss":"https://op.example","sub":"alice","aud":"client","exp":1800003600,"iat":1800000000,"nonce":"n1"}`

// FuzzVerifyMutated checks that Verify never accepts a changed ID token:
// an accepted token is the original, up to surrounding whitespace.
func FuzzVerifyMutated(f *testing.F) {
	o := newFuzzOP(f, false)
	orig := o.sign(f, []byte(fuzzClaims))
	if _, err := o.v.Verify(context.Background(), orig); err != nil {
		f.Fatal(err)
	}
	f.Add(uint16(0), byte(1), uint8(0))
	f.Add(uint16(40), byte('A'), uint8(1))
	f.Add(uint16(100), byte('.'), uint8(2))
	f.Fuzz(func(t *testing.T, pos uint16, val byte, op uint8) {
		b := []byte(orig)
		i := int(pos) % (len(b) + 1)
		switch op % 3 {
		case 0:
			if i == len(b) {
				return
			}
			b[i] ^= val
		case 1:
			b = append(b[:i], append([]byte{val}, b[i:]...)...)
		case 2:
			if i == len(b) {
				return
			}
			b = append(b[:i], b[i+1:]...)
		}
		if _, err := o.v.Verify(context.Background(), string(b)); err == nil && strings.TrimSpace(string(b)) != orig {
			t.Fatalf("mutated token accepted: %q", b)
		}
	})
}

// FuzzVerifyClaims signs arbitrary claims. An accepted ID token must meet
// every check of OpenID Connect Core section 3.1.3.7 when the claims are
// read case-sensitively and as numbers.
func FuzzVerifyClaims(f *testing.F) {
	o := newFuzzOP(f, true)
	f.Add([]byte(fuzzClaims))
	f.Add([]byte(`{"iss":"https://op.example","sub":"alice","aud":["client","b"],"azp":"client","exp":1800003600.5,"iat":1800000000,"auth_time":1799999000,"amr":["pwd"]}`))
	f.Add([]byte(`{"iss":"https://op.example","sub":"alice","aud":"client","exp":1800003600,"iat":1800000000,"NONCE":"x"}`))
	f.Add([]byte(`{"iss":"https://op.example","sub":"alice","aud":"client","exp":1e300,"iat":9.3e18}`))
	f.Add([]byte(`{"iss":"https://op.example","sub":"alice","aud":"client","exp":1800003600,"iat":-1e19}`))
	f.Fuzz(func(t *testing.T, payload []byte) {
		tok := o.sign(t, payload)
		idt, err := o.v.Verify(context.Background(), tok)
		if err != nil {
			return
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(payload, &raw); err != nil {
			t.Fatalf("accepted claims that are not an object: %v", err)
		}
		str := func(name string) string {
			var s string
			if v, ok := raw[name]; ok {
				if err := json.Unmarshal(v, &s); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
			}
			return s
		}
		num := func(name string) (float64, bool) {
			v, ok := raw[name]
			if !ok {
				return 0, false
			}
			var n float64
			if err := json.Unmarshal(v, &n); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return n, true
		}
		if str("iss") != fuzzIssuer || idt.Issuer != fuzzIssuer {
			t.Fatalf("iss %q", str("iss"))
		}
		if s := str("sub"); s == "" || s != idt.Subject {
			t.Fatalf("sub %q, token %q", s, idt.Subject)
		}
		if str("nonce") != idt.Nonce || str("azp") != idt.AuthorizedParty {
			t.Fatalf("nonce/azp %q %q, token %q %q", str("nonce"), str("azp"), idt.Nonce, idt.AuthorizedParty)
		}
		found := false
		for _, a := range idt.Audience {
			found = found || a == "client"
		}
		if !found {
			t.Fatalf("aud %q", idt.Audience)
		}
		now := float64(o.now.Unix())
		leeway := time.Minute.Seconds()
		exp, ok := num("exp")
		if !ok || !(exp > now-leeway) {
			t.Fatalf("accepted exp %v at %v", exp, now)
		}
		iat, ok := num("iat")
		if !ok || iat > now+leeway {
			t.Fatalf("accepted iat %v at %v", iat, now)
		}
		if !idt.Expiry.After(o.now.Add(-time.Minute)) || idt.IssuedAt.After(o.now.Add(time.Minute)) {
			t.Fatalf("Expiry %v IssuedAt %v at %v", idt.Expiry, idt.IssuedAt, o.now)
		}
		if at, ok := num("auth_time"); ok != !idt.AuthTime.IsZero() && at != 0 {
			t.Fatalf("auth_time %v, token %v", at, idt.AuthTime)
		}
		idt.VerifyAccessToken("at")
		idt.VerifyCode("code")
	})
}
