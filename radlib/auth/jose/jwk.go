package jose

import (
	"bytes"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
)

// Key is a JSON Web Key (RFC 7517).
//
// Key holds one of these Go keys:
//
//	*rsa.PublicKey, *rsa.PrivateKey             kty RSA
//	*ecdsa.PublicKey, *ecdsa.PrivateKey         kty EC (P-256, P-384, P-521)
//	ed25519.PublicKey, ed25519.PrivateKey       kty OKP crv Ed25519
//	*ecdh.PublicKey, *ecdh.PrivateKey           kty OKP crv X25519
//	[]byte                                      kty oct
type Key struct {
	Key       any
	KeyID     string   // kid
	Algorithm string   // alg
	Use       string   // use: "sig" or "enc"
	KeyOps    []string // key_ops

	X5U     string              // x5u
	X5C     []*x509.Certificate // x5c; X5C[0]'s public key matches Key
	X5T     []byte              // x5t (SHA-1 of X5C[0])
	X5TS256 []byte              // x5t#S256

	// Extra holds members this package does not interpret. They are kept
	// when a key is marshalled again.
	Extra map[string]json.RawMessage
}

// ErrUnsupportedKey is returned (wrapped) for well-formed keys whose type or
// curve this package cannot use.
var ErrUnsupportedKey = errors.New("jose: unsupported key")

// ParseKey parses a JWK.
func ParseKey(data []byte) (*Key, error) {
	m, err := parseObject(data)
	if err != nil {
		return nil, err
	}
	return keyFromMembers(m)
}

// UnmarshalJSON implements json.Unmarshaler.
func (k *Key) UnmarshalJSON(data []byte) error {
	nk, err := ParseKey(data)
	if err != nil {
		return err
	}
	*k = *nk
	return nil
}

// NewKey wraps a Go key. It reports an error for key types a JWK cannot hold.
func NewKey(key any) (*Key, error) {
	k := &Key{Key: key}
	if _, err := k.kty(); err != nil {
		return nil, err
	}
	return k, nil
}

func (k *Key) kty() (string, error) {
	switch key := k.Key.(type) {
	case *rsa.PublicKey, *rsa.PrivateKey:
		return "RSA", nil
	case *ecdsa.PublicKey:
		if _, err := curveName(key.Curve); err != nil {
			return "", err
		}
		return "EC", nil
	case *ecdsa.PrivateKey:
		if _, err := curveName(key.Curve); err != nil {
			return "", err
		}
		return "EC", nil
	case ed25519.PublicKey, ed25519.PrivateKey:
		return "OKP", nil
	case *ecdh.PublicKey:
		if key.Curve() != ecdh.X25519() {
			return "", fmt.Errorf("%w: ecdh key on curve other than X25519 (use *ecdsa keys for NIST curves)", ErrUnsupportedKey)
		}
		return "OKP", nil
	case *ecdh.PrivateKey:
		if key.Curve() != ecdh.X25519() {
			return "", fmt.Errorf("%w: ecdh key on curve other than X25519 (use *ecdsa keys for NIST curves)", ErrUnsupportedKey)
		}
		return "OKP", nil
	case []byte:
		if len(key) == 0 {
			return "", errors.New("jose: empty symmetric key")
		}
		return "oct", nil
	case nil:
		return "", errors.New("jose: nil key")
	}
	return "", fmt.Errorf("%w: Go type %T", ErrUnsupportedKey, k.Key)
}

// Type returns the JWK "kty" value: "RSA", "EC", "OKP" or "oct".
func (k *Key) Type() string {
	t, _ := k.kty()
	return t
}

// IsPrivate reports whether the key holds private or symmetric material.
func (k *Key) IsPrivate() bool {
	switch k.Key.(type) {
	case *rsa.PrivateKey, *ecdsa.PrivateKey, ed25519.PrivateKey, *ecdh.PrivateKey, []byte:
		return true
	}
	return false
}

