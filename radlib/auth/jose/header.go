package jose

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
)

// Header is a JOSE header: the registered members of JWS and JWE headers,
// plus any others in Extra.
type Header struct {
	Algorithm   string // alg
	KeyID       string // kid
	Type        string // typ
	ContentType string // cty
	JWK         *Key   // jwk
	JWKSetURL   string // jku
	X5U         string // x5u
	X5C         []*x509.Certificate
	X5T         []byte   // x5t
	X5TS256     []byte   // x5t#S256
	Critical    []string // crit

	// JWE members.
	Encryption  string // enc
	Compression string // zip
	EPK         *Key   // epk
	APU, APV    []byte // apu, apv
	IV, Tag     []byte // iv, tag (AES GCM key wrapping)
	P2S         []byte // p2s
	P2C         int    // p2c

	// B64 is the RFC 7797 "b64" member; nil means absent (true).
	B64 *bool

	// Extra holds all other members as raw JSON.
	Extra map[string]json.RawMessage
}

// Get decodes the member name into v, for members kept in Extra.
func (h *Header) Get(name string, v any) error {
	raw, ok := h.Extra[name]
	if !ok {
		return fmt.Errorf("jose: header has no %q", name)
	}
	return json.Unmarshal(raw, v)
}

// Set stores a member in Extra.
func (h *Header) Set(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if h.Extra == nil {
		h.Extra = map[string]json.RawMessage{}
	}
	h.Extra[name] = b
	return nil
}

type rawHeader map[string]json.RawMessage

