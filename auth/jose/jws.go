package jose

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// JWS is a JSON Web Signature with one or more signatures.
type JWS struct {
	payload    []byte // the payload octets
	encoded    bool   // payload is base64url-encoded in the signing input (b64 true)
	detached   bool   // payload was absent from the serialization
	Signatures []Signature
}

// Signature is one signature of a JWS.
type Signature struct {
	// Protected is the integrity-protected header, nil if there is none.
	Protected *Header
	// Unprotected is the JWS Unprotected Header (JSON serialization only).
	Unprotected *Header

	protectedB64 string
	rawProtected rawHeader
	rawUnprot    rawHeader
	sig          []byte
}

// Header returns the merged protected and unprotected header.
func (s *Signature) Header() *Header {
	m, err := mergeHeaders(s.rawProtected, s.rawUnprot)
	if err != nil {
		return &Header{}
	}
	h, err := m.decode()
	if err != nil {
		return &Header{}
	}
	return h
}

// Signer describes one signature to add with Sign.
type Signer struct {
	// Algorithm is the JWS "alg", such as ES256. Required.
	Algorithm string
	// Key is a *Key, a crypto.Signer (*rsa.PrivateKey, *ecdsa.PrivateKey,
	// ed25519.PrivateKey or a hardware-backed signer) or a []byte HMAC key.
	Key any
	// Protected holds extra protected header members. "alg" is set from
	// Algorithm, and "kid" from Key when Key is a *Key with a KeyID.
	Protected *Header
	// Unprotected holds unprotected header members (JSON serialization
	// only).
	Unprotected *Header
}

// SignOptions modify Sign.
type SignOptions struct {
	// Unencoded leaves the payload unencoded in the signing input
	// (RFC 7797, "b64": false, listed in "crit").
	Unencoded bool
	// Detached leaves the payload out of the serialization
	// (RFC 7515 appendix F). The verifier passes it in VerifyOptions.
	Detached bool
	// Rand is the randomness source for RSA-PSS and ECDSA; nil means
	// crypto/rand.
	Rand io.Reader
}

// Sign signs payload with each signer.
func Sign(payload []byte, opts *SignOptions, signers ...Signer) (*JWS, error) {
	if len(signers) == 0 {
		return nil, errors.New("jose: no signers")
	}
	if opts == nil {
		opts = &SignOptions{}
	}
	j := &JWS{payload: append([]byte(nil), payload...), encoded: !opts.Unencoded, detached: opts.Detached}
	for _, s := range signers {
		if s.Algorithm == "" {
			return nil, errors.New("jose: signer without an algorithm")
		}
		ph := Header{}
		if s.Protected != nil {
			ph = *s.Protected
		}
		ph.Algorithm = s.Algorithm
		if k, ok := s.Key.(*Key); ok && ph.KeyID == "" {
			ph.KeyID = k.KeyID
		}
		if opts.Unencoded {
			f := false
			ph.B64 = &f
			if !contains(ph.Critical, "b64") {
				ph.Critical = append(append([]string(nil), ph.Critical...), "b64")
			}
		}
		rp, err := ph.raw()
		if err != nil {
			return nil, err
		}
		ru, err := s.Unprotected.raw()
		if err != nil {
			return nil, err
		}
		if _, err := mergeHeaders(rp, ru); err != nil {
			return nil, err
		}
		pj, err := json.Marshal(rp)
		if err != nil {
			return nil, err
		}
		if err := j.addSignature(base64Protected(pj), ru, s.Key, opts.Rand); err != nil {
			return nil, err
		}
	}
	return j, nil
}

func base64Protected(j []byte) string { return b64Encode(j) }

