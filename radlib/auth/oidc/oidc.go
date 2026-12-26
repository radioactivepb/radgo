// Package oidc is an OpenID Connect relying party: discovery (OpenID
// Connect Discovery 1.0), a JWKS cache that follows key rotation, ID token
// validation (OpenID Connect Core 1.0 section 3.1.3.7, with nonce,
// at_hash, c_hash, azp and max_age checks), the UserInfo endpoint, and
// RP-initiated logout URLs.
//
// It builds on auth/oauth2 for the authorization code flow and on
// auth/jose for signatures:
//
//	p, err := oidc.Discover(ctx, "https://accounts.example.com")
//	cfg := p.OAuth2Config(clientID, secret, redirectURL, "openid", "email")
//	// ... authorization code flow with a nonce, then:
//	idt, err := p.Verifier(clientID).Verify(ctx, tok.IDToken)
//	err = idt.VerifyNonce(nonce)
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), with one large exception: [Verifier.Verify], the
// call that checks an ID token and so the main one of the package, is still
// Experimental. It leaves the nonce to the caller, who can forget it, and may
// take options that check it.
//
// Checked with the OIDC Core at_hash/c_hash
// examples and tried against Keycloak 26.8.4 and Dex (the module of
// December 2026), each run locally: discovery, ID tokens signed with
// RS256, RS384, RS512, PS256, PS384, PS512, ES256, ES384, ES512 and EdDSA
// (Ed25519) from Keycloak and RS256 from Dex, tampered, unsigned, expired
// and misdirected tokens, Dex's key rotation, UserInfo and Keycloak's
// logout. Not run against Google, Microsoft or another hosted provider,
// nor the OpenID conformance suite; back-channel logout and signed or
// encrypted ID tokens and UserInfo (JWE) are not supported.
package oidc

import (
	"bytes"
	"context"
	"crypto"
	_ "crypto/sha256"
	_ "crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/auth/jose"
	"git.radon.win/radon/radgo/radlib/auth/oauth2"
	"git.radon.win/radon/radgo/radlib/internal/securehttp"
)

// Provider is a discovered OpenID provider.
type Provider struct {
	oauth2.ServerMetadata
	UserInfoEndpoint                 string   `json:"userinfo_endpoint,omitempty"`
	EndSessionEndpoint               string   `json:"end_session_endpoint,omitempty"`
	IDTokenSigningAlgValuesSupported []string `json:"id_token_signing_alg_values_supported,omitempty"`
	ClaimsSupported                  []string `json:"claims_supported,omitempty"`

	// Keys is the provider's JWKS, fetched on demand.
	Keys *RemoteKeySet `json:"-"`

	// AllowInsecureAuth allows UserInfo to send the access token over plain
	// http to a host other than loopback. False refuses it with
	// oauth2.ErrInsecureAuth. OAuth2Config copies it to
	// oauth2.Config.AllowInsecureAuth. A redirect from https to plain http
	// is refused either way.
	AllowInsecureAuth bool `json:"-"`

	client *http.Client
}

// Discover fetches the provider's configuration from
// <issuer>/.well-known/openid-configuration and checks that its issuer
// matches exactly. The context's oauth2.HTTPClientKey client is used if
// set. A redirect from https to plain http is refused.
//
// Experimental: it may take options, such as for providers whose issuer is
// a template.
func Discover(ctx context.Context, issuer string) (*Provider, error) {
	client := http.DefaultClient
	if hc, ok := ctx.Value(oauth2.HTTPClientKey).(*http.Client); ok && hc != nil {
		client = hc
	}
	m, err := oauth2.FetchMetadata(ctx, client, issuer, "openid-configuration")
	if err != nil {
		return nil, err
	}
	p := &Provider{ServerMetadata: *m, client: client}
	raw, _ := json.Marshal(m.Raw)
	if err := json.Unmarshal(raw, p); err != nil {
		return nil, err
	}
	p.ServerMetadata.Raw = m.Raw
	if p.JWKSURI == "" {
		return nil, errors.New("oidc: provider has no jwks_uri")
	}
	p.Keys = NewRemoteKeySet(p.JWKSURI, client)
	return p, nil
}

// OAuth2Config returns an oauth2.Config for this provider, with its
// AllowInsecureAuth.
func (p *Provider) OAuth2Config(clientID, clientSecret, redirectURL string, scopes ...string) *oauth2.Config {
	c := p.ServerMetadata.Config(clientID, clientSecret, redirectURL, scopes...)
	c.HTTPClient = p.client
	c.AllowInsecureAuth = p.AllowInsecureAuth
	return c
}