// Public returns a copy of k that holds only the public key. For a
// symmetric key it returns nil.
func (k *Key) Public() *Key {
	var pub any
	switch key := k.Key.(type) {
	case *rsa.PrivateKey:
		pub = &key.PublicKey
	case *ecdsa.PrivateKey:
		pub = &key.PublicKey
	case ed25519.PrivateKey:
		pub = key.Public()
	case *ecdh.PrivateKey:
		pub = key.PublicKey()
	case []byte:
		return nil
	default:
		pub = k.Key
	}
	c := *k
	c.Key = pub
	c.KeyOps = append([]string(nil), k.KeyOps...)
	return &c
}

// publicKey returns the crypto public key, or nil for symmetric keys.
func (k *Key) publicKey() crypto.PublicKey {
	p := k.Public()
	if p == nil {
		return nil
	}
	return p.Key
}

// MarshalJSON implements json.Marshaler. Private members are included when
// the key is private; use Public first to publish a key.
func (k *Key) MarshalJSON() ([]byte, error) {
	m, err := k.members(true)
	if err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

func (k *Key) members(private bool) (map[string]any, error) {
	kty, err := k.kty()
	if err != nil {
		return nil, err
	}
	m := map[string]any{}
	for n, v := range k.Extra {
		m[n] = v
	}
	m["kty"] = kty
	if err := k.keyMembers(m, private); err != nil {
		return nil, err
	}
	if k.KeyID != "" {
		m["kid"] = k.KeyID
	}
	if k.Algorithm != "" {
		m["alg"] = k.Algorithm
	}
	if k.Use != "" {
		m["use"] = k.Use
	}
	if len(k.KeyOps) > 0 {
		m["key_ops"] = k.KeyOps
	}
	if k.X5U != "" {
		m["x5u"] = k.X5U
	}
	if len(k.X5C) > 0 {
		var c []string
		for _, cert := range k.X5C {
			c = append(c, base64.StdEncoding.EncodeToString(cert.Raw))
		}
		m["x5c"] = c
	}
	if k.X5T != nil {
		m["x5t"] = b64Encode(k.X5T)
	}
	if k.X5TS256 != nil {
		m["x5t#S256"] = b64Encode(k.X5TS256)
	}
	return m, nil
}

// keyMembers adds the key material members to m.
func (k *Key) keyMembers(m map[string]any, private bool) error {
	switch key := k.Key.(type) {
	case *rsa.PrivateKey:
		rsaPublicMembers(m, &key.PublicKey)
		if private {
			if len(key.Primes) != 2 {
				return fmt.Errorf("%w: multi-prime RSA", ErrUnsupportedKey)
			}
			key.Precompute()
			m["d"] = b64Encode(key.D.Bytes())
			m["p"] = b64Encode(key.Primes[0].Bytes())
			m["q"] = b64Encode(key.Primes[1].Bytes())
			m["dp"] = b64Encode(key.Precomputed.Dp.Bytes())
			m["dq"] = b64Encode(key.Precomputed.Dq.Bytes())
			m["qi"] = b64Encode(key.Precomputed.Qinv.Bytes())
		}
	case *rsa.PublicKey:
		rsaPublicMembers(m, key)
	case *ecdsa.PrivateKey:
		if err := ecPublicMembers(m, &key.PublicKey); err != nil {
			return err
		}
		if private {
			size := (key.Curve.Params().BitSize + 7) / 8
			m["d"] = b64Encode(key.D.FillBytes(make([]byte, size)))
		}
	case *ecdsa.PublicKey:
		return ecPublicMembers(m, key)
	case ed25519.PrivateKey:
		m["crv"] = "Ed25519"
		m["x"] = b64Encode(key.Public().(ed25519.PublicKey))
		if private {
			m["d"] = b64Encode(key.Seed())
		}
	case ed25519.PublicKey:
		m["crv"] = "Ed25519"
		m["x"] = b64Encode(key)
	case *ecdh.PrivateKey:
		m["crv"] = "X25519"
		m["x"] = b64Encode(key.PublicKey().Bytes())
		if private {
			m["d"] = b64Encode(key.Bytes())
		}
	case *ecdh.PublicKey:
		m["crv"] = "X25519"
		m["x"] = b64Encode(key.Bytes())
	case []byte:
		if private {
			m["k"] = b64Encode(key)
		}
	}
	return nil
}

func rsaPublicMembers(m map[string]any, key *rsa.PublicKey) {
	m["n"] = b64Encode(key.N.Bytes())
	m["e"] = b64Encode(big.NewInt(int64(key.E)).Bytes())
}

func ecPublicMembers(m map[string]any, key *ecdsa.PublicKey) error {
	crv, err := curveName(key.Curve)
	if err != nil {
		return err
	}
	size := (key.Curve.Params().BitSize + 7) / 8
	m["crv"] = crv
	m["x"] = b64Encode(key.X.FillBytes(make([]byte, size)))
	m["y"] = b64Encode(key.Y.FillBytes(make([]byte, size)))
	return nil
}

func curveName(c elliptic.Curve) (string, error) {
	switch c {
	case elliptic.P256():
		return "P-256", nil
	case elliptic.P384():
		return "P-384", nil
	case elliptic.P521():
		return "P-521", nil
	}
	return "", fmt.Errorf("%w: curve %s", ErrUnsupportedKey, c.Params().Name)
}

func curveByName(name string) (elliptic.Curve, ecdh.Curve, error) {
	switch name {
	case "P-256":
		return elliptic.P256(), ecdh.P256(), nil
	case "P-384":
		return elliptic.P384(), ecdh.P384(), nil
	case "P-521":
		return elliptic.P521(), ecdh.P521(), nil
	}
	return nil, nil, fmt.Errorf("%w: EC curve %q", ErrUnsupportedKey, name)
}

// Thumbprint returns the RFC 7638 JWK thumbprint with the given hash.
func (k *Key) Thumbprint(h crypto.Hash) ([]byte, error) {
	kty, err := k.kty()
	if err != nil {
		return nil, err
	}
	m := map[string]any{"kty": kty}
	if err := k.keyMembers(m, kty == "oct"); err != nil {
		return nil, err
	}
	// Only the required members take part.
	req := map[string][]string{
		"RSA": {"e", "n"},
		"EC":  {"crv", "x", "y"},
		"OKP": {"crv", "x"},
		"oct": {"k"},
	}[kty]
	t := map[string]any{"kty": kty}
	for _, n := range req {
		t[n] = m[n]
	}
	// encoding/json sorts map keys and adds no whitespace, which is the
	// canonical form RFC 7638 asks for (member values here are plain
	// base64url and ASCII strings, so no escaping differences arise).
	j, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	if !h.Available() {
		return nil, errors.New("jose: thumbprint hash not available")
	}
	hh := h.New()
	hh.Write(j)
	return hh.Sum(nil), nil
}

// ThumbprintURI returns the RFC 9278 JWK thumbprint URI using SHA-256,
// "urn:ietf:params:oauth:jwk-thumbprint:sha-256:<thumbprint>".
func (k *Key) ThumbprintURI() (string, error) {
	t, err := k.Thumbprint(crypto.SHA256)
	if err != nil {
		return "", err
	}
	return "urn:ietf:params:oauth:jwk-thumbprint:sha-256:" + b64Encode(t), nil
}

// KeySet is a JWK Set (RFC 7517 section 5).
type KeySet struct {
	Keys []*Key
}

// ParseKeySet parses a JWK Set. Keys with an unknown "kty", an unsupported
// curve or invalid members are skipped, as RFC 7517 section 5 says; the
// number skipped is returned so callers can log it.
func ParseKeySet(data []byte) (*KeySet, int, error) {
	m, err := parseObject(data)
	if err != nil {
		return nil, 0, err
	}
	raw, ok := m["keys"]
	if !ok {
		return nil, 0, errors.New(`jose: JWK Set without "keys"`)
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, 0, errors.New(`jose: JWK Set "keys" is not an array`)
	}
	ks := &KeySet{}
	skipped := 0
	for _, r := range list {
		k, err := ParseKey(r)
		if err != nil {
			skipped++
			continue
		}
		ks.Keys = append(ks.Keys, k)
	}
	return ks, skipped, nil
}

// MarshalJSON implements json.Marshaler.
func (s *KeySet) MarshalJSON() ([]byte, error) {
	keys := s.Keys
	if keys == nil {
		keys = []*Key{}
	}
	return json.Marshal(struct {
		Keys []*Key `json:"keys"`
	}{keys})
}

// UnmarshalJSON implements json.Unmarshaler.
func (s *KeySet) UnmarshalJSON(data []byte) error {
	ks, _, err := ParseKeySet(data)
	if err != nil {
		return err
	}
	*s = *ks
	return nil
}

// Public returns a set with the public half of each asymmetric key.
// Symmetric keys are dropped.
func (s *KeySet) Public() *KeySet {
	out := &KeySet{}
	for _, k := range s.Keys {
		if p := k.Public(); p != nil {
			out.Keys = append(out.Keys, p)
		}
	}
	return out
}

// LookupKeyID returns the keys with the given "kid".
func (s *KeySet) LookupKeyID(kid string) []*Key {
	var out []*Key
	for _, k := range s.Keys {
		if k.KeyID == kid {
			out = append(out, k)
		}
	}
	return out
}

// keyFromMembers builds a Key from parsed JWK members.
func keyFromMembers(m map[string]json.RawMessage) (*Key, error) {
	k := &Key{}
	known := map[string]bool{}
	str := func(name string) (string, bool, error) {
		known[name] = true
		raw, ok := m[name]
		if !ok {
			return "", false, nil
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", true, fmt.Errorf("jose: JWK member %q is not a string", name)
		}
		return s, true, nil
	}
	bin := func(name string) ([]byte, bool, error) {
		s, ok, err := str(name)
		if err != nil || !ok {
			return nil, ok, err
		}
		b, err := b64Decode(s)
		if err != nil {
			return nil, true, fmt.Errorf("jose: JWK member %q: %w", name, err)
		}
		return b, true, nil
	}
	need := func(name string) ([]byte, error) {
		b, ok, err := bin(name)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("jose: JWK missing %q", name)
		}
		return b, nil
	}

	kty, ok, err := str("kty")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New(`jose: JWK without "kty"`)
	}
	var e error
	if k.KeyID, _, e = str("kid"); e != nil {
		return nil, e
	}
	if k.Algorithm, _, e = str("alg"); e != nil {
		return nil, e
	}
	if k.Use, _, e = str("use"); e != nil {
		return nil, e
	}
	if k.X5U, _, e = str("x5u"); e != nil {
		return nil, e
	}
	known["key_ops"] = true
	if raw, ok := m["key_ops"]; ok {
		if err := json.Unmarshal(raw, &k.KeyOps); err != nil {
			return nil, errors.New(`jose: JWK "key_ops" is not an array of strings`)
		}
		seen := map[string]bool{}
		for _, op := range k.KeyOps {
			if seen[op] {
				return nil, fmt.Errorf("jose: JWK key_ops repeats %q", op)
			}
			seen[op] = true
		}
	}
	if k.X5T, _, e = bin("x5t"); e != nil {
		return nil, e
	}
	if k.X5TS256, _, e = bin("x5t#S256"); e != nil {
		return nil, e
	}
	if k.X5T != nil && len(k.X5T) != sha1.Size {
		return nil, errors.New("jose: JWK x5t has the wrong length")
	}
	if k.X5TS256 != nil && len(k.X5TS256) != sha256.Size {
		return nil, errors.New("jose: JWK x5t#S256 has the wrong length")
	}

	switch kty {
	case "RSA":
		known["oth"] = true
		if _, ok := m["oth"]; ok {
			return nil, fmt.Errorf("%w: multi-prime RSA", ErrUnsupportedKey)
		}
		n, err := need("n")
		if err != nil {
			return nil, err
		}
		eb, err := need("e")
		if err != nil {
			return nil, err
		}
		if len(n) == 0 || n[0] == 0 && len(n) == 1 {
			return nil, errors.New("jose: RSA modulus is zero")
		}
		if len(bytes.TrimLeft(n, "\x00")) > maxRSABits/8 {
			return nil, fmt.Errorf("jose: RSA modulus over %d bits", maxRSABits)
		}
		if len(eb) == 0 || len(eb) > 4 {
			return nil, errors.New("jose: RSA exponent out of range")
		}
		ev := new(big.Int).SetBytes(eb)
		if ev.Int64() < 3 || ev.Int64() > 1<<31-1 || ev.Bit(0) == 0 {
			return nil, errors.New("jose: RSA exponent out of range")
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(ev.Int64())}
		d, hasD, err := bin("d")
		if err != nil {
			return nil, err
		}
		if !hasD {
			for _, f := range []string{"p", "q", "dp", "dq", "qi"} {
				known[f] = true
				if _, ok := m[f]; ok {
					return nil, fmt.Errorf("jose: RSA JWK has %q without \"d\"", f)
				}
			}
			k.Key = pub
			break
		}
		var parts [5][]byte
		for i, f := range []string{"p", "q", "dp", "dq", "qi"} {
			if parts[i], err = need(f); err != nil {
				return nil, fmt.Errorf("%w (RSA private keys need the CRT members)", err)
			}
		}
		priv := &rsa.PrivateKey{
			PublicKey: *pub,
			D:         new(big.Int).SetBytes(d),
			Primes:    []*big.Int{new(big.Int).SetBytes(parts[0]), new(big.Int).SetBytes(parts[1])},
		}
		if err := priv.Validate(); err != nil {
			return nil, fmt.Errorf("jose: invalid RSA private key: %v", err)
		}
		priv.Precompute()
		if priv.Precomputed.Dp == nil ||
			priv.Precomputed.Dp.Cmp(new(big.Int).SetBytes(parts[2])) != 0 ||
			priv.Precomputed.Dq.Cmp(new(big.Int).SetBytes(parts[3])) != 0 ||
			priv.Precomputed.Qinv.Cmp(new(big.Int).SetBytes(parts[4])) != 0 {
			return nil, errors.New("jose: RSA CRT members do not match the key")
		}
		k.Key = priv
	case "EC":
		crv, ok, err := str("crv")
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errors.New(`jose: EC JWK without "crv"`)
		}
		curve, ecurve, err := curveByName(crv)
		if err != nil {
			return nil, err
		}
		size := (curve.Params().BitSize + 7) / 8
		x, err := need("x")
		if err != nil {
			return nil, err
		}
		y, err := need("y")
		if err != nil {
			return nil, err
		}
		if len(x) != size || len(y) != size {
			return nil, errors.New("jose: EC coordinates have the wrong length")
		}
		point := append(append([]byte{4}, x...), y...)
		if _, err := ecurve.NewPublicKey(point); err != nil {
			return nil, errors.New("jose: EC point is not on the curve")
		}
		pub := ecdsa.PublicKey{Curve: curve, X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		d, hasD, err := bin("d")
		if err != nil {
			return nil, err
		}
		if !hasD {
			k.Key = &pub
			break
		}
		if len(d) != size {
			return nil, errors.New("jose: EC private key has the wrong length")
		}
		ep, err := ecurve.NewPrivateKey(d)
		if err != nil {
			return nil, errors.New("jose: invalid EC private key")
		}
		if !bytes.Equal(ep.PublicKey().Bytes(), point) {
			return nil, errors.New("jose: EC private key does not match the public key")
		}
		k.Key = &ecdsa.PrivateKey{PublicKey: pub, D: new(big.Int).SetBytes(d)}
	case "OKP":
		crv, ok, err := str("crv")
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errors.New(`jose: OKP JWK without "crv"`)
		}
		x, err := need("x")
		if err != nil {
			return nil, err
		}
		d, hasD, err := bin("d")
		if err != nil {
			return nil, err
		}
		switch crv {
		case "Ed25519":
			if len(x) != ed25519.PublicKeySize {
				return nil, errors.New("jose: Ed25519 public key has the wrong length")
			}
			if !hasD {
				k.Key = ed25519.PublicKey(x)
				break
			}
			if len(d) != ed25519.SeedSize {
				return nil, errors.New("jose: Ed25519 private key has the wrong length")
			}
			priv := ed25519.NewKeyFromSeed(d)
			if subtle.ConstantTimeCompare(priv.Public().(ed25519.PublicKey), x) != 1 {
				return nil, errors.New("jose: Ed25519 private key does not match the public key")
			}
			k.Key = priv
		case "X25519":
			pub, err := ecdh.X25519().NewPublicKey(x)
			if err != nil {
				return nil, errors.New("jose: invalid X25519 public key")
			}
			if !hasD {
				k.Key = pub
				break
			}
			priv, err := ecdh.X25519().NewPrivateKey(d)
			if err != nil {
				return nil, errors.New("jose: invalid X25519 private key")
			}
			if !priv.PublicKey().Equal(pub) {
				return nil, errors.New("jose: X25519 private key does not match the public key")
			}
			k.Key = priv
		default:
			return nil, fmt.Errorf("%w: OKP curve %q", ErrUnsupportedKey, crv)
		}
	case "oct":
		kb, err := need("k")
		if err != nil {
			return nil, err
		}
		if len(kb) == 0 {
			return nil, errors.New("jose: empty symmetric key")
		}
		k.Key = kb
	default:
		return nil, fmt.Errorf("%w: kty %q", ErrUnsupportedKey, kty)
	}
	for _, f := range []string{"crv", "x", "y", "d", "n", "e", "p", "q", "dp", "dq", "qi", "k"} {
		known[f] = true
	}

	known["x5c"] = true
	if raw, ok := m["x5c"]; ok {
		var list []string
		if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 {
			return nil, errors.New(`jose: JWK "x5c" is not a non-empty array of strings`)
		}
		for _, s := range list {
			der, err := base64.StdEncoding.Strict().DecodeString(s)
			if err != nil {
				return nil, errors.New(`jose: JWK "x5c" entry is not base64`)
			}
			cert, err := x509.ParseCertificate(der)
			if err != nil {
				return nil, fmt.Errorf("jose: JWK x5c: %v", err)
			}
			k.X5C = append(k.X5C, cert)
		}
		leaf := k.X5C[0]
		pk, ok := k.publicKey().(interface{ Equal(crypto.PublicKey) bool })
		if !ok || !pk.Equal(leaf.PublicKey) {
			return nil, errors.New("jose: JWK x5c certificate does not match the key")
		}
		if k.X5T != nil {
			s := sha1.Sum(leaf.Raw)
			if !bytes.Equal(s[:], k.X5T) {
				return nil, errors.New("jose: JWK x5t does not match x5c")
			}
		}
		if k.X5TS256 != nil {
			s := sha256.Sum256(leaf.Raw)
			if !bytes.Equal(s[:], k.X5TS256) {
				return nil, errors.New("jose: JWK x5t#S256 does not match x5c")
			}
		}
	}
	for n, v := range m {
		if !known[n] {
			if k.Extra == nil {
				k.Extra = map[string]json.RawMessage{}
			}
			k.Extra[n] = v
		}
	}
	return k, nil
}

// parseObject parses a JSON object into its members, rejecting duplicate
// member names and trailing data.
func parseObject(data []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	t, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("jose: invalid JSON: %v", err)
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return nil, errors.New("jose: JSON value is not an object")
	}
	m := map[string]json.RawMessage{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("jose: invalid JSON: %v", err)
		}
		name, ok := t.(string)
		if !ok {
			return nil, errors.New("jose: invalid JSON object")
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, fmt.Errorf("jose: invalid JSON: %v", err)
		}
		if _, dup := m[name]; dup {
			return nil, fmt.Errorf("jose: duplicate member %q", name)
		}
		m[name] = v
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("jose: invalid JSON: %v", err)
	}
	if len(bytes.TrimSpace(data[dec.InputOffset():])) != 0 {
		return nil, errors.New("jose: trailing data after JSON object")
	}
	return m, nil
}
