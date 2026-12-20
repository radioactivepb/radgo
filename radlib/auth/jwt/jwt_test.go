package jwt

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/jose"
)

// RFC 7519 section 3.1, signed with the RFC 7515 appendix A.1 key.
func TestRFC7519Example(t *testing.T) {
	key, err := jose.ParseKey([]byte(`{"kty":"oct","k":"AyM1SysPpbyDfgZld3umj1qzKObwVMkoqQ-EstJQLr_T-1qS0gZH75aKtMN3Yj0iPS4hcgUuTwjAzZr1Z9CAow"}`))
	if err != nil {
		t.Fatal(err)
	}
	tok := "eyJ0eXAiOiJKV1QiLA0KICJhbGciOiJIUzI1NiJ9.eyJpc3MiOiJqb2UiLA0KICJleHAiOjEzMDA4MTkzODAsDQogImh0dHA6Ly9leGFtcGxlLmNvbS9pc19yb290Ijp0cnVlfQ.dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	var c struct {
		Claims
		Root bool `json:"http://example.com/is_root"`
	}
	p := &Parser{Algorithms: []string{jose.HS256}, Key: key, Issuer: "joe", Type: "JWT",
		Now: func() time.Time { return time.Unix(1300819379, 0) }}
	tk, err := p.Parse(tok, &c)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Root || c.Issuer != "joe" || c.ExpiresAt.Unix() != 1300819380 || tk.Header.Type != "JWT" {
		t.Fatalf("%+v", c)
	}
	p.Now = func() time.Time { return time.Unix(1300819380, 0) }
	if _, err := p.Parse(tok, nil); !errors.Is(err, ErrExpired) {
		t.Fatalf("got %v", err)
	}
	p.Leeway = time.Minute
	if _, err := p.Parse(tok, nil); err != nil {
		t.Fatal(err)
	}
}