// addSignature signs with an already serialized protected header.
func (j *JWS) addSignature(protectedB64 string, unprot rawHeader, key any, rnd io.Reader) error {
	rp, err := parseProtected(protectedB64)
	if err != nil {
		return err
	}
	all, err := mergeHeaders(rp, unprot)
	if err != nil {
		return err
	}
	h, err := all.decode()
	if err != nil {
		return err
	}
	input, err := j.signingInput(protectedB64)
	if err != nil {
		return err
	}
	sig, err := signBytes(h.Algorithm, key, input, rnd)
	if err != nil {
		return err
	}
	s := Signature{protectedB64: protectedB64, rawProtected: rp, rawUnprot: unprot, sig: sig}
	if len(rp) > 0 {
		s.Protected, _ = rp.decode()
	}
	if len(unprot) > 0 {
		s.Unprotected, _ = unprot.decode()
	}
	j.Signatures = append(j.Signatures, s)
	return nil
}

func (j *JWS) payloadPart() string {
	if j.encoded {
		return b64Encode(j.payload)
	}
	return string(j.payload)
}

func (j *JWS) signingInput(protectedB64 string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(protectedB64)
	b.WriteByte('.')
	b.WriteString(j.payloadPart())
	return b.Bytes(), nil
}

// SignCompact signs payload with one key and returns the compact
// serialization. protected may be nil.
func SignCompact(payload []byte, alg string, key any, protected *Header) (string, error) {
	j, err := Sign(payload, nil, Signer{Algorithm: alg, Key: key, Protected: protected})
	if err != nil {
		return "", err
	}
	return j.Compact()
}

// Compact returns the JWS compact serialization. It needs exactly one
// signature and no unprotected header.
func (j *JWS) Compact() (string, error) {
	if len(j.Signatures) != 1 {
		return "", errors.New("jose: compact serialization needs exactly one signature")
	}
	s := j.Signatures[0]
	if len(s.rawUnprot) > 0 {
		return "", errors.New("jose: compact serialization cannot carry an unprotected header")
	}
	p := ""
	if !j.detached {
		p = j.payloadPart()
		if !j.encoded && strings.ContainsRune(p, '.') {
			return "", errors.New("jose: unencoded compact payload contains '.'")
		}
	}
	return s.protectedB64 + "." + p + "." + b64Encode(s.sig), nil
}

type jsonSig struct {
	Protected string          `json:"protected,omitempty"`
	Header    json.RawMessage `json:"header,omitempty"`
	Signature string          `json:"signature"`
}

func (s *Signature) jsonSig() (jsonSig, error) {
	out := jsonSig{Protected: s.protectedB64, Signature: b64Encode(s.sig)}
	if len(s.rawUnprot) > 0 {
		b, err := json.Marshal(s.rawUnprot)
		if err != nil {
			return out, err
		}
		out.Header = b
	}
	return out, nil
}

func (j *JWS) jsonPayload() *string {
	if j.detached {
		return nil
	}
	p := j.payloadPart()
	return &p
}

// MarshalJSON returns the general JWS JSON serialization.
func (j *JWS) MarshalJSON() ([]byte, error) {
	var sigs []jsonSig
	for i := range j.Signatures {
		s, err := j.Signatures[i].jsonSig()
		if err != nil {
			return nil, err
		}
		sigs = append(sigs, s)
	}
	return json.Marshal(struct {
		Payload    *string   `json:"payload,omitempty"`
		Signatures []jsonSig `json:"signatures"`
	}{j.jsonPayload(), sigs})
}

// FlattenedJSON returns the flattened JWS JSON serialization, for a JWS
// with exactly one signature.
func (j *JWS) FlattenedJSON() ([]byte, error) {
	if len(j.Signatures) != 1 {
		return nil, errors.New("jose: flattened serialization needs exactly one signature")
	}
	s, err := j.Signatures[0].jsonSig()
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Payload *string `json:"payload,omitempty"`
		jsonSig
	}{j.jsonPayload(), s})
}

