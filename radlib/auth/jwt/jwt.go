// Package jwt implements JSON Web Tokens (RFC 7519) on top of auth/jose,
// following the JWT best current practices of RFC 8725: the verifier names
// the accepted algorithms, "alg": "none" is never accepted, the "typ"
// header can be required (explicit typing), and claims are validated with
// a small, explicit clock skew.
//
// Claims are ordinary Go structs. Embed Claims to get the registered
// claims and add your own fields with json tags:
//
//	type MyClaims struct {
//		jwt.Claims
//		Scope string `json:"scope"`
//	}
//
// Sign makes a token; a Parser verifies one and fills the struct.
//
// Claim names are case-sensitive (RFC 7519 section 4), but encoding/json
// matches JSON names to struct fields case-insensitively. So that "EXP"
// cannot stand in for "exp", Parse and ParseUnverified reject claims
// that hold two names differing only in case, or a name that differs
// from a registered claim (iss, sub, aud, exp, nbf, iat, jti) only in
// case, as they reject duplicate names.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package jwt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/auth/jose"
)

// NumericDate is a JWT NumericDate: seconds since the Unix epoch, as a JSON
// number. Fractional seconds are accepted when parsing; whole seconds are
// written.
type NumericDate struct {
	time.Time
}

// NewNumericDate returns t truncated to whole seconds.
func NewNumericDate(t time.Time) *NumericDate {
	return &NumericDate{t.Truncate(time.Second)}
}

// MarshalJSON implements json.Marshaler.
func (d NumericDate) MarshalJSON() ([]byte, error) {
	return []byte(fmt.Sprint(d.Unix())), nil
}

// UnmarshalJSON implements json.Unmarshaler. It accepts only a JSON number,
// as RFC 7519 section 2 requires: a number written as a JSON string
// ("exp":"4102444800") is refused.
func (d *NumericDate) UnmarshalJSON(b []byte) error {
	if t := bytes.TrimLeft(b, " \t\r\n"); len(t) > 0 && t[0] == '"' {
		return errors.New("jwt: NumericDate is not a number")
	}
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&n); err != nil {
		return errors.New("jwt: NumericDate is not a number")
	}
	f, err := n.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < -62135596800 || f > 253402300799 {
		return errors.New("jwt: NumericDate out of range")
	}
	sec, frac := math.Modf(f)
	d.Time = time.Unix(int64(sec), int64(frac*1e9)).UTC()
	return nil
}

// Audience is the "aud" claim. It marshals as a string when it holds one
// value and as an array otherwise, and accepts either form.
type Audience []string

// MarshalJSON implements json.Marshaler.
func (a Audience) MarshalJSON() ([]byte, error) {
	if len(a) == 1 {
		return json.Marshal(a[0])
	}
	return json.Marshal([]string(a))
}

// UnmarshalJSON implements json.Unmarshaler.
func (a *Audience) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*a = Audience{s}
		return nil
	}
	var l []string
	if err := json.Unmarshal(b, &l); err != nil {
		return errors.New(`jwt: "aud" is neither a string nor an array of strings`)
	}
	*a = l
	return nil
}

// Contains reports whether aud is in the audience.
func (a Audience) Contains(aud string) bool {
	for _, v := range a {
		if v == aud {
			return true
		}
	}
	return false
}

// Claims holds the registered claims of RFC 7519 section 4.1.
type Claims struct {
	Issuer    string       `json:"iss,omitempty"`
	Subject   string       `json:"sub,omitempty"`
	Audience  Audience     `json:"aud,omitempty"`
	ExpiresAt *NumericDate `json:"exp,omitempty"`
	NotBefore *NumericDate `json:"nbf,omitempty"`
	IssuedAt  *NumericDate `json:"iat,omitempty"`
	ID        string       `json:"jti,omitempty"`
}

// Errors returned (wrapped) by Parser.Parse when a claim check fails.
var (
	ErrExpired        = errors.New("jwt: token has expired")
	ErrNotYetValid    = errors.New("jwt: token is not valid yet")
	ErrIssuedInFuture = errors.New("jwt: token was issued in the future")
	ErrTooOld         = errors.New("jwt: token is older than the maximum age")
	ErrIssuer         = errors.New("jwt: unexpected issuer")
	ErrAudience       = errors.New("jwt: token is not for this audience")
	ErrSubject        = errors.New("jwt: unexpected subject")
	ErrMissingClaim   = errors.New("jwt: required claim missing")
	ErrType           = errors.New("jwt: unexpected token type")
)