func TestClaims(t *testing.T) {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Unix(1_800_000_000, 0)
	c := Claims{Issuer: "https://issuer.example", Subject: "u1", Audience: Audience{"app"},
		ExpiresAt: NewNumericDate(now.Add(time.Hour)), NotBefore: NewNumericDate(now), IssuedAt: NewNumericDate(now), ID: "j1"}
	tok, err := Sign(c, jose.ES256, priv, &SignOptions{Type: "at+jwt"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(tok, `"aud":[`) {
		t.Fatal("single audience as array")
	}
	base := func() *Parser {
		return &Parser{Algorithms: []string{jose.ES256}, Key: &priv.PublicKey, Issuer: "https://issuer.example",
			Audience: "app", Subject: "u1", Type: "application/at+jwt", RequireExpiry: true, MaxAge: 2 * time.Hour,
			Now: func() time.Time { return now.Add(time.Minute) }}
	}
	if _, err := base().Parse(tok, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mod  func(*Parser)
		want error
	}{
		{func(p *Parser) { p.Issuer = "other" }, ErrIssuer},
		{func(p *Parser) { p.Audience = "other" }, ErrAudience},
		{func(p *Parser) { p.Subject = "u2" }, ErrSubject},
		{func(p *Parser) { p.Type = "JWT" }, ErrType},
		{func(p *Parser) { p.Now = func() time.Time { return now.Add(-time.Second) } }, ErrNotYetValid},
		{func(p *Parser) { p.Now = func() time.Time { return now.Add(2 * time.Hour) } }, ErrExpired},
		{func(p *Parser) { p.MaxAge = time.Second }, ErrTooOld},
		{func(p *Parser) { p.Required = []string{"nonce"} }, ErrMissingClaim},
	} {
		p := base()
		tc.mod(p)
		if _, err := p.Parse(tok, nil); !errors.Is(err, tc.want) {
			t.Errorf("got %v, want %v", err, tc.want)
		}
	}
	// iat in the future.
	f, _ := Sign(Claims{IssuedAt: NewNumericDate(now.Add(time.Hour))}, jose.ES256, priv, nil)
	if _, err := (&Parser{Algorithms: []string{jose.ES256}, Key: priv, Now: func() time.Time { return now }}).Parse(f, nil); !errors.Is(err, ErrIssuedInFuture) {
		t.Fatalf("got %v", err)
	}
}

func TestNested(t *testing.T) {
	sig, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	enc, _ := rsa.GenerateKey(rand.Reader, 2048)
	tok, err := SignAndEncrypt(map[string]any{"sub": "nested"}, jose.ES256, sig, nil,
		EncryptOptions{Algorithm: jose.RSA_OAEP_256, Encryption: jose.A256GCM, Key: &enc.PublicKey})
	if err != nil {
		t.Fatal(err)
	}
	p := &Parser{Algorithms: []string{jose.ES256}, Key: &sig.PublicKey, DecryptionKey: enc, KeyAlgorithms: []string{jose.RSA_OAEP_256}}
	tk, err := p.Parse(tok, nil)
	if err != nil || tk.Claims.Subject != "nested" || tk.EncryptionHeader.ContentType != "JWT" {
		t.Fatal(tk, err)
	}
	// Encrypted-only claims need an explicit opt-in.
	eo, _ := jose.EncryptCompact([]byte(`{"sub":"x"}`), jose.RSA_OAEP_256, jose.A256GCM, &enc.PublicKey, nil)
	if _, err := p.Parse(eo, nil); err == nil {
		t.Fatal("unsigned encrypted token accepted")
	}
	p.AllowEncryptedOnly = true
	if _, err := p.Parse(eo, nil); err != nil {
		t.Fatal(err)
	}
}

func TestMalformed(t *testing.T) {
	k := make([]byte, 32)
	p := &Parser{Algorithms: []string{jose.HS256}, Key: k}
	dup, _ := jose.SignCompact([]byte(`{"sub":"a","sub":"b"}`), jose.HS256, k, nil)
	arr, _ := jose.SignCompact([]byte(`[1]`), jose.HS256, k, nil)
	str, _ := jose.SignCompact([]byte(`{"exp":"1"}`), jose.HS256, k, nil)
	aud, _ := jose.SignCompact([]byte(`{"aud":["a","b"],"exp":1.5e10}`), jose.HS256, k, nil)
	for _, tok := range []string{dup, arr, str, "a.b", "", "a.b.c.d"} {
		if _, err := p.Parse(tok, nil); err == nil {
			t.Errorf("accepted %q", tok)
		}
	}
	tk, err := p.Parse(aud, nil)
	if err != nil || !tk.Claims.Audience.Contains("b") {
		t.Fatal(err)
	}
	h, err := ParseUnverified(aud, nil)
	if err != nil || h.Algorithm != jose.HS256 {
		t.Fatal(err)
	}
}

// TestClaimNameCase checks that a member whose name differs from a
// registered claim only in case cannot stand in for it. encoding/json
// matches names case-insensitively (with Unicode folding, so "ſ" matches
// "s" and the Kelvin sign matches "k"), so "EXP" would otherwise override
// "exp" in both Token.Claims and the caller's struct.
func TestClaimNameCase(t *testing.T) {
	k := make([]byte, 32)
	now := time.Unix(1_800_000_000, 0)
	p := &Parser{Algorithms: []string{jose.HS256}, Key: k, Issuer: "good", Now: func() time.Time { return now }}
	sign := func(payload string) string {
		tok, err := jose.SignCompact([]byte(payload), jose.HS256, k, nil)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	bad := []string{
		`{"iss":"good","exp":1700000000,"EXP":1900000000}`,
		`{"iss":"good","exp":1900000000,"Exp":1700000000}`,
		`{"iss":"good","ISS":"evil"}`,
		`{"Iss":"good"}`,
		`{"iss":"good","aud":"a","AUD":"b"}`,
		`{"iss":"good","nbf":1900000000,"nBf":1}`,
		`{"iss":"good","iſs":"evil"}`,                   // U+017F folds to s
		`{"iss":"good","sub":"a","SUB":"b"}`,            // shadowing sub
		`{"iss":"good","jti":"a","JTI":"b"}`,            // shadowing jti
		`{"iss":"good","iat":1800000000,"IAT":1}`,       // shadowing iat
		`{"iss":"good","scope":"read","SCOPE":"admin"}`, // private claims fold together too
		`{"iss":"good","\u212aid":"x","kid":"y"}`,       // Kelvin sign folds to k
	}
	for _, pl := range bad {
		var dst struct {
			Claims
			Scope string `json:"scope"`
		}
		if tk, err := p.Parse(sign(pl), &dst); err == nil {
			t.Errorf("accepted %s: claims %+v dst %+v", pl, tk.Claims, dst)
		}
		if _, err := ParseUnverified(sign(pl), &dst); err == nil {
			t.Errorf("ParseUnverified accepted %s", pl)
		}
	}
	// Names that only share a prefix, or other private claims, are fine.
	ok := `{"iss":"good","exp":1900000000,"expires":"x","Scope":"r","http://example.com/EXP":1}`
	var dst struct {
		Claims
		Scope string `json:"scope"`
	}
	tk, err := p.Parse(sign(ok), &dst)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Claims.ExpiresAt.Unix() != 1900000000 || dst.ExpiresAt.Unix() != 1900000000 || dst.Scope != "r" {
		t.Fatalf("%+v %+v", tk.Claims, dst)
	}
}

// TestRequiredNull checks that a claim whose value is null counts as
// missing for Required (security audit F6): {"exp": null} used to
// satisfy Required: ["exp"] while ExpiresAt stayed nil.
func TestRequiredNull(t *testing.T) {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tok, err := Sign(map[string]any{"exp": nil, "nonce": nil, "sid": "s1", "zero": 0, "empty": ""}, jose.ES256, priv, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		required []string
		want     error
	}{
		{[]string{"exp"}, ErrMissingClaim},
		{[]string{"nonce"}, ErrMissingClaim},
		{[]string{"sid", "zero", "empty"}, nil}, // present, whatever the value
		{nil, nil},
	} {
		p := &Parser{Algorithms: []string{jose.ES256}, Key: &priv.PublicKey, Required: tc.required}
		if _, err := p.Parse(tok, nil); !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Errorf("Required %v: err %v, want %v", tc.required, err, tc.want)
		}
	}
}