// ParseJWS parses a JWS in compact, general JSON or flattened JSON
// serialization. Nothing is verified yet.
func ParseJWS(data []byte) (*JWS, error) {
	t := bytes.TrimSpace(data)
	if len(t) > 0 && t[0] == '{' {
		return parseJWSJSON(t)
	}
	return parseJWSCompact(string(t))
}

func parseJWSCompact(s string) (*JWS, error) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		if len(parts) == 5 {
			return nil, errors.New("jose: input is a JWE, not a JWS")
		}
		return nil, errors.New("jose: compact JWS must have three parts")
	}
	if parts[0] == "" {
		return nil, errors.New("jose: compact JWS without a protected header")
	}
	sig, err := b64Decode(parts[2])
	if err != nil {
		return nil, fmt.Errorf("jose: signature: %w", err)
	}
	j := &JWS{}
	sg, err := newParsedSignature(parts[0], nil, sig)
	if err != nil {
		return nil, err
	}
	if err := j.setPayload(parts[1], false, []Signature{sg}); err != nil {
		return nil, err
	}
	return j, nil
}

func parseJWSJSON(data []byte) (*JWS, error) {
	m, err := parseObject(data)
	if err != nil {
		return nil, err
	}
	var payload *string
	if raw, ok := m["payload"]; ok {
		var p string
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, errors.New(`jose: JWS "payload" is not a string`)
		}
		payload = &p
	}
	var list []json.RawMessage
	if raw, ok := m["signatures"]; ok {
		if _, flat := m["signature"]; flat {
			return nil, errors.New(`jose: JWS has both "signatures" and "signature"`)
		}
		if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 {
			return nil, errors.New(`jose: JWS "signatures" is not a non-empty array`)
		}
	} else {
		if _, ok := m["signature"]; !ok {
			return nil, errors.New("jose: JWS JSON without signatures")
		}
		flat := map[string]json.RawMessage{}
		for _, n := range []string{"protected", "header", "signature"} {
			if v, ok := m[n]; ok {
				flat[n] = v
			}
		}
		b, _ := json.Marshal(flat)
		list = []json.RawMessage{b}
	}
	var sigs []Signature
	for _, raw := range list {
		sm, err := parseObject(raw)
		if err != nil {
			return nil, err
		}
		var prot, sigStr string
		var unprot rawHeader
		if v, ok := sm["protected"]; ok {
			if err := json.Unmarshal(v, &prot); err != nil || prot == "" {
				return nil, errors.New(`jose: JWS "protected" is not a non-empty string`)
			}
		}
		if v, ok := sm["header"]; ok {
			hm, err := parseObject(v)
			if err != nil {
				return nil, fmt.Errorf("jose: JWS header: %w", err)
			}
			unprot = rawHeader(hm)
		}
		v, ok := sm["signature"]
		if !ok || json.Unmarshal(v, &sigStr) != nil {
			return nil, errors.New(`jose: JWS signature without "signature"`)
		}
		sig, err := b64Decode(sigStr)
		if err != nil {
			return nil, fmt.Errorf("jose: signature: %w", err)
		}
		s, err := newParsedSignature(prot, unprot, sig)
		if err != nil {
			return nil, err
		}
		sigs = append(sigs, s)
	}
	j := &JWS{}
	p := ""
	if payload != nil {
		p = *payload
	}
	if err := j.setPayload(p, payload == nil, sigs); err != nil {
		return nil, err
	}
	return j, nil
}

func newParsedSignature(prot string, unprot rawHeader, sig []byte) (Signature, error) {
	rp, err := parseProtected(prot)
	if err != nil {
		return Signature{}, err
	}
	if _, err := mergeHeaders(rp, unprot); err != nil {
		return Signature{}, err
	}
	s := Signature{protectedB64: prot, rawProtected: rp, rawUnprot: unprot, sig: sig}
	if len(rp) > 0 {
		if s.Protected, err = rp.decode(); err != nil {
			return Signature{}, err
		}
	}
	if len(unprot) > 0 {
		if s.Unprotected, err = unprot.decode(); err != nil {
			return Signature{}, err
		}
		if s.Unprotected.B64 != nil {
			return Signature{}, errors.New(`jose: "b64" must be in the protected header`)
		}
	}
	return s, nil
}