// SignOptions modify Sign.
type SignOptions struct {
	// Type is the "typ" header; empty means "JWT". RFC 8725 section 3.11
	// suggests a specific type per kind of token, such as "at+jwt".
	Type string
	// Header holds extra protected header members.
	Header *jose.Header
}

// Sign marshals claims to JSON and signs them, returning a compact JWS.
// claims is usually a struct embedding Claims, or a map.
func Sign(claims any, alg string, key any, opts *SignOptions) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	if len(payload) == 0 || payload[0] != '{' {
		return "", errors.New("jwt: claims must marshal to a JSON object")
	}
	h := jose.Header{}
	if opts != nil && opts.Header != nil {
		h = *opts.Header
	}
	h.Type = "JWT"
	if opts != nil && opts.Type != "" {
		h.Type = opts.Type
	}
	return jose.SignCompact(payload, alg, key, &h)
}

// EncryptOptions describe the outer JWE of a nested (signed, then
// encrypted) JWT. Every field is required, so SignAndEncrypt takes it by
// value: it is a group of parameters, not optional settings.
type EncryptOptions struct {
	Algorithm  string // key management "alg", such as RSA-OAEP-256
	Encryption string // content encryption "enc", such as A256GCM
	Key        any    // the recipient's key
}

// SignAndEncrypt makes a nested JWT (RFC 7519 section 5.2): the signed
// token is encrypted with "cty": "JWT".
func SignAndEncrypt(claims any, alg string, signKey any, sopts *SignOptions, e EncryptOptions) (string, error) {
	inner, err := Sign(claims, alg, signKey, sopts)
	if err != nil {
		return "", err
	}
	typ := "JWT"
	if sopts != nil && sopts.Type != "" {
		typ = sopts.Type
	}
	return jose.EncryptCompact([]byte(inner), e.Algorithm, e.Encryption, e.Key, &jose.Header{ContentType: "JWT", Type: typ})
}

// Parser verifies tokens and validates their claims. Its zero value is not
// usable: Algorithms and Key are required.
type Parser struct {
	// Algorithms lists the accepted signature algorithms. Required.
	Algorithms []string
	// Key verifies signatures: a *jose.Key, *jose.KeySet, jose.KeyFunc,
	// jose.KeyFuncContext, public key or []byte HMAC secret.
	Key any

	// Issuer, when set, must equal "iss".
	Issuer string
	// Audience, when set, must be in "aud".
	Audience string
	// Subject, when set, must equal "sub".
	Subject string
	// Type, when set, must match the "typ" header (case-insensitively, with
	// or without the "application/" prefix).
	Type string

	// Leeway is the allowed clock skew for exp, nbf and iat. Zero allows
	// no skew. RFC 8725 does not fix a value; a minute is common.
	Leeway time.Duration
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
	// RequireExpiry rejects tokens without "exp".
	RequireExpiry bool
	// MaxAge, when non-zero, rejects tokens whose "iat" is older; it also
	// requires "iat".
	MaxAge time.Duration
	// Required lists further claim names that must be present with a
	// value other than null; a claim whose value is null counts as
	// missing (ErrMissingClaim).
	Required []string

	// DecryptionKey enables encrypted (JWE) tokens. It is the recipient's
	// key: a *jose.Key, *jose.KeySet, jose.KeyFunc, jose.KeyFuncContext,
	// private key, []byte symmetric key or password.
	DecryptionKey any
	// KeyAlgorithms and ContentEncryption list the accepted JWE algorithms.
	KeyAlgorithms     []string
	ContentEncryption []string
	// AllowEncryptedOnly accepts a JWE whose content is the claims rather
	// than a signed JWT. Anyone holding the encryption key (for public-key
	// algorithms, anyone at all) can make such tokens, so this is off by
	// default.
	AllowEncryptedOnly bool
}

// Token is a verified token.
type Token struct {
	// Header is the JWS header (the inner one for nested tokens).
	Header *jose.Header
	// EncryptionHeader is the JWE header of an encrypted token, else nil.
	EncryptionHeader *jose.Header
	// Claims holds the registered claims.
	Claims Claims
	// Raw is the claims JSON.
	Raw json.RawMessage
}

