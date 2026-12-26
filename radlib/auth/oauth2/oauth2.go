// Package oauth2 is an OAuth 2.0 client (RFC 6749) for apps and services:
// the authorization code grant with PKCE (RFC 7636), refresh tokens,
// client credentials, the device authorization grant (RFC 8628) for TVs
// and CLIs, a loopback redirect listener for desktop apps (RFC 8252),
// token revocation (RFC 7009), introspection (RFC 7662) and authorization
// server metadata (RFC 8414).
//
// Tokens plug into net/http: Config.Client returns an *http.Client whose
// requests carry the access token and refresh it when it expires.
//
// A desktop app signs a user in like this:
//
//	cfg := &oauth2.Config{ClientID: "...", AuthURL: "...", TokenURL: "...", Scopes: []string{"openid"}}
//	tok, err := cfg.AuthorizeLoopback(ctx, func(url string) error { return openBrowser(url) }, nil)
//	client := cfg.Client(ctx, tok)
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Tried against Keycloak 26.8.4 and Dex (the
// module of December 2026), each run locally: metadata, the code flow with
// PKCE through AuthorizeLoopback, confidential and public clients with
// each AuthStyle and a secret that needs escaping, the device grant,
// refresh with rotation, client credentials, Keycloak's revocation, both
// servers' introspection, and the tokens used for SMTP AUTH against
// Dovecot 2.3.21. Not run against Google, Microsoft, GitHub or another
// hosted provider.
package oauth2

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/securehttp"
)

// AuthStyle says how the client authenticates to the token endpoint.
type AuthStyle int

const (
	// AuthStyleAuto tries HTTP Basic first and, if the server answers
	// invalid_client or 401, form parameters. The style that worked is
	// remembered for the endpoint and client ID, and when the endpoint
	// later refuses it, the other is tried again.
	AuthStyleAuto AuthStyle = iota
	// AuthStyleHeader sends client_id and client_secret with HTTP Basic
	// (RFC 6749 section 2.3.1, the method servers must support).
	AuthStyleHeader
	// AuthStyleParams sends them as form parameters.
	AuthStyleParams
)

// Config describes a client registered with an authorization server.
// Its methods may be called from any goroutine while its fields are not
// being changed. A Config may be copied, to change a field for one use.
type Config struct {
	ClientID     string
	ClientSecret string // empty for public clients (desktop, mobile, SPA)

	// Issuer is the server's issuer identifier, if known (from
	// ServerMetadata or an OpenID provider). When set, AuthorizeLoopback
	// refuses a redirect whose "iss" parameter (RFC 9207) names another
	// server.
	Issuer string

	AuthURL       string // authorization endpoint
	TokenURL      string // token endpoint
	DeviceAuthURL string // device authorization endpoint (RFC 8628)
	RevokeURL     string // revocation endpoint (RFC 7009)
	IntrospectURL string // introspection endpoint (RFC 7662)

	RedirectURL string
	Scopes      []string
	// AuthStyle says how the client secret is sent. Zero means
	// AuthStyleAuto.
	AuthStyle AuthStyle

	// RequireIssuer makes AuthorizeLoopback refuse a redirect without an
	// "iss" parameter, which then must equal Issuer (RFC 9207 section
	// 2.4). ServerMetadata.Config sets it when the server says that it
	// sends one. An app that receives the redirect itself and calls
	// ParseRedirect has to check that "iss" is there. AuthorizeLoopback
	// fails when RequireIssuer is set and Issuer is empty.
	RequireIssuer bool

	// AllowInsecureAuth allows requests to the token, device
	// authorization, revocation and introspection endpoints over plain
	// http to a host other than loopback. False refuses them with
	// ErrInsecureAuth, since they carry the client secret, tokens and
	// codes. It is about these endpoints only: Client and Transport add the
	// token to whatever request the program makes, over plain http too.
	AllowInsecureAuth bool

	// HTTPClient sends the requests; nil means http.DefaultClient. A
	// client stored in the context under HTTPClientKey takes precedence.
	HTTPClient *http.Client
}