// Verifier returns an ID token verifier for clientID that uses the
// provider's keys and advertised algorithms.
func (p *Provider) Verifier(clientID string) *Verifier {
	return &Verifier{
		Issuer:     p.Issuer,
		ClientID:   clientID,
		Keys:       p.Keys,
		Algorithms: supportedAlgs(p.IDTokenSigningAlgValuesSupported),
	}
}

var allSigAlgs = []string{jose.RS256, jose.RS384, jose.RS512, jose.PS256, jose.PS384, jose.PS512,
	jose.ES256, jose.ES384, jose.ES512, jose.EdDSA, jose.Ed25519}

// supportedAlgs keeps the advertised asymmetric algorithms this package
// can verify; with none advertised it is RS256, the OIDC default. HMAC is
// left out because ID tokens signed with the client secret need a
// different key.
func supportedAlgs(adv []string) []string {
	if len(adv) == 0 {
		return []string{jose.RS256}
	}
	var out []string
	for _, a := range adv {
		for _, s := range allSigAlgs {
			if a == s {
				out = append(out, a)
			}
		}
	}
	return out
}

// DefaultFetchTimeout bounds one JWKS fetch when RemoteKeySet.Client has
// no Timeout of its own.
const DefaultFetchTimeout = 30 * time.Second

// RemoteKeySet is a provider's JWK Set, fetched from URL and cached. URL
// should be https: whoever can change the answer to a plain http request
// can forge ID tokens, and a plain http URL is fetched all the same, also
// when it is the jwks_uri of a provider found over https. A redirect from
// https to plain http is refused. It refetches when a token names a "kid"
// it does not have (key rotation), at most once per MinRefresh, and when
// the cache's max-age runs out. Only refetches for an unknown kid, and
// failed fetches, count against MinRefresh (10 seconds by default): a key
// that rotates in just after the cache was filled is found at once.
//
// A fetch runs in its own goroutine, detached from the ctx of the caller
// that started it: callers only wait for it (see KeySet), so one caller
// giving up neither stops the fetch nor decides its outcome. At most one
// fetch runs at a time per RemoteKeySet. It is bounded by Client.Timeout,
// or by DefaultFetchTimeout when the client has none.
type RemoteKeySet struct {
	URL string
	// Client makes the JWKS requests (default http.DefaultClient). Its
	// Timeout, when set, bounds each fetch instead of DefaultFetchTimeout.
	Client *http.Client
	// MinRefresh limits refetches triggered by unknown kids, so forged
	// tokens cannot make us hammer the provider. A longer one also delays
	// the discovery of a rotated key. Zero means 10 seconds; negative
	// means no limit, except that after a failed refresh the next still
	// waits 10 seconds.
	MinRefresh time.Duration
	// MaxAge is used when the response has no Cache-Control max-age
	// (default one hour).
	MaxAge time.Duration

	mu       sync.Mutex
	set      *jose.KeySet
	limited  time.Time // end of the last fetch that counts for MinRefresh
	failed   bool      // the last fetch failed
	expires  time.Time
	fetching *keyFetch // the fetch in flight, or nil
}

// defaultMinRefresh is what a zero MinRefresh means.
const defaultMinRefresh = 10 * time.Second

// keyFetch is one JWKS fetch. Callers that need keys while it runs wait
// for done (or for their own ctx) instead of starting another one.
type keyFetch struct {
	done   chan struct{} // closed when set and err are final
	set    *jose.KeySet
	err    error
	joined int  // callers that waited on done, including any that gave up; guarded by RemoteKeySet.mu, read by tests
	forKid bool // started for an unknown kid
}

// NewRemoteKeySet returns a key set backed by a JWKS URL.
func NewRemoteKeySet(jwksURL string, client *http.Client) *RemoteKeySet {
	return &RemoteKeySet{URL: jwksURL, Client: client}
}

// StaticKeySet returns a RemoteKeySet that never fetches.
func StaticKeySet(set *jose.KeySet) *RemoteKeySet {
	return &RemoteKeySet{set: set, expires: time.Now().Add(100 * 365 * 24 * time.Hour)}
}