// Parse verifies token, checks its claims and, when dst is not nil,
// unmarshals the claims into dst.
//
// A signature or authentication tag that does not verify gives an error
// matching jose.ErrVerification; a claim that fails a check, one of the
// Err values of this package (ErrExpired, ErrAudience and the others);
// a token over a jose limit, jose.ErrTooLarge. Other errors (a malformed
// token, an algorithm not in Algorithms) have no sentinel. A Key that is
// a jose.KeyFunc runs inside Parse with no context: bound its own I/O,
// or use a jose.KeyFuncContext with ParseContext.
// A Parser may be used by several goroutines at once if none changes it
// and its Key (a KeyFunc, for example) is safe for concurrent use.
//
// Parse is ParseContext with context.Background().
func (p *Parser) Parse(token string, dst any) (*Token, error) {
	return p.ParseContext(context.Background(), token, dst)
}

// ParseContext is Parse with a context. A Key or DecryptionKey that is a
// jose.KeyFuncContext is called with ctx, so a key lookup that blocks (a
// JWKS fetch, for example) honours its cancellation and deadline. Once
// ctx is done, ParseContext stops and returns an error wrapping
// ctx.Err().
func (p *Parser) ParseContext(ctx context.Context, token string, dst any) (*Token, error) {
	if len(p.Algorithms) == 0 {
		return nil, errors.New("jwt: Parser.Algorithms is required")
	}
	token = strings.TrimSpace(token)
	t := &Token{}
	var payload []byte
	switch strings.Count(token, ".") {
	case 2:
		if p.Key == nil {
			return nil, errors.New("jwt: Parser.Key is required")
		}
		pl, h, err := jose.VerifyCompactContext(ctx, token, p.Key, p.Algorithms...)
		if err != nil {
			return nil, err
		}
		payload, t.Header = pl, h
	case 4:
		if p.DecryptionKey == nil || len(p.KeyAlgorithms) == 0 {
			return nil, errors.New("jwt: encrypted token, but Parser has no DecryptionKey and KeyAlgorithms")
		}
		pt, eh, err := jose.DecryptCompactContext(ctx, token, p.DecryptionKey, &jose.DecryptOptions{
			KeyAlgorithms:     p.KeyAlgorithms,
			ContentEncryption: p.ContentEncryption,
		})
		if err != nil {
			return nil, err
		}
		t.EncryptionHeader = eh
		if strings.EqualFold(eh.ContentType, "JWT") {
			if p.Key == nil {
				return nil, errors.New("jwt: Parser.Key is required for nested tokens")
			}
			pl, h, err := jose.VerifyCompactContext(ctx, string(pt), p.Key, p.Algorithms...)
			if err != nil {
				return nil, err
			}
			payload, t.Header = pl, h
		} else {
			if !p.AllowEncryptedOnly {
				return nil, errors.New("jwt: encrypted token is not signed (set AllowEncryptedOnly to accept)")
			}
			payload, t.Header = pt, eh
		}
	default:
		return nil, errors.New("jwt: malformed token")
	}
	if p.Type != "" && !typeMatches(t.Header.Type, p.Type) {
		return nil, fmt.Errorf("%w: %q", ErrType, t.Header.Type)
	}
	present, err := members(payload)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(payload, &t.Claims); err != nil {
		return nil, fmt.Errorf("jwt: claims: %v", err)
	}
	t.Raw = payload
	if err := p.validate(&t.Claims, present); err != nil {
		return nil, err
	}
	if dst != nil {
		if err := json.Unmarshal(payload, dst); err != nil {
			return nil, fmt.Errorf("jwt: claims: %v", err)
		}
	}
	return t, nil
}

func typeMatches(got, want string) bool {
	norm := func(s string) string {
		s = strings.ToLower(s)
		if !strings.Contains(s, "/") {
			s = "application/" + s
		}
		return s
	}
	return norm(got) == norm(want)
}