// setPayload stores the payload, decoding it unless the signatures say
// b64 false. All signatures must agree on b64 (RFC 7797 section 3).
func (j *JWS) setPayload(p string, detached bool, sigs []Signature) error {
	encoded := true
	for i, s := range sigs {
		e := true
		if s.Protected != nil && s.Protected.B64 != nil {
			e = *s.Protected.B64
		}
		if i > 0 && e != encoded {
			return errors.New(`jose: signatures disagree on "b64"`)
		}
		encoded = e
	}
	j.encoded, j.detached, j.Signatures = encoded, detached, sigs
	if detached {
		return nil
	}
	if encoded {
		b, err := b64Decode(p)
		if err != nil {
			return fmt.Errorf("jose: payload: %w", err)
		}
		j.payload = b
	} else {
		j.payload = []byte(p)
	}
	return nil
}

// UnverifiedPayload returns the payload without checking any signature.
// Use it only to pick a key (for example by issuer) before Verify.
func (j *JWS) UnverifiedPayload() []byte { return j.payload }

// KeyFunc picks a verification or decryption key for a header. It may
// return a *Key, a *KeySet, a Go key or []byte.
type KeyFunc func(h *Header) (any, error)

// KeyFuncContext is a KeyFunc that takes the context of the Verify or
// Decrypt call, for key lookups that block on the network or disk (a
// JWKS fetch, for example). VerifyContext and DecryptContext pass their
// ctx; Verify and Decrypt pass context.Background(). It may return the
// same kinds of key as a KeyFunc.
type KeyFuncContext func(ctx context.Context, h *Header) (any, error)

// DefaultMaxSignatures is the most signatures a JWS may have for Verify
// when VerifyOptions.MaxSignatures is zero.
const DefaultMaxSignatures = 16

// DefaultMaxCandidateKeys is the most keys Verify tries for one signature
// when VerifyOptions.MaxCandidateKeys is zero, and the most keys Decrypt
// tries for one recipient when DecryptOptions.MaxCandidateKeys is zero.
const DefaultMaxCandidateKeys = 16

// checkCandidateCount enforces a MaxCandidateKeys option (zero means
// DefaultMaxCandidateKeys, negative means no limit) on n candidate keys
// for one signature or recipient whose header is h.
func checkCandidateCount(n, max int, h *Header, what, optsType string) error {
	if max < 0 {
		return nil
	}
	if max == 0 {
		max = DefaultMaxCandidateKeys
	}
	if n <= max {
		return nil
	}
	kid := "no \"kid\""
	if h.KeyID != "" {
		kid = fmt.Sprintf("\"kid\" %q", h.KeyID)
	}
	return fmt.Errorf("%w: %d keys fit %s for %s with %s, more than %d (%s.MaxCandidateKeys)", ErrTooLarge, n, h.Algorithm, what, kid, max, optsType)
}

// VerifyOptions control Verify.
type VerifyOptions struct {
	// Algorithms lists the accepted "alg" values. Required.
	Algorithms []string
	// Critical lists the "crit" header extensions the caller understands
	// and checks itself. "b64" is always understood.
	Critical []string
	// Payload is the detached payload, for a JWS serialized without one.
	Payload []byte
	// MaxSignatures caps the number of signatures a JWS may have. Zero
	// means DefaultMaxSignatures. Verify refuses a JWS with more, before
	// any key work, with an error wrapping ErrTooLarge: it tries each
	// signature in turn, and each one can cost a key lookup and a
	// public-key operation, so a large JSON JWS with thousands of
	// signatures would otherwise make one Verify do that work thousands
	// of times. A negative value means no limit, for trusted senders
	// only. Compact tokens always have one signature.
	MaxSignatures int
	// MaxCandidateKeys caps the number of keys Verify tries for one
	// signature. Zero means DefaultMaxCandidateKeys. A *KeySet key (given
	// directly or returned by a key function) yields every key whose type
	// fits the "alg" when the header has no "kid", or every key with that
	// "kid" otherwise; each one costs a public-key operation, so a large
	// set and a token without a "kid" would otherwise multiply the work.
	// When more keys fit, that signature fails, before any of them is
	// tried, with an error wrapping ErrTooLarge; give tokens a "kid" or
	// raise the limit. A negative value means no limit.
	MaxCandidateKeys int
}