// styles remembers the AuthStyle that worked for an endpoint and client
// ID, for AuthStyleAuto. Each endpoint has its own entry, since a server's
// revocation endpoint, say, may accept what its token endpoint refuses.
// It is kept outside Config so that a Config holds no state and can be
// copied at any time.
var styles sync.Map // [2]string{endpoint, client ID} to AuthStyle

type ctxKey struct{}

// HTTPClientKey is the context key for an *http.Client that token,
// metadata and (in auth/oidc) discovery requests should use (handy in
// tests and behind proxies).
var HTTPClientKey ctxKey

// ErrInsecureAuth is matched by the error for an endpoint that is neither
// https nor http on "localhost" or a loopback IP address, when
// Config.AllowInsecureAuth is false. Nothing has been sent then.
var ErrInsecureAuth = errors.New("oauth2: refusing to send credentials without TLS")

// checkSecure returns an error matching ErrInsecureAuth unless c allows
// secrets to be sent to endpoint.
func (c *Config) checkSecure(endpoint string) error {
	if c.AllowInsecureAuth {
		return nil
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("oauth2: %w", err)
	}
	if securehttp.URL(u) {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInsecureAuth, u.Scheme+"://"+u.Host)
}

func (c *Config) httpClient(ctx context.Context) *http.Client {
	if hc, ok := ctx.Value(HTTPClientKey).(*http.Client); ok && hc != nil {
		return hc
	}
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

// Token is an OAuth 2.0 token response.
type Token struct {
	AccessToken  string    `json:"access_token"`
	TokenType    string    `json:"token_type,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	Expiry       time.Time `json:"expiry,omitzero"` // zero means none
	// Scope is the granted scope when the server reports it.
	Scope string `json:"scope,omitempty"`
	// IDToken is the OpenID Connect ID token, if any (verify it with
	// auth/oidc before trusting it).
	IDToken string `json:"id_token,omitempty"`

	// Extra holds the other members of the token response.
	Extra map[string]any `json:"extra,omitempty"`
}

// expiryDelta is how long before Expiry a token is treated as expired, so
// a request does not race the deadline.
const expiryDelta = 10 * time.Second

// Valid reports whether the token has an access token that has not
// expired (with a small safety margin).
func (t *Token) Valid() bool {
	return t != nil && t.AccessToken != "" && !t.expired()
}

func (t *Token) expired() bool {
	return !t.Expiry.IsZero() && !time.Now().Add(expiryDelta).Before(t.Expiry)
}

// Type returns the token type for the Authorization header, "Bearer" by
// default, with the canonical case for "bearer", "mac" and "dpop".
func (t *Token) Type() string {
	switch strings.ToLower(t.TokenType) {
	case "", "bearer":
		return "Bearer"
	case "mac":
		return "MAC"
	case "dpop":
		return "DPoP"
	}
	return t.TokenType
}

// SetAuthHeader sets the Authorization header on r.
func (t *Token) SetAuthHeader(r *http.Request) {
	r.Header.Set("Authorization", t.Type()+" "+t.AccessToken)
}

// Error is an error response from an OAuth endpoint (RFC 6749 section 5.2).
type Error struct {
	Code        string // error, such as "invalid_grant"
	Description string // error_description
	URI         string // error_uri
	StatusCode  int
	Body        []byte
}

// Error returns the error message.
func (e *Error) Error() string {
	s := "oauth2: " + e.Code
	if e.Code == "" {
		s = fmt.Sprintf("oauth2: HTTP %d", e.StatusCode)
		if e.StatusCode >= 300 && e.StatusCode <= 399 {
			s += " (redirects are not followed)"
		}
	}
	if e.Description != "" {
		s += ": " + e.Description
	}
	return s
}

// ErrNoRefreshToken is returned by Refresh with an empty refresh token,
// and by a RefreshingSource whose token has expired and has none. The user
// has to sign in again.
var ErrNoRefreshToken = errors.New("oauth2: no refresh token")

// PKCE helpers (RFC 7636).

// GenerateVerifier returns a new PKCE code verifier: 32 random bytes,
// base64url-encoded (43 characters).
func GenerateVerifier() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// S256Challenge returns the S256 code challenge for a verifier.
func S256Challenge(verifier string) string {
	s := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(s[:])
}

// GenerateState returns a random value for the "state" parameter.
func GenerateState() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// AuthCodeOption adds parameters to authorization and token requests.
type AuthCodeOption func(url.Values)

// SetParam sets a parameter, such as "prompt", "login_hint" or "nonce".
func SetParam(key, value string) AuthCodeOption {
	return func(v url.Values) { v.Set(key, value) }
}

// S256ChallengeOption adds the PKCE code challenge for verifier to an
// authorization URL.
func S256ChallengeOption(verifier string) AuthCodeOption {
	return func(v url.Values) {
		v.Set("code_challenge", S256Challenge(verifier))
		v.Set("code_challenge_method", "S256")
	}
}

// VerifierOption adds the PKCE code verifier to a code exchange.
func VerifierOption(verifier string) AuthCodeOption {
	return SetParam("code_verifier", verifier)
}

// AuthCodeURL returns the URL to send the user to. state protects against
// CSRF and must be checked when the redirect comes back (see
// ParseRedirect, which refuses an empty one; GenerateState makes one);
// pass S256ChallengeOption for PKCE (which every client should use).
func (c *Config) AuthCodeURL(state string, opts ...AuthCodeOption) string {
	v := url.Values{"response_type": {"code"}, "client_id": {c.ClientID}}
	if c.RedirectURL != "" {
		v.Set("redirect_uri", c.RedirectURL)
	}
	if len(c.Scopes) > 0 {
		v.Set("scope", strings.Join(c.Scopes, " "))
	}
	if state != "" {
		v.Set("state", state)
	}
	for _, o := range opts {
		o(v)
	}
	sep := "?"
	if strings.Contains(c.AuthURL, "?") {
		sep = "&"
	}
	return c.AuthURL + sep + v.Encode()
}

// Exchange trades an authorization code for a token. Pass VerifierOption
// with the PKCE verifier used for the authorization URL.
func (c *Config) Exchange(ctx context.Context, code string, opts ...AuthCodeOption) (*Token, error) {
	v := url.Values{"grant_type": {"authorization_code"}, "code": {code}}
	if c.RedirectURL != "" {
		v.Set("redirect_uri", c.RedirectURL)
	}
	for _, o := range opts {
		o(v)
	}
	return c.tokenRequest(ctx, v)
}

// Refresh uses a refresh token to get a new token. When the server does
// not send a new refresh token, the old one is kept in the result.
func (c *Config) Refresh(ctx context.Context, refreshToken string, opts ...AuthCodeOption) (*Token, error) {
	if refreshToken == "" {
		return nil, ErrNoRefreshToken
	}
	v := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}}
	for _, o := range opts {
		o(v)
	}
	t, err := c.tokenRequest(ctx, v)
	if err != nil {
		return nil, err
	}
	if t.RefreshToken == "" {
		t.RefreshToken = refreshToken
	}
	return t, nil
}

// ClientCredentials gets a token for the client itself (RFC 6749 section
// 4.4), using c.Scopes.
func (c *Config) ClientCredentials(ctx context.Context, opts ...AuthCodeOption) (*Token, error) {
	v := url.Values{"grant_type": {"client_credentials"}}
	if len(c.Scopes) > 0 {
		v.Set("scope", strings.Join(c.Scopes, " "))
	}
	for _, o := range opts {
		o(v)
	}
	return c.tokenRequest(ctx, v)
}

// PasswordCredentials uses the resource owner password grant. It is
// deprecated by OAuth 2.1 and only here for legacy servers.
//
// Experimental: it may be removed, as RFC 9700 section 2.4 says that this
// grant must not be used.
func (c *Config) PasswordCredentials(ctx context.Context, username, password string, opts ...AuthCodeOption) (*Token, error) {
	v := url.Values{"grant_type": {"password"}, "username": {username}, "password": {password}}
	if len(c.Scopes) > 0 {
		v.Set("scope", strings.Join(c.Scopes, " "))
	}
	for _, o := range opts {
		o(v)
	}
	return c.tokenRequest(ctx, v)
}

func (c *Config) tokenRequest(ctx context.Context, v url.Values) (*Token, error) {
	if c.TokenURL == "" {
		return nil, errors.New("oauth2: Config.TokenURL is empty")
	}
	body, err := c.post(ctx, c.TokenURL, v)
	if err != nil {
		return nil, err
	}
	return parseToken(body)
}

// post sends a form to an endpoint with client authentication and returns
// the body of a 2xx response that reports no error. It follows no
// redirect.
func (c *Config) post(ctx context.Context, endpoint string, v url.Values) ([]byte, error) {
	if err := c.checkSecure(endpoint); err != nil {
		return nil, err
	}
	// A 307 would send the secret and the token on to whatever origin it
	// names, and a 302 would turn the POST into a GET that can succeed
	// having done nothing, such as revoked nothing.
	hc := *c.httpClient(ctx)
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	try := func(s AuthStyle) ([]byte, error) {
		form := url.Values{}
		for k, vs := range v {
			form[k] = vs
		}
		if s == AuthStyleParams || c.ClientSecret == "" {
			form.Set("client_id", c.ClientID)
			if c.ClientSecret != "" {
				form.Set("client_secret", c.ClientSecret)
			}
		}
		req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		if s != AuthStyleParams && c.ClientSecret != "" {
			// RFC 6749 section 2.3.1: form-encode the parts first.
			req.SetBasicAuth(url.QueryEscape(c.ClientID), url.QueryEscape(c.ClientSecret))
		}
		resp, err := hc.Do(req)
		if err != nil {
			return nil, fmt.Errorf("oauth2: %w", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return nil, fmt.Errorf("oauth2: reading response: %w", err)
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return nil, parseError(resp, body)
		}
		// Some servers answer 200 to a request they refuse. An
		// introspection response ("active") is not such a refusal.
		if e := parseError(resp, body); e.Code != "" && !isIntrospection(body) {
			return nil, e
		}
		return body, nil
	}
	if c.AuthStyle != AuthStyleAuto {
		return try(c.AuthStyle)
	}
	if c.ClientSecret == "" {
		return try(AuthStyleHeader) // only client_id to send: no style to find
	}
	key := [2]string{endpoint, c.ClientID}
	first, second := AuthStyleHeader, AuthStyleParams
	seen, remembered := styles.Load(key)
	if remembered && seen == AuthStyleParams {
		first, second = second, first
	}
	body, err := try(first)
	var oe *Error
	if errors.As(err, &oe) && (oe.Code == "invalid_client" || oe.StatusCode == 401) {
		if remembered {
			styles.CompareAndDelete(key, seen)
		}
		first = second
		body, err = try(first)
	}
	if err == nil {
		styles.Store(key, first)
	}
	return body, err
}

func parseError(resp *http.Response, body []byte) *Error {
	e := &Error{StatusCode: resp.StatusCode, Body: body}
	var m struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
		URI         string `json:"error_uri"`
	}
	if json.Unmarshal(body, &m) == nil {
		e.Code, e.Description, e.URI = m.Error, m.Description, m.URI
	} else if v, err := url.ParseQuery(string(body)); err == nil {
		e.Code, e.Description, e.URI = v.Get("error"), v.Get("error_description"), v.Get("error_uri")
	}
	return e
}

func isIntrospection(body []byte) bool {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return false
	}
	_, ok := m["active"].(bool)
	return ok
}

// parseToken reads a token response. JSON is standard; some old servers
// (GitHub without Accept) answer form-encoded, which is accepted too.
func parseToken(body []byte) (*Token, error) {
	m := map[string]any{}
	if err := json.Unmarshal(body, &m); err != nil {
		v, err2 := url.ParseQuery(string(body))
		if err2 != nil || v.Get("access_token") == "" {
			return nil, fmt.Errorf("oauth2: cannot parse token response: %v", err)
		}
		m = map[string]any{}
		for k := range v {
			m[k] = v.Get(k)
		}
	}
	t := &Token{Extra: map[string]any{}}
	str := func(k string) string {
		s, _ := m[k].(string)
		return s
	}
	t.AccessToken = str("access_token")
	if t.AccessToken == "" {
		return nil, errors.New("oauth2: token response has no access_token")
	}
	t.TokenType = str("token_type")
	t.RefreshToken = str("refresh_token")
	t.Scope = str("scope")
	t.IDToken = str("id_token")
	if exp, ok := m["expires_in"]; ok {
		var secs float64
		switch e := exp.(type) {
		case float64:
			secs = e
		case string: // some servers quote it
			secs, _ = strconv.ParseFloat(e, 64)
		}
		// The upper bound (about 30 years) keeps a bogus value from
		// overflowing the duration into an expiry in the past.
		if secs > 0 && secs < 1e9 {
			t.Expiry = time.Now().Add(time.Duration(secs) * time.Second)
		}
	}
	for k, v := range m {
		switch k {
		case "access_token", "token_type", "refresh_token", "scope", "id_token", "expires_in":
		default:
			t.Extra[k] = v
		}
	}
	return t, nil
}

// TokenSource returns tokens, refreshing them as needed.
type TokenSource interface {
	Token(ctx context.Context) (*Token, error)
}

// refreshTimeout bounds one token fetch of a TokenSource, which runs
// apart from the contexts of the callers waiting for it.
const refreshTimeout = 30 * time.Second

// tokenCache holds a source's token and runs at most one fetch of a new
// one at a time. The fetch runs in its own goroutine, detached from the
// ctx of the caller that started it: a request given up after the server
// rotated the refresh token would lose the new one.
type tokenCache struct {
	mu       sync.Mutex
	tok      *Token
	fetching *tokenFetch // the fetch in flight, or nil
}

type tokenFetch struct {
	done chan struct{} // closed when tok and err are final
	tok  *Token
	err  error
}

// fetch waits for the fetch in flight, starting one with get if there is
// none, or until ctx ends. store, if not nil, is called with a new token
// before anyone gets it. fetch is called with c.mu held and releases it.
func (c *tokenCache) fetch(ctx context.Context, get func(context.Context) (*Token, error), store func(*Token)) (*Token, error) {
	f := c.fetching
	if f == nil {
		if err := ctx.Err(); err != nil {
			c.mu.Unlock()
			return nil, fmt.Errorf("oauth2: %w", err)
		}
		f = &tokenFetch{done: make(chan struct{})}
		c.fetching = f
		go c.run(context.WithoutCancel(ctx), f, get, store)
	}
	c.mu.Unlock()
	select {
	case <-f.done:
	case <-ctx.Done():
		select {
		case <-f.done: // both ready: the result wins
		default:
			return nil, fmt.Errorf("oauth2: waiting for a token: %w", ctx.Err())
		}
	}
	return f.tok, f.err
}

// run is the body of the fetch goroutine. get and store run without c.mu,
// so callers that arrive meanwhile wait for f, each with its own ctx. A
// panic in either is a failed fetch rather than the end of the program.
func (c *tokenCache) run(ctx context.Context, f *tokenFetch, get func(context.Context) (*Token, error), store func(*Token)) {
	defer close(f.done)
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	var tok *Token
	func() {
		defer func() {
			if p := recover(); p != nil {
				f.err = fmt.Errorf("oauth2: token fetch panicked: %v", p)
			}
		}()
		if tok, f.err = get(ctx); f.err == nil {
			f.tok = tok
			if store != nil {
				store(tok)
			}
		}
	}()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fetching = nil
	// A token is kept even when store panicked: the old refresh token
	// may be spent.
	if tok != nil {
		c.tok = tok
	}
	if f.err != nil {
		f.tok = nil
	}
}

// RefreshingSource is a TokenSource that refreshes its token with the
// refresh grant when it expires. It is safe for concurrent use, and only
// one refresh runs at a time. A refresh goes on when the context of the
// call that started it ends, so a rotated refresh token is not lost, and
// is bounded by 30 seconds; each call waits for it only as long as its
// own context lasts.
type RefreshingSource struct {
	cfg *Config
	// OnRefresh, when set, is called with each new token so the app can
	// store it (refresh tokens may rotate). Set it before the source is
	// used. It is called one token at a time, on the refresh's own
	// goroutine, before any caller gets the token; it must not call back
	// into the source.
	//
	// Experimental: it may take a context and return an error, so that a
	// failed save of the token can be reported.
	OnRefresh func(*Token)

	cache tokenCache
}

// TokenSource returns a refreshing source starting with tok.
func (c *Config) TokenSource(tok *Token) *RefreshingSource {
	return &RefreshingSource{cfg: c, cache: tokenCache{tok: tok}}
}

// Token returns a valid token, refreshing it first if it has expired.
func (s *RefreshingSource) Token(ctx context.Context) (*Token, error) {
	s.cache.mu.Lock()
	if tok := s.cache.tok; tok.Valid() {
		s.cache.mu.Unlock()
		return tok, nil
	}
	return s.refresh(ctx)
}

// ForceRefresh refreshes the token even if it looks valid (for example
// after the resource server rejected it). When a refresh is already
// running, it waits for that one.
func (s *RefreshingSource) ForceRefresh(ctx context.Context) (*Token, error) {
	s.cache.mu.Lock()
	return s.refresh(ctx)
}

// replace refreshes the token if it is still the one with the access
// token rejected, so requests rejected together share one refresh.
func (s *RefreshingSource) replace(ctx context.Context, rejected string) (*Token, error) {
	s.cache.mu.Lock()
	if tok := s.cache.tok; tok.Valid() && tok.AccessToken != rejected {
		s.cache.mu.Unlock()
		return tok, nil
	}
	return s.refresh(ctx)
}

// refresh gets a new token with the refresh token. It is called with
// s.cache.mu held and releases it.
func (s *RefreshingSource) refresh(ctx context.Context) (*Token, error) {
	tok := s.cache.tok
	if tok == nil || tok.RefreshToken == "" {
		s.cache.mu.Unlock()
		return nil, fmt.Errorf("oauth2: token expired: %w", ErrNoRefreshToken)
	}
	cfg, rt := *s.cfg, tok.RefreshToken // the fetch may outlast this call
	return s.cache.fetch(ctx, func(ctx context.Context) (*Token, error) { return cfg.Refresh(ctx, rt) }, s.OnRefresh)
}

// ClientCredentialsSource returns a TokenSource that fetches a new client
// credentials token whenever the current one expires, with opts on each
// request (such as the "audience" some providers ask for). It is safe for
// concurrent use; callers share one request, which runs and is waited for
// as a RefreshingSource's refresh does.
func (c *Config) ClientCredentialsSource(opts ...AuthCodeOption) TokenSource {
	return &ccSource{cfg: c, opts: opts}
}

type ccSource struct {
	cfg   *Config
	opts  []AuthCodeOption
	cache tokenCache
}

func (s *ccSource) Token(ctx context.Context) (*Token, error) {
	s.cache.mu.Lock()
	if tok := s.cache.tok; tok.Valid() {
		s.cache.mu.Unlock()
		return tok, nil
	}
	cfg := *s.cfg // the fetch may outlast this call
	return s.cache.fetch(ctx, func(ctx context.Context) (*Token, error) { return cfg.ClientCredentials(ctx, s.opts...) }, nil)
}

// StaticSource returns a TokenSource that always returns tok.
func StaticSource(tok *Token) TokenSource { return staticSource{tok} }

type staticSource struct{ t *Token }

func (s staticSource) Token(context.Context) (*Token, error) { return s.t, nil }

// Transport is an http.RoundTripper that adds the token from Source to
// each request. When a response is 401 with a Bearer "invalid_token"
// challenge and Source is a *RefreshingSource, the token is refreshed
// (once for requests rejected together) and the request is retried once,
// if it has no body or a GetBody to read the body again.
//
// When an http.Client follows a redirect, the token is added only if
// every hop so far, the new one included, has the same scheme, host and
// port as the request the caller made. A redirect to another host (a
// subdomain included), another port, or from https to http is sent
// without the token, and so is every later hop of that chain, even one
// back to the first host. This is stricter than net/http's rule for an
// Authorization header the caller set, which also allows subdomains. The
// chain is read from Request.Response, which http.Client sets on
// redirected requests.
//
// The token is sent to whatever URL the request names, plain http
// included: Config.AllowInsecureAuth covers only the authorization server's
// endpoints.
type Transport struct {
	Source TokenSource       // required
	Base   http.RoundTripper // nil means http.DefaultTransport
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	if !sameOriginChain(req) {
		// A redirect left the first host: send it on without the token.
		return base.RoundTrip(req)
	}
	tok, err := t.Source.Token(req.Context())
	if err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	r2 := req.Clone(req.Context())
	tok.SetAuthHeader(r2)
	resp, err := base.RoundTrip(r2)
	if err == nil && resp.Request == nil {
		// Keep the redirect chain readable for the next hop.
		resp.Request = r2
	}
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	rs, ok := t.Source.(*RefreshingSource)
	if !ok || (req.Body != nil && req.GetBody == nil) || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "invalid_token") {
		return resp, nil
	}
	nt, err := rs.replace(req.Context(), tok.AccessToken)
	if err != nil {
		return resp, nil
	}
	resp.Body.Close()
	r3 := req.Clone(req.Context())
	if req.GetBody != nil {
		if r3.Body, err = req.GetBody(); err != nil {
			return nil, err
		}
	}
	nt.SetAuthHeader(r3)
	resp, err = base.RoundTrip(r3)
	if err == nil && resp.Request == nil {
		resp.Request = r3
	}
	return resp, err
}

// sameOriginChain reports whether req and every request before it in its
// redirect chain have the same origin. A chain that cannot be read (a
// response without its Request) counts as leaving the origin.
func sameOriginChain(req *http.Request) bool {
	for r := req; r.Response != nil; {
		prev := r.Response.Request
		if prev == nil || prev.URL == nil || !sameOrigin(prev.URL, req.URL) {
			return false
		}
		r = prev
	}
	return true
}

// sameOrigin compares scheme, host (case-insensitively) and port, with
// the scheme's default port filled in.
func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil || !strings.EqualFold(a.Scheme, b.Scheme) || !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	return effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		return "80"
	case "https":
		return "443"
	}
	return ""
}

// Client returns an HTTP client that authenticates with tok and refreshes
// it when it expires. Its requests use the transport of the context's
// HTTPClientKey client, else of c.HTTPClient, if any. Like Transport, it
// sends the token to whatever URL a request names, plain http included.
func (c *Config) Client(ctx context.Context, tok *Token) *http.Client {
	return &http.Client{Transport: &Transport{Source: c.TokenSource(tok), Base: c.httpClient(ctx).Transport}}
}

// NewClient returns an HTTP client that adds tokens from src. The
// transport comes from the context's HTTPClientKey client, if set. Like
// Transport, it sends the token to whatever URL a request names, plain http
// included.
func NewClient(ctx context.Context, src TokenSource) *http.Client {
	var base http.RoundTripper
	if hc, ok := ctx.Value(HTTPClientKey).(*http.Client); ok && hc != nil {
		base = hc.Transport
	}
	return &http.Client{Transport: &Transport{Source: src, Base: base}}
}

// Revoke revokes a token (RFC 7009). hint is "access_token",
// "refresh_token" or "".
func (c *Config) Revoke(ctx context.Context, token, hint string) error {
	if c.RevokeURL == "" {
		return errors.New("oauth2: Config.RevokeURL is empty")
	}
	v := url.Values{"token": {token}}
	if hint != "" {
		v.Set("token_type_hint", hint)
	}
	_, err := c.post(ctx, c.RevokeURL, v)
	return err
}

// Introspection is an RFC 7662 introspection response. Every member but
// Active is optional, and left zero when the server does not send it.
type Introspection struct {
	// Active reports whether the token is valid now. The other fields
	// mean nothing when it is false.
	Active    bool
	Scope     string
	ClientID  string    // client_id
	Username  string    // username
	TokenType string    // token_type
	Expiry    time.Time // exp
	IssuedAt  time.Time // iat
	NotBefore time.Time // nbf
	Subject   string    // sub
	Audience  []string  // aud, which may be one string or a list
	Issuer    string    // iss
	ID        string    // jti
	// Raw holds the whole response.
	Raw map[string]any
}

// parseIntrospection reads an introspection response. Members of the
// wrong type are left zero; only "active" has to be a boolean, so a
// server's odd member never turns an inactive token into an error that
// a caller might ignore.
func parseIntrospection(body []byte) (*Introspection, error) {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("oauth2: introspection response: %w", err)
	}
	active, ok := m["active"].(bool)
	if !ok {
		return nil, errors.New(`oauth2: introspection response has no "active" boolean`)
	}
	str := func(k string) string {
		s, _ := m[k].(string)
		return s
	}
	date := func(k string) time.Time {
		f, ok := m[k].(float64)
		// Years 1 to 9999, so the conversion cannot overflow.
		if !ok || !(f >= -62135596800 && f <= 253402300799) {
			return time.Time{}
		}
		return time.Unix(int64(f), 0)
	}
	in := &Introspection{
		Active: active, Scope: str("scope"), ClientID: str("client_id"), Username: str("username"),
		TokenType: str("token_type"), Expiry: date("exp"), IssuedAt: date("iat"), NotBefore: date("nbf"),
		Subject: str("sub"), Issuer: str("iss"), ID: str("jti"), Raw: m,
	}
	switch aud := m["aud"].(type) {
	case string:
		in.Audience = []string{aud}
	case []any:
		for _, a := range aud {
			if s, ok := a.(string); ok {
				in.Audience = append(in.Audience, s)
			}
		}
	}
	return in, nil
}

// Introspect asks the server about a token (RFC 7662).
func (c *Config) Introspect(ctx context.Context, token, hint string) (*Introspection, error) {
	if c.IntrospectURL == "" {
		return nil, errors.New("oauth2: Config.IntrospectURL is empty")
	}
	v := url.Values{"token": {token}}
	if hint != "" {
		v.Set("token_type_hint", hint)
	}
	body, err := c.post(ctx, c.IntrospectURL, v)
	if err != nil {
		return nil, err
	}
	return parseIntrospection(body)
}

// ErrStateMismatch is matched by the error ParseRedirect returns for a
// redirect whose "state" is not the one the request carried: a stray or
// forged redirect, or an empty state to check it against.
var ErrStateMismatch = errors.New("oauth2: state mismatch in redirect")

// ParseRedirect checks an authorization redirect (the request to the
// redirect URI) and returns the code. It checks state, which must not be
// empty, reports an error response as *Error, and, when issuer is not empty, checks the RFC 9207
// "iss" parameter against it (a mix-up attack defence). A redirect
// without "iss" is accepted, since many servers send none.
//
// Experimental: its arguments may move into an options struct, so that a
// missing "iss" can be refused (RFC 9207 section 2.4).
func ParseRedirect(u *url.URL, state, issuer string) (string, error) {
	return parseRedirect(u, state, issuer, false)
}

// parseRedirect is ParseRedirect, but with requireIssuer it refuses a
// redirect without "iss".
func parseRedirect(u *url.URL, state, issuer string, requireIssuer bool) (string, error) {
	q := u.Query()
	if state == "" {
		// As from a lost session: any redirect without one would pass.
		return "", fmt.Errorf("%w: no state to check it against", ErrStateMismatch)
	}
	if q.Get("state") != state {
		return "", ErrStateMismatch
	}
	// Before the error response, which another server may have sent too.
	iss := q.Get("iss")
	if iss == "" && requireIssuer {
		return "", errors.New("oauth2: redirect without the issuer")
	}
	if issuer != "" && iss != "" && iss != issuer {
		return "", errors.New("oauth2: issuer mismatch in redirect")
	}
	if e := q.Get("error"); e != "" {
		return "", &Error{Code: e, Description: q.Get("error_description"), URI: q.Get("error_uri")}
	}
	code := q.Get("code")
	if code == "" {
		return "", errors.New("oauth2: redirect without a code")
	}
	return code, nil
}