// raw converts h to raw members.
func (h *Header) raw() (rawHeader, error) {
	r := rawHeader{}
	if h == nil {
		return r, nil
	}
	for n, v := range h.Extra {
		r[n] = v
	}
	put := func(name string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		r[name] = b
		return nil
	}
	var err error
	str := func(name, v string) {
		if v != "" && err == nil {
			err = put(name, v)
		}
	}
	bin := func(name string, v []byte) {
		if v != nil && err == nil {
			err = put(name, b64Encode(v))
		}
	}
	str("alg", h.Algorithm)
	str("kid", h.KeyID)
	str("typ", h.Type)
	str("cty", h.ContentType)
	str("jku", h.JWKSetURL)
	str("x5u", h.X5U)
	str("enc", h.Encryption)
	str("zip", h.Compression)
	bin("x5t", h.X5T)
	bin("x5t#S256", h.X5TS256)
	bin("apu", h.APU)
	bin("apv", h.APV)
	bin("iv", h.IV)
	bin("tag", h.Tag)
	bin("p2s", h.P2S)
	if err != nil {
		return nil, err
	}
	if h.JWK != nil {
		pub := h.JWK.Public()
		if pub == nil {
			return nil, errors.New(`jose: the "jwk" header takes a public key, not a symmetric one`)
		}
		m, err := pub.members(false)
		if err != nil {
			return nil, err
		}
		if err := put("jwk", m); err != nil {
			return nil, err
		}
	}
	if h.EPK != nil {
		m, err := h.EPK.members(false)
		if err != nil {
			return nil, err
		}
		if err := put("epk", m); err != nil {
			return nil, err
		}
	}
	if len(h.X5C) > 0 {
		var c []string
		for _, cert := range h.X5C {
			c = append(c, base64.StdEncoding.EncodeToString(cert.Raw))
		}
		if err := put("x5c", c); err != nil {
			return nil, err
		}
	}
	if h.Critical != nil {
		if err := put("crit", h.Critical); err != nil {
			return nil, err
		}
	}
	if h.P2C != 0 {
		if err := put("p2c", h.P2C); err != nil {
			return nil, err
		}
	}
	if h.B64 != nil {
		if err := put("b64", *h.B64); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// decode converts raw members to a Header.
func (r rawHeader) decode() (*Header, error) {
	h := &Header{}
	known := map[string]bool{}
	str := func(name string, dst *string) error {
		known[name] = true
		raw, ok := r[name]
		if !ok {
			return nil
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			return fmt.Errorf("jose: header %q is not a string", name)
		}
		return nil
	}
	bin := func(name string, dst *[]byte) error {
		var s string
		if err := str(name, &s); err != nil {
			return err
		}
		if _, ok := r[name]; !ok {
			return nil
		}
		b, err := b64Decode(s)
		if err != nil {
			return fmt.Errorf("jose: header %q: %w", name, err)
		}
		*dst = b
		return nil
	}
	for _, f := range []struct {
		n string
		p *string
	}{
		{"alg", &h.Algorithm}, {"kid", &h.KeyID}, {"typ", &h.Type},
		{"cty", &h.ContentType}, {"jku", &h.JWKSetURL}, {"x5u", &h.X5U},
		{"enc", &h.Encryption}, {"zip", &h.Compression},
	} {
		if err := str(f.n, f.p); err != nil {
			return nil, err
		}
	}
	for _, f := range []struct {
		n string
		p *[]byte
	}{
		{"x5t", &h.X5T}, {"x5t#S256", &h.X5TS256}, {"apu", &h.APU},
		{"apv", &h.APV}, {"iv", &h.IV}, {"tag", &h.Tag}, {"p2s", &h.P2S},
	} {
		if err := bin(f.n, f.p); err != nil {
			return nil, err
		}
	}
	known["jwk"], known["epk"], known["x5c"], known["crit"], known["p2c"], known["b64"] = true, true, true, true, true, true
	var err error
	if raw, ok := r["jwk"]; ok {
		if h.JWK, err = ParseKey(raw); err != nil {
			return nil, fmt.Errorf("jose: header jwk: %w", err)
		}
		if h.JWK.Type() == "oct" || h.JWK.IsPrivate() {
			return nil, errors.New("jose: header jwk must be a public key")
		}
	}
	if raw, ok := r["epk"]; ok {
		if h.EPK, err = ParseKey(raw); err != nil {
			return nil, fmt.Errorf("jose: header epk: %w", err)
		}
		if h.EPK.Type() == "oct" || h.EPK.IsPrivate() {
			return nil, errors.New("jose: header epk must be a public key")
		}
	}
	if raw, ok := r["x5c"]; ok {
		var list []string
		if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 {
			return nil, errors.New(`jose: header "x5c" is not a non-empty array of strings`)
		}
		for _, s := range list {
			der, err := base64.StdEncoding.Strict().DecodeString(s)
			if err != nil {
				return nil, errors.New(`jose: header "x5c" entry is not base64`)
			}
			c, err := x509.ParseCertificate(der)
			if err != nil {
				return nil, fmt.Errorf("jose: header x5c: %v", err)
			}
			h.X5C = append(h.X5C, c)
		}
	}
	if raw, ok := r["crit"]; ok {
		if err := json.Unmarshal(raw, &h.Critical); err != nil || len(h.Critical) == 0 {
			return nil, errors.New(`jose: header "crit" is not a non-empty array of strings`)
		}
	}
	if raw, ok := r["p2c"]; ok {
		if err := json.Unmarshal(raw, &h.P2C); err != nil || h.P2C < 1 {
			return nil, errors.New(`jose: header "p2c" is not a positive integer`)
		}
	}
	if raw, ok := r["b64"]; ok {
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, errors.New(`jose: header "b64" is not a boolean`)
		}
		h.B64 = &b
	}
	for n, v := range r {
		if !known[n] {
			if h.Extra == nil {
				h.Extra = map[string]json.RawMessage{}
			}
			h.Extra[n] = v
		}
	}
	return h, nil
}

// mergeHeaders joins header parts whose member names must be disjoint
// (RFC 7515 section 7.2.1, RFC 7516 section 7.2.1).
func mergeHeaders(parts ...rawHeader) (rawHeader, error) {
	out := rawHeader{}
	for _, p := range parts {
		for n, v := range p {
			if _, dup := out[n]; dup {
				return nil, fmt.Errorf("jose: header member %q appears in more than one header", n)
			}
			out[n] = v
		}
	}
	return out, nil
}

// parseProtected decodes a base64url protected header.
func parseProtected(s string) (rawHeader, error) {
	if s == "" {
		return rawHeader{}, nil
	}
	b, err := b64Decode(s)
	if err != nil {
		return nil, fmt.Errorf("jose: protected header: %w", err)
	}
	m, err := parseObject(b)
	if err != nil {
		return nil, fmt.Errorf("jose: protected header: %w", err)
	}
	return rawHeader(m), nil
}

// checkCritical applies the "crit" rules of RFC 7515 section 4.1.11:
// crit must be protected, must not list registered names, and every listed
// extension must be understood and present.
func checkCritical(protected, all rawHeader, understood []string, registered map[string]bool) error {
	if _, ok := all["crit"]; !ok {
		return nil
	}
	raw, ok := protected["crit"]
	if !ok {
		return errors.New(`jose: "crit" must be in the protected header`)
	}
	var crit []string
	if err := json.Unmarshal(raw, &crit); err != nil || len(crit) == 0 {
		return errors.New(`jose: "crit" is not a non-empty array of strings`)
	}
	seen := map[string]bool{}
	for _, c := range crit {
		if seen[c] {
			return fmt.Errorf("jose: crit lists %q twice", c)
		}
		seen[c] = true
		if registered[c] {
			return fmt.Errorf("jose: crit lists registered header %q", c)
		}
		ok := false
		for _, u := range understood {
			if u == c {
				ok = true
			}
		}
		if !ok {
			return fmt.Errorf("jose: critical header extension %q not understood", c)
		}
		if _, present := all[c]; !present {
			return fmt.Errorf("jose: critical header %q is missing", c)
		}
	}
	return nil
}

var jwsRegistered = map[string]bool{
	"alg": true, "jku": true, "jwk": true, "kid": true, "x5u": true, "x5c": true,
	"x5t": true, "x5t#S256": true, "typ": true, "cty": true, "crit": true,
}

var jweRegistered = map[string]bool{
	"alg": true, "enc": true, "zip": true, "jku": true, "jwk": true, "kid": true,
	"x5u": true, "x5c": true, "x5t": true, "x5t#S256": true, "typ": true,
	"cty": true, "crit": true, "epk": true, "apu": true, "apv": true,
	"iv": true, "tag": true, "p2s": true, "p2c": true,
}