func (p *Parser) validate(c *Claims, present map[string]bool) error {
	now := time.Now()
	if p.Now != nil {
		now = p.Now()
	}
	if p.RequireExpiry && c.ExpiresAt == nil {
		return fmt.Errorf("%w: exp", ErrMissingClaim)
	}
	if p.MaxAge > 0 && c.IssuedAt == nil {
		return fmt.Errorf("%w: iat", ErrMissingClaim)
	}
	for _, r := range p.Required {
		if !present[r] {
			return fmt.Errorf("%w: %s", ErrMissingClaim, r)
		}
	}
	if c.ExpiresAt != nil && !now.Before(c.ExpiresAt.Add(p.Leeway)) {
		return fmt.Errorf("%w (at %s)", ErrExpired, c.ExpiresAt.Format(time.RFC3339))
	}
	if c.NotBefore != nil && now.Add(p.Leeway).Before(c.NotBefore.Time) {
		return fmt.Errorf("%w (until %s)", ErrNotYetValid, c.NotBefore.Format(time.RFC3339))
	}
	if c.IssuedAt != nil {
		if now.Add(p.Leeway).Before(c.IssuedAt.Time) {
			return ErrIssuedInFuture
		}
		if p.MaxAge > 0 && now.Sub(c.IssuedAt.Time) > p.MaxAge+p.Leeway {
			return ErrTooOld
		}
	}
	if p.Issuer != "" && c.Issuer != p.Issuer {
		return fmt.Errorf("%w: %q", ErrIssuer, c.Issuer)
	}
	if p.Audience != "" && !c.Audience.Contains(p.Audience) {
		return fmt.Errorf("%w: %q", ErrAudience, []string(c.Audience))
	}
	if p.Subject != "" && c.Subject != p.Subject {
		return fmt.Errorf("%w: %q", ErrSubject, c.Subject)
	}
	return nil
}

// registered lists the claim names of RFC 7519 section 4.1, keyed by
// their folded form.
var registered = map[string]string{"ISS": "iss", "SUB": "sub", "AUD": "aud", "EXP": "exp", "NBF": "nbf", "IAT": "iat", "JTI": "jti"}

// foldName folds s the way encoding/json matches member names to struct
// fields (bytes.EqualFold: ASCII upper case, Unicode simple folding).
func foldName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < utf8.RuneSelf {
			if 'a' <= r && r <= 'z' {
				r -= 'a' - 'A'
			}
			b.WriteRune(r)
			continue
		}
		// The smallest rune of the fold orbit.
		for {
			r2 := unicode.SimpleFold(r)
			if r2 <= r {
				r = r2
				break
			}
			r = r2
		}
		b.WriteRune(r)
	}
	return b.String()
}

// members returns the top-level member names of a JSON object, each
// mapped to whether its value is not null: a claim whose value is null
// counts as absent (RFC 7519 gives null no meaning for any registered
// claim, and encoding/json leaves the field unset for it). It rejects
// duplicates (RFC 7519 section 4), and, because encoding/json matches
// names to struct fields case-insensitively, two names that differ only
// in case and a name that differs from a registered claim only in case
// (such as "EXP", which would otherwise override "exp").
func members(b []byte) (map[string]bool, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	t, err := dec.Token()
	if err != nil {
		return nil, errors.New("jwt: claims are not JSON")
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return nil, errors.New("jwt: claims are not a JSON object")
	}
	m := map[string]bool{}
	seen := map[string]bool{}
	folded := map[string]string{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, errors.New("jwt: claims are not valid JSON")
		}
		name, _ := t.(string)
		if seen[name] {
			return nil, fmt.Errorf("jwt: duplicate claim %q", name)
		}
		seen[name] = true
		f := foldName(name)
		if r, ok := registered[f]; ok && r != name {
			return nil, fmt.Errorf("jwt: claim %q differs from the registered claim %q only in case", name, r)
		}
		if other, ok := folded[f]; ok {
			return nil, fmt.Errorf("jwt: claims %q and %q differ only in case", other, name)
		}
		folded[f] = name
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, errors.New("jwt: claims are not valid JSON")
		}
		m[name] = !bytes.Equal(v, []byte("null"))
	}
	return m, nil
}

// ParseUnverified decodes a token's header and claims without checking the
// signature. Use it only to route a token (for example to find its issuer)
// before verifying it with a Parser.
func ParseUnverified(token string, dst any) (*jose.Header, error) {
	j, err := jose.ParseJWS([]byte(strings.TrimSpace(token)))
	if err != nil {
		return nil, err
	}
	if len(j.Signatures) != 1 || j.Signatures[0].Protected == nil {
		return nil, errors.New("jwt: malformed token")
	}
	if dst != nil {
		if _, err := members(j.UnverifiedPayload()); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(j.UnverifiedPayload(), dst); err != nil {
			return nil, fmt.Errorf("jwt: claims: %v", err)
		}
	}
	return j.Signatures[0].Protected, nil
}