// KeySet returns the cached keys, fetching them if the cache is empty or
// stale.
//
// When the cache has expired but holds keys, KeySet returns those keys
// at once and refreshes them in the background, so a slow or hung
// provider does not fail callers while usable keys are cached. A token
// whose kid is not among them waits for that refresh (Verifier.Verify
// does this), so key rotation still works; a token without a kid
// signed with a just-rotated key can fail until the refresh ends (OpenID
// Connect Core section 10.1 requires a kid once a set has several keys).
// A failed refresh keeps serving the old keys for another MinRefresh (10
// seconds when that is zero or negative).
//
// With no keys cached, KeySet waits for the fetch, but only until ctx is
// done, and then returns an error wrapping ctx.Err(). At most one fetch
// runs at a time, and it runs detached from ctx, so it goes on after
// the caller gives up and its result is cached for later callers.
func (r *RemoteKeySet) KeySet(ctx context.Context) (*jose.KeySet, error) {
	return r.load(ctx, true, func() bool {
		return r.set != nil && time.Now().Before(r.expires)
	})
}

// keyFunc resolves keys for one verification, refetching once for an
// unknown kid. ctx is the one passed to jose's VerifyContext, so a
// cancelled Verify stops waiting for a slow JWKS fetch (the fetch itself
// goes on; see KeySet).
func (r *RemoteKeySet) keyFunc() jose.KeyFuncContext {
	return func(ctx context.Context, h *jose.Header) (any, error) {
		set, err := r.KeySet(ctx)
		if err != nil {
			return nil, err
		}
		if h.KeyID == "" || len(set.LookupKeyID(h.KeyID)) > 0 {
			return set, nil
		}
		// The cached keys lack this kid, so wait for a refetch.
		return r.load(ctx, false, func() bool {
			if r.fetching != nil {
				return false // join it: it may bring the new key
			}
			min := r.MinRefresh
			if min == 0 || min < 0 && r.failed {
				min = defaultMinRefresh
			}
			return r.set != nil && time.Since(r.limited) < min
		})
	}
}

// load returns r.set when cached (called with r.mu held) reports true.
// Otherwise it makes sure a fetch is in flight and, if staleOK is set and
// keys are cached, returns them at once; else it waits for the fetch or
// for ctx, returning an error wrapping ctx.Err() if ctx ends first.
func (r *RemoteKeySet) load(ctx context.Context, staleOK bool, cached func() bool) (*jose.KeySet, error) {
	r.mu.Lock()
	if cached() {
		set := r.set
		r.mu.Unlock()
		return set, nil
	}
	if r.URL == "" {
		set := r.set
		r.mu.Unlock()
		if set == nil {
			return nil, errors.New("oidc: no JWKS URL")
		}
		return set, nil
	}
	f := r.fetching
	if f == nil {
		// Only keyFunc, looking for an unknown kid, asks for keys
		// newer than the cached ones (!staleOK).
		f = &keyFetch{done: make(chan struct{}), forKid: !staleOK && r.set != nil}
		r.fetching = f
		// Detached: the fetch keeps ctx's values but not its
		// cancellation, so whether it counts never depends on one
		// caller. fetch bounds it with its own timeout.
		go r.fetch(context.WithoutCancel(ctx), f)
	}
	if staleOK && r.set != nil {
		set := r.set
		r.mu.Unlock()
		return set, nil
	}
	f.joined++
	r.mu.Unlock()
	select {
	case <-f.done:
		return f.set, f.err
	case <-ctx.Done():
		select {
		case <-f.done: // both ready: the result wins
			return f.set, f.err
		default:
		}
		return nil, fmt.Errorf("oidc: waiting for JWKS fetch: %w", ctx.Err())
	}
}