// Verify checks the signatures until one verifies with key, and returns
// the payload and the signature that verified.
//
// key is a *Key, a *KeySet (keys are tried by "kid" when the header has
// one, else every key whose type fits; at most
// VerifyOptions.MaxCandidateKeys of them), a KeyFunc, a KeyFuncContext
// (called with context.Background()), a public key or a []byte HMAC key.
//
// Verify is VerifyContext with context.Background().
func (j *JWS) Verify(key any, opts *VerifyOptions) ([]byte, *Signature, error) {
	return j.VerifyContext(context.Background(), key, opts)
}

// VerifyContext is Verify with a context. A KeyFuncContext key is called
// with ctx. ctx is checked before each signature and each candidate key
// is tried; once it is done, VerifyContext stops and returns an error
// wrapping ctx.Err(). The signature checks themselves are not
// interrupted.
func (j *JWS) VerifyContext(ctx context.Context, key any, opts *VerifyOptions) ([]byte, *Signature, error) {
	if opts == nil || len(opts.Algorithms) == 0 {
		return nil, nil, errors.New("jose: VerifyOptions.Algorithms is required")
	}
	if max := opts.MaxSignatures; max >= 0 {
		if max == 0 {
			max = DefaultMaxSignatures
		}
		if len(j.Signatures) > max {
			return nil, nil, fmt.Errorf("%w: JWS has %d signatures, more than %d", ErrTooLarge, len(j.Signatures), max)
		}
	}
	payload := j.payload
	if opts.Payload != nil {
		if !j.detached && len(j.payload) > 0 {
			return nil, nil, errors.New("jose: JWS already carries a payload")
		}
		payload = opts.Payload
	} else if j.detached {
		return nil, nil, errors.New("jose: detached JWS needs VerifyOptions.Payload")
	}
	pj := &JWS{payload: payload, encoded: j.encoded}
	lastErr := error(ErrVerification)
	for i := range j.Signatures {
		if err := ctx.Err(); err != nil {
			return nil, nil, fmt.Errorf("jose: verify: %w", err)
		}
		s := &j.Signatures[i]
		all, err := mergeHeaders(s.rawProtected, s.rawUnprot)
		if err != nil {
			return nil, nil, err
		}
		h, err := all.decode()
		if err != nil {
			return nil, nil, err
		}
		understood := append([]string{"b64"}, opts.Critical...)
		if err := checkCritical(s.rawProtected, all, understood, jwsRegistered); err != nil {
			lastErr = err
			continue
		}
		if s.Protected != nil && s.Protected.B64 != nil && !contains(h.Critical, "b64") {
			lastErr = errors.New(`jose: "b64" header must be listed in "crit"`)
			continue
		}
		if !contains(opts.Algorithms, h.Algorithm) {
			lastErr = fmt.Errorf("jose: algorithm %q not accepted", h.Algorithm)
			continue
		}
		input, _ := pj.signingInput(s.protectedB64)
		keys, err := candidateKeys(ctx, key, h, func(k any) bool { return sigKeyFits(h.Algorithm, k) })
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, nil, fmt.Errorf("jose: verify: %w", ctxErr)
			}
			lastErr = err
			continue
		}
		if err := checkCandidateCount(len(keys), opts.MaxCandidateKeys, h, "a signature", "VerifyOptions"); err != nil {
			lastErr = err
			continue
		}
		for _, k := range keys {
			if err := ctx.Err(); err != nil {
				return nil, nil, fmt.Errorf("jose: verify: %w", err)
			}
			if err := verifyBytes(h.Algorithm, k, input, s.sig); err == nil {
				return payload, s, nil
			} else {
				lastErr = err
			}
		}
	}
	return nil, nil, lastErr
}

