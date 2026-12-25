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
//	tok, err := cfg.AuthorizeLoopback(ctx, func(url string) error { return openBrowser(url) })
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
)

// AuthStyle says how the client authenticates to the token endpoint.
type AuthStyle int

const (
	// AuthStyleAuto tries HTTP Basic first and, if the server answers
	// invalid_client, form parameters; the working style is remembered.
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

	// HTTPClient sends the requests; nil means http.DefaultClient. A
	// client stored in the context under HTTPClientKey takes precedence.
	HTTPClient *http.Client
}

// styles remembers the AuthStyle that worked for a token URL and client
// ID, for AuthStyleAuto. It is kept outside Config so that a Config holds
// no state and can be copied at any time.
var styles sync.Map // [2]string to AuthStyle

type ctxKey struct{}

// HTTPClientKey is the context key for an *http.Client that token,
// metadata and (in auth/oidc) discovery requests should use (handy in
// tests and behind proxies).
var HTTPClientKey ctxKey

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
// CSRF and must be checked when the redirect comes back; pass
// S256ChallengeOption for PKCE (which every client should use).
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
// the body of a 2xx response.
func (c *Config) post(ctx context.Context, endpoint string, v url.Values) ([]byte, error) {
	style := c.AuthStyle
	key := [2]string{c.TokenURL, c.ClientID}
	if style == AuthStyleAuto {
		if seen, ok := styles.Load(key); ok {
			style = seen.(AuthStyle)
		}
	}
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
		resp, err := c.httpClient(ctx).Do(req)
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
		return body, nil
	}
	if style != AuthStyleAuto {
		return try(style)
	}
	body, err := try(AuthStyleHeader)
	var oe *Error
	if errors.As(err, &oe) && (oe.Code == "invalid_client" || oe.StatusCode == 401) && c.ClientSecret != "" {
		body, err = try(AuthStyleParams)
		if err == nil {
			styles.Store(key, AuthStyleParams)
		}
		return body, err
	}
	if err == nil {
		styles.Store(key, AuthStyleHeader)
	}
	return body, err
}

func parseError(resp *http.Response, body []byte) error {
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
	if e, ok := m["error"].(string); ok && e != "" {
		d, _ := m["error_description"].(string)
		u, _ := m["error_uri"].(string)
		return nil, &Error{Code: e, Description: d, URI: u, StatusCode: 200, Body: body}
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

// RefreshingSource is a TokenSource that refreshes its token with the
// refresh grant when it expires. It is safe for concurrent use, and only
// one refresh runs at a time.
type RefreshingSource struct {
	cfg *Config
	// OnRefresh, when set, is called with each new token so the app can
	// store it (refresh tokens may rotate). Set it before the source is
	// used. It is called with the source locked: it must not call back
	// into the source.
	OnRefresh func(*Token)

	mu  sync.Mutex
	tok *Token
}

// TokenSource returns a refreshing source starting with tok.
func (c *Config) TokenSource(tok *Token) *RefreshingSource {
	return &RefreshingSource{cfg: c, tok: tok}
}

// Token returns a valid token, refreshing it first if it has expired.
func (s *RefreshingSource) Token(ctx context.Context) (*Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tok.Valid() {
		return s.tok, nil
	}
	return s.refresh(ctx)
}

// ForceRefresh refreshes the token even if it looks valid (for example
// after the resource server rejected it).
func (s *RefreshingSource) ForceRefresh(ctx context.Context) (*Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refresh(ctx)
}

// replace refreshes the token if it is still the one with the access
// token rejected, so requests rejected together share one refresh.
func (s *RefreshingSource) replace(ctx context.Context, rejected string) (*Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tok.Valid() && s.tok.AccessToken != rejected {
		return s.tok, nil
	}
	return s.refresh(ctx)
}

// refresh gets a new token with the refresh token. Called with s.mu held.
func (s *RefreshingSource) refresh(ctx context.Context) (*Token, error) {
	if s.tok == nil || s.tok.RefreshToken == "" {
		return nil, fmt.Errorf("oauth2: token expired: %w", ErrNoRefreshToken)
	}
	nt, err := s.cfg.Refresh(ctx, s.tok.RefreshToken)
	if err != nil {
		return nil, err
	}
	s.tok = nt
	if s.OnRefresh != nil {
		s.OnRefresh(nt)
	}
	return nt, nil
}

// ClientCredentialsSource returns a TokenSource that fetches a new client
// credentials token whenever the current one expires, with opts on each
// request (such as the "audience" some providers ask for). It is safe for
// concurrent use.
func (c *Config) ClientCredentialsSource(opts ...AuthCodeOption) TokenSource {
	return &ccSource{cfg: c, opts: opts}
}

type ccSource struct {
	cfg  *Config
	opts []AuthCodeOption
	mu   sync.Mutex
	tok  *Token
}

func (s *ccSource) Token(ctx context.Context) (*Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tok.Valid() {
		return s.tok, nil
	}
	t, err := s.cfg.ClientCredentials(ctx, s.opts...)
	if err != nil {
		return nil, err
	}
	s.tok = t
	return t, nil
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
// HTTPClientKey client, else of c.HTTPClient, if any.
func (c *Config) Client(ctx context.Context, tok *Token) *http.Client {
	return &http.Client{Transport: &Transport{Source: c.TokenSource(tok), Base: c.httpClient(ctx).Transport}}
}

// NewClient returns an HTTP client that adds tokens from src. The
// transport comes from the context's HTTPClientKey client, if set.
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

// ParseRedirect checks an authorization redirect (the request to the
// redirect URI) and returns the code. It checks state, reports an error
// response as *Error, and, when issuer is not empty, checks the RFC 9207
// "iss" parameter against it (a mix-up attack defence). A redirect
// without "iss" is accepted, since many servers send none.
func ParseRedirect(u *url.URL, state, issuer string) (string, error) {
	q := u.Query()
	if q.Get("state") != state {
		return "", errors.New("oauth2: state mismatch in redirect")
	}
	if issuer != "" {
		if iss := q.Get("iss"); iss != "" && iss != issuer {
			return "", errors.New("oauth2: issuer mismatch in redirect")
		}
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