// fetch runs f, bounded by the fetch timeout and without holding r.mu,
// then records the result and wakes the callers waiting on f. It is the
// body of the fetch goroutine, so it recovers a panic (from a custom
// Client.Transport, say) as a failed fetch rather than crash the program.
func (r *RemoteKeySet) fetch(ctx context.Context, f *keyFetch) {
	timeout := DefaultFetchTimeout
	if r.Client != nil && r.Client.Timeout > 0 {
		timeout = r.Client.Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	set, age, err := r.safeDownload(ctx)

	now := time.Now()
	r.mu.Lock()
	r.fetching = nil
	r.failed = err != nil
	// A fetch for an unknown kid and a failed fetch count for
	// MinRefresh, and a failed refresh keeps the old keys for another
	// MinRefresh. Otherwise, while the provider is unreachable or hangs,
	// every token (or every forged token with an unknown kid) would
	// start a new request.
	if f.forKid || err != nil {
		r.limited = now
	}
	switch {
	case err == nil:
		r.set, r.expires = set, now.Add(age)
		f.set = set
	case r.set == nil:
		f.err = err
	default:
		min := r.MinRefresh
		if min <= 0 {
			min = defaultMinRefresh
		}
		if until := now.Add(min); until.After(r.expires) && until.After(now) {
			r.expires = until
		}
		f.set = r.set // keep serving the old keys
	}
	r.mu.Unlock()
	close(f.done)
}

// safeDownload is download with a panic turned into an error.
func (r *RemoteKeySet) safeDownload(ctx context.Context) (set *jose.KeySet, age time.Duration, err error) {
	defer func() {
		if p := recover(); p != nil {
			set, age, err = nil, 0, fmt.Errorf("oidc: JWKS fetch panicked: %v", p)
		}
	}()
	return r.download(ctx)
}

// download fetches and parses the JWKS and returns it with its cache
// lifetime. It touches no cached state.
func (r *RemoteKeySet) download(ctx context.Context) (*jose.KeySet, time.Duration, error) {
	client := r.Client
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, "GET", r.URL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/jwk-set+json, application/json")
	resp, err := securehttp.Client(client).Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("oidc: fetching JWKS: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("oidc: fetching JWKS: %w", err)
	}
	if resp.StatusCode != 200 {
		return nil, 0, fmt.Errorf("oidc: JWKS: HTTP %d", resp.StatusCode)
	}
	set, _, err := jose.ParseKeySet(body)
	if err != nil {
		return nil, 0, fmt.Errorf("oidc: JWKS: %w", err)
	}
	age := r.MaxAge
	if age == 0 {
		age = time.Hour
	}
	for _, d := range strings.Split(resp.Header.Get("Cache-Control"), ",") {
		d = strings.TrimSpace(d)
		if v, ok := strings.CutPrefix(d, "max-age="); ok {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				age = time.Duration(n) * time.Second
			}
		}
	}
	if age < time.Minute {
		age = time.Minute
	}
	return set, age, nil
}

// Verifier validates ID tokens.
type Verifier struct {
	Issuer   string
	ClientID string
	// Keys supplies the provider keys.
	Keys *RemoteKeySet
	// Algorithms lists accepted signing algorithms.
	Algorithms []string
	// Leeway is the allowed clock skew. Zero means one minute; negative
	// means none.
	Leeway time.Duration
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
	// MaxAge, when non-zero, requires auth_time and rejects
	// authentications older than this (the max_age request parameter).
	MaxAge time.Duration
	// SkipClientIDCheck skips the audience and azp checks (for tokens
	// meant for other clients, which is rarely right).
	SkipClientIDCheck bool
	// AuthorizedParties lists other clients accepted in azp, such as a
	// phone app that asks for ID tokens for this backend; nil means only
	// ClientID. The audience must still contain ClientID.
	AuthorizedParties []string
}

// IDToken is a verified ID token.
type IDToken struct {
	Issuer          string
	Subject         string
	Audience        []string
	Expiry          time.Time
	IssuedAt        time.Time
	AuthTime        time.Time // zero if absent
	Nonce           string
	AuthorizedParty string   // azp
	ACR             string   // acr
	AMR             []string // amr
	AccessTokenHash string   // at_hash
	CodeHash        string   // c_hash
	// SigningAlgorithm is the "alg" that signed the token.
	SigningAlgorithm string

	raw json.RawMessage
}

// Claims unmarshals the token's claims into v (for "email", "name" and
// other provider-specific claims).
func (t *IDToken) Claims(v any) error { return json.Unmarshal(t.raw, v) }

type idClaims struct {
	Iss      string          `json:"iss"`
	Sub      string          `json:"sub"`
	Aud      json.RawMessage `json:"aud"`
	Exp      *float64        `json:"exp"`
	Iat      *float64        `json:"iat"`
	AuthTime *float64        `json:"auth_time"`
	Nonce    string          `json:"nonce"`
	Azp      string          `json:"azp"`
	Acr      string          `json:"acr"`
	Amr      []string        `json:"amr"`
	AtHash   string          `json:"at_hash"`
	CHash    string          `json:"c_hash"`
}