// VerifyCompact parses a compact JWS and verifies it in one step. It is
// VerifyCompactContext with context.Background().
func VerifyCompact(token string, key any, algorithms ...string) ([]byte, *Header, error) {
	return VerifyCompactContext(context.Background(), token, key, algorithms...)
}

// VerifyCompactContext is VerifyCompact with a context, passed to
// VerifyContext.
func VerifyCompactContext(ctx context.Context, token string, key any, algorithms ...string) ([]byte, *Header, error) {
	j, err := parseJWSCompact(strings.TrimSpace(token))
	if err != nil {
		return nil, nil, err
	}
	p, s, err := j.VerifyContext(ctx, key, &VerifyOptions{Algorithms: algorithms})
	if err != nil {
		return nil, nil, err
	}
	return p, s.Protected, nil
}

// candidateKeys expands key into the Go keys to try for header h.
func candidateKeys(ctx context.Context, key any, h *Header, fits func(any) bool) ([]any, error) {
	if f, ok := key.(KeyFuncContext); ok {
		if f == nil {
			return nil, errors.New("jose: nil key")
		}
		k, err := f(ctx, h)
		if err != nil {
			return nil, err
		}
		key = k
	} else if f, ok := key.(func(context.Context, *Header) (any, error)); ok {
		if f == nil {
			return nil, errors.New("jose: nil key")
		}
		k, err := f(ctx, h)
		if err != nil {
			return nil, err
		}
		key = k
	} else if f, ok := key.(KeyFunc); ok {
		if f == nil {
			return nil, errors.New("jose: nil key")
		}
		k, err := f(h)
		if err != nil {
			return nil, err
		}
		key = k
	} else if f, ok := key.(func(*Header) (any, error)); ok {
		if f == nil {
			return nil, errors.New("jose: nil key")
		}
		k, err := f(h)
		if err != nil {
			return nil, err
		}
		key = k
	}
	switch k := key.(type) {
	case *KeySet:
		var out []any
		pool := k.Keys
		if h.KeyID != "" {
			pool = k.LookupKeyID(h.KeyID)
		}
		for _, c := range pool {
			if fits(c) {
				out = append(out, c)
			}
		}
		if len(out) == 0 {
			if h.KeyID != "" {
				return nil, fmt.Errorf("jose: no key with kid %q fits %s", h.KeyID, h.Algorithm)
			}
			return nil, fmt.Errorf("jose: no key in the set fits %s", h.Algorithm)
		}
		return out, nil
	case KeySet:
		return candidateKeys(ctx, &k, h, fits)
	case *Key:
		if k == nil {
			return nil, errors.New("jose: nil key")
		}
	case nil:
		return nil, errors.New("jose: nil key")
	}
	return []any{key}, nil
}

// sigKeyFits reports whether a key could verify alg, so key sets are
// searched without errors from unrelated keys.
func sigKeyFits(alg string, key any) bool {
	a, ok := lookupSigAlg(alg)
	if !ok {
		return false
	}
	if k, ok := key.(*Key); ok {
		if k == nil || k.Algorithm != "" && k.Algorithm != alg {
			return false
		}
		if k.Use != "" && k.Use != "sig" {
			return false
		}
		key = k.Key
	}
	switch a.family {
	case "HS":
		_, ok := key.([]byte)
		return ok
	case "RS", "PS":
		return isRSA(key)
	case "ES":
		return ecCurveOf(key) == a.curve
	case "Ed":
		return isEd25519(key)
	}
	return false
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