// unix converts a NumericDate. Values outside years 1 to 9999 are
// refused: converting them to int64 seconds and adding the leeway
// overflows, which turned an iat far in the future into one in the past.
func unix(name string, f float64) (time.Time, error) {
	if !(f >= -62135596800 && f <= 253402300799) {
		return time.Time{}, fmt.Errorf("oidc: ID token %s out of range", name)
	}
	sec := int64(f)
	return time.Unix(sec, int64((f-float64(sec))*1e9)), nil
}

// Verify checks an ID token's signature and claims (OpenID Connect Core
// section 3.1.3.7) and returns them. The token must be a compact JWS
// signed with one of Algorithms (RS256 when empty) by a key from Keys;
// ctx bounds any JWKS fetch. iss must equal Issuer exactly, sub must be
// present and aud must contain ClientID; azp, when present, must be
// ClientID or one of AuthorizedParties, and a token with several audiences
// must have one (SkipClientIDCheck leaves out these audience and azp
// checks). A token whose "typ" header says it is an access token (at+jwt,
// RFC 9068) or a logout token (logout+jwt) is refused; another typ, or
// none, is accepted. exp and iat are required;
// exp, iat and auth_time are NumericDates in seconds since the Unix
// epoch, and values outside years 1 to 9999 are refused. Expiry,
// issued-in-the-future and MaxAge checks allow Leeway (one minute when
// zero). The nonce is not checked here: call IDToken.VerifyNonce.
//
// ctx bounds how long Verify waits for a JWKS fetch (see
// RemoteKeySet.KeySet); once it is done, Verify stops and returns an
// error wrapping ctx.Err(). The fetch itself runs on, detached. A token with no "kid" is checked
// against every key of its algorithm's type in the set, at most
// jose.DefaultMaxCandidateKeys of them; with more, Verify fails with an
// error wrapping jose.ErrTooLarge (OpenID Connect Core section 10.1
// requires a "kid" when the set has several keys).
//
// Every failure returns a non-nil error and a nil token. Verify is safe
// for concurrent use as long as the Verifier's fields are not changed.
//
// Experimental: it may take options that check the nonce, which is now
// left to the caller.
func (v *Verifier) Verify(ctx context.Context, rawIDToken string) (*IDToken, error) {
	if v.Keys == nil {
		return nil, errors.New("oidc: Verifier has no keys")
	}
	// An empty Issuer or ClientID would match a token that leaves out iss
	// or carries an empty aud, so they are never treated as "any".
	if v.Issuer == "" {
		return nil, errors.New("oidc: Verifier.Issuer is required")
	}
	if v.ClientID == "" && !v.SkipClientIDCheck {
		return nil, errors.New("oidc: Verifier.ClientID is required (or set SkipClientIDCheck)")
	}
	rawIDToken = strings.TrimSpace(rawIDToken)
	if strings.HasPrefix(rawIDToken, "{") || strings.Count(rawIDToken, ".") != 2 {
		return nil, errors.New("oidc: ID token must use the compact serialization")
	}
	algs := v.Algorithms
	if len(algs) == 0 {
		algs = []string{jose.RS256}
	}
	j, err := jose.ParseJWS([]byte(rawIDToken))
	if err != nil {
		return nil, fmt.Errorf("oidc: %w", err)
	}
	payload, sig, err := j.VerifyContext(ctx, v.Keys.keyFunc(), &jose.VerifyOptions{Algorithms: algs})
	if err != nil {
		return nil, fmt.Errorf("oidc: %w", err)
	}
	// Signed by the same keys and with much the same claims, but not
	// proof of a sign-in (RFC 8725 section 3.11).
	switch strings.TrimPrefix(strings.ToLower(sig.Protected.Type), "application/") {
	case "at+jwt", "logout+jwt":
		return nil, fmt.Errorf("oidc: token of type %q is not an ID token", sig.Protected.Type)
	}
	if err := checkClaimNames(payload); err != nil {
		return nil, err
	}
	var c idClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, fmt.Errorf("oidc: ID token claims: %v", err)
	}
	t := &IDToken{
		Issuer: c.Iss, Subject: c.Sub, Nonce: c.Nonce, AuthorizedParty: c.Azp, ACR: c.Acr, AMR: c.Amr,
		AccessTokenHash: c.AtHash, CodeHash: c.CHash, raw: payload, SigningAlgorithm: sig.Protected.Algorithm,
	}
	if len(c.Aud) > 0 {
		var one string
		if json.Unmarshal(c.Aud, &one) == nil {
			t.Audience = []string{one}
		} else if err := json.Unmarshal(c.Aud, &t.Audience); err != nil {
			return nil, errors.New(`oidc: "aud" is neither a string nor an array`)
		}
	}
	if c.Iss != v.Issuer {
		return nil, fmt.Errorf("oidc: issuer %q, want %q", c.Iss, v.Issuer)
	}
	if c.Sub == "" {
		return nil, errors.New("oidc: ID token without sub")
	}
	if !v.SkipClientIDCheck {
		found := false
		for _, a := range t.Audience {
			if a == v.ClientID {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("oidc: ID token audience %q does not include %q", t.Audience, v.ClientID)
		}
		if c.Azp != "" && c.Azp != v.ClientID && !slices.Contains(v.AuthorizedParties, c.Azp) {
			return nil, fmt.Errorf("oidc: azp %q is not this client or an authorized party", c.Azp)
		}
		if len(t.Audience) > 1 && c.Azp == "" {
			return nil, errors.New("oidc: ID token with several audiences has no azp")
		}
	}
	if c.Exp == nil || c.Iat == nil {
		return nil, errors.New("oidc: ID token without exp or iat")
	}
	if t.Expiry, err = unix("exp", *c.Exp); err != nil {
		return nil, err
	}
	if t.IssuedAt, err = unix("iat", *c.Iat); err != nil {
		return nil, err
	}
	now := time.Now()
	if v.Now != nil {
		now = v.Now()
	}
	leeway := v.Leeway
	switch {
	case leeway == 0:
		leeway = time.Minute
	case leeway < 0:
		leeway = 0
	}
	if !now.Before(t.Expiry.Add(leeway)) {
		return nil, fmt.Errorf("oidc: ID token expired at %s", t.Expiry.Format(time.RFC3339))
	}
	if now.Add(leeway).Before(t.IssuedAt) {
		return nil, errors.New("oidc: ID token issued in the future")
	}
	if c.AuthTime != nil {
		if t.AuthTime, err = unix("auth_time", *c.AuthTime); err != nil {
			return nil, err
		}
	}
	if v.MaxAge > 0 {
		if c.AuthTime == nil {
			return nil, errors.New("oidc: max_age requested but auth_time is missing")
		}
		if now.Sub(t.AuthTime) > v.MaxAge+leeway {
			return nil, errors.New("oidc: authentication is older than max_age")
		}
	}
	return t, nil
}

// VerifyNonce compares the nonce claim with the one sent in the
// authorization request. Always call it when you sent a nonce. An ID
// token from a refresh has none (OpenID Connect Core section 12.2).
func (t *IDToken) VerifyNonce(nonce string) error {
	if nonce == "" || t.Nonce != nonce {
		return errors.New("oidc: nonce mismatch")
	}
	return nil
}

// VerifyAccessToken checks at_hash against an access token issued with the
// ID token. A token without at_hash passes (it is optional in the code
// flow).
func (t *IDToken) VerifyAccessToken(accessToken string) error {
	if t.AccessTokenHash == "" {
		return nil
	}
	return checkHalfHash(t.SigningAlgorithm, accessToken, t.AccessTokenHash, "at_hash")
}

// VerifyCode checks c_hash against an authorization code (hybrid flow).
func (t *IDToken) VerifyCode(code string) error {
	if t.CodeHash == "" {
		return errors.New("oidc: ID token has no c_hash")
	}
	return checkHalfHash(t.SigningAlgorithm, code, t.CodeHash, "c_hash")
}

// HalfHash computes an OIDC left-half hash (at_hash, c_hash) of value for
// the signing algorithm alg.
func HalfHash(alg, value string) (string, error) {
	var h crypto.Hash
	switch {
	case strings.HasSuffix(alg, "256"):
		h = crypto.SHA256
	case strings.HasSuffix(alg, "384"):
		h = crypto.SHA384
	case strings.HasSuffix(alg, "512"), alg == jose.EdDSA, alg == jose.Ed25519:
		// Ed25519 uses SHA-512 (OpenID Connect Core errata).
		h = crypto.SHA512
	default:
		return "", fmt.Errorf("oidc: no hash for algorithm %q", alg)
	}
	hh := h.New()
	hh.Write([]byte(value))
	sum := hh.Sum(nil)
	return base64.RawURLEncoding.EncodeToString(sum[:len(sum)/2]), nil
}

func checkHalfHash(alg, value, want, name string) error {
	got, err := HalfHash(alg, value)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("oidc: %s does not match", name)
	}
	return nil
}

// UserInfo is a UserInfo response. Common claims are fields; Claims
// decodes the rest.
type UserInfo struct {
	Subject string `json:"sub"`
	Email   string `json:"email,omitempty"`
	// EmailVerified is the email_verified claim; the strings "true" and
	// "false", which some providers send, count as the booleans.
	EmailVerified bool   `json:"email_verified,omitempty"`
	Name          string `json:"name,omitempty"`
	Picture       string `json:"picture,omitempty"`
	raw           json.RawMessage
}

// Claims unmarshals all claims into v.
func (u *UserInfo) Claims(v any) error { return json.Unmarshal(u.raw, v) }

// UserInfo calls the UserInfo endpoint with the token. When idt is not
// nil, the response's sub must match the ID token's (Core 5.3.2).
// Signed or encrypted UserInfo responses are not supported. A refusal
// wraps an *oauth2.Error with the status and, when the provider says it,
// the code, such as "invalid_token". An endpoint that is plain http is
// refused with oauth2.ErrInsecureAuth unless it is on this computer
// ("localhost" or a loopback IP address) or AllowInsecureAuth is set.
func (p *Provider) UserInfo(ctx context.Context, src oauth2.TokenSource, idt *IDToken) (*UserInfo, error) {
	if p.UserInfoEndpoint == "" {
		return nil, errors.New("oidc: provider has no userinfo_endpoint")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", p.UserInfoEndpoint, nil)
	if err != nil {
		return nil, err
	}
	if !p.AllowInsecureAuth && !securehttp.URL(req.URL) {
		return nil, fmt.Errorf("oidc: userinfo: %w: %s", oauth2.ErrInsecureAuth, req.URL.Scheme+"://"+req.URL.Host)
	}
	tok, err := src.Token(ctx)
	if err != nil {
		return nil, err
	}
	tok.SetAuthHeader(req)
	req.Header.Set("Accept", "application/json")
	client := p.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := securehttp.Client(client).Do(req)
	if err != nil {
		return nil, fmt.Errorf("oidc: userinfo: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("oidc: userinfo: %w", refusal(resp, body))
	}
	if ct := resp.Header.Get("Content-Type"); strings.HasPrefix(ct, "application/jwt") {
		return nil, errors.New("oidc: signed UserInfo responses are not supported")
	}
	u := &UserInfo{raw: body}
	// The outer EmailVerified takes the member from the embedded one.
	type plain UserInfo
	aux := struct {
		*plain
		EmailVerified any `json:"email_verified"`
	}{plain: (*plain)(u)}
	err = json.Unmarshal(body, &aux)
	switch v := aux.EmailVerified.(type) {
	case nil:
	case bool:
		u.EmailVerified = v
	case string:
		u.EmailVerified = v == "true"
	}
	if err != nil {
		return nil, fmt.Errorf("oidc: userinfo: %v", err)
	}
	if u.Subject == "" {
		return nil, errors.New("oidc: userinfo without sub")
	}
	if idt != nil && u.Subject != idt.Subject {
		return nil, errors.New("oidc: userinfo sub does not match the ID token")
	}
	return u, nil
}

// refusal reads an error response of a protected resource: the Bearer
// challenge (RFC 6750 section 3) or an OAuth error body.
func refusal(resp *http.Response, body []byte) *oauth2.Error {
	e := &oauth2.Error{StatusCode: resp.StatusCode, Body: body}
	var m struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if json.Unmarshal(body, &m) == nil {
		e.Code, e.Description = m.Error, m.Description
	}
	for _, h := range resp.Header.Values("WWW-Authenticate") {
		if code := authParam(h, "error"); code != "" {
			e.Code, e.Description = code, authParam(h, "error_description")
		}
	}
	return e
}

// authParam returns the value of the parameter name in an authentication
// challenge, or "".
func authParam(challenge, name string) string {
	_, rest, _ := strings.Cut(challenge, " ") // the scheme
	for rest != "" {
		key, val, ok := strings.Cut(rest, "=")
		if !ok {
			return ""
		}
		key = strings.Trim(key, " \t,")
		val = strings.TrimLeft(val, " \t")
		var v strings.Builder
		if quoted, ok := strings.CutPrefix(val, `"`); ok {
			i := 0
			for ; i < len(quoted) && quoted[i] != '"'; i++ {
				if quoted[i] == '\\' && i+1 < len(quoted) {
					i++
				}
				v.WriteByte(quoted[i])
			}
			rest = quoted[min(i+1, len(quoted)):]
		} else {
			token, after, _ := strings.Cut(val, ",")
			v.WriteString(strings.TrimSpace(token))
			rest = after
		}
		if strings.EqualFold(key, name) {
			return v.String()
		}
	}
	return ""
}

// EndSessionOptions are the parameters of a logout request, all optional.
type EndSessionOptions struct {
	// IDTokenHint is the ID token of the session to end. Providers ask
	// the user to confirm without it.
	IDTokenHint string
	// ClientID names the client, for a request without IDTokenHint.
	ClientID string
	// PostLogoutRedirectURL is where the provider sends the browser
	// afterwards; it must be registered with the provider.
	PostLogoutRedirectURL string
	// State comes back with that redirect.
	State string
}

// EndSessionURL builds an RP-initiated logout URL (OpenID Connect
// RP-Initiated Logout 1.0). A nil opt sends no parameters.
func (p *Provider) EndSessionURL(opt *EndSessionOptions) (string, error) {
	if p.EndSessionEndpoint == "" {
		return "", errors.New("oidc: provider has no end_session_endpoint")
	}
	var o EndSessionOptions
	if opt != nil {
		o = *opt
	}
	v := url.Values{}
	for k, val := range map[string]string{"id_token_hint": o.IDTokenHint, "client_id": o.ClientID,
		"post_logout_redirect_uri": o.PostLogoutRedirectURL, "state": o.State} {
		if val != "" {
			v.Set(k, val)
		}
	}
	if len(v) == 0 {
		return p.EndSessionEndpoint, nil
	}
	sep := "?"
	if strings.Contains(p.EndSessionEndpoint, "?") {
		sep = "&"
	}
	return p.EndSessionEndpoint + sep + v.Encode(), nil
}

// NonceOption returns an oauth2 option that adds a nonce to the
// authorization request. Generate the nonce with oauth2.GenerateState and
// keep it in the session for VerifyNonce.
func NonceOption(nonce string) oauth2.AuthCodeOption { return oauth2.SetParam("nonce", nonce) }

// MaxAgeOption adds max_age to the authorization request.
func MaxAgeOption(d time.Duration) oauth2.AuthCodeOption {
	return oauth2.SetParam("max_age", strconv.Itoa(int(d/time.Second)))
}

// knownClaims lists the claims Verify reads, keyed by their folded form.
var knownClaims = map[string]string{}

func init() {
	for _, n := range []string{"iss", "sub", "aud", "exp", "iat", "auth_time", "nonce", "azp", "acr", "amr", "at_hash", "c_hash"} {
		knownClaims[foldName(n)] = n
	}
}

// foldName folds s the way encoding/json matches member names to struct
// fields (ASCII upper case, Unicode simple folding to the smallest rune
// of the orbit).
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

// checkClaimNames rejects an ID token payload that has a duplicate member
// name, two names that differ only in case, or a name that differs only in
// case from a claim Verify reads. Claim names are case-sensitive, but
// encoding/json matches them to struct fields case-insensitively, so
// without this "NONCE" or "EXP" could stand in for or override "nonce"
// or "exp". It is the rule auth/jwt applies to its claims.
func checkClaimNames(payload []byte) error {
	dec := json.NewDecoder(bytes.NewReader(payload))
	t, err := dec.Token()
	if err != nil {
		return fmt.Errorf("oidc: ID token claims: %v", err)
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return errors.New("oidc: ID token claims are not a JSON object")
	}
	seen := map[string]string{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return fmt.Errorf("oidc: ID token claims: %v", err)
		}
		name := t.(string)
		f := foldName(name)
		if k, ok := knownClaims[f]; ok && k != name {
			return fmt.Errorf("oidc: claim %q differs from the claim %q only in case", name, k)
		}
		if other, ok := seen[f]; ok {
			if other == name {
				return fmt.Errorf("oidc: duplicate claim %q", name)
			}
			return fmt.Errorf("oidc: claims %q and %q differ only in case", other, name)
		}
		seen[f] = name
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return fmt.Errorf("oidc: ID token claims: %v", err)
		}
	}
	return nil
}
