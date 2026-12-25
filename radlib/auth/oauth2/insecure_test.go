package oauth2

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// A client secret, token or password goes over plain http only to this
// machine, unless the caller allows it.
func TestInsecureAuth(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func(*Config) error{
		"Exchange":            func(c *Config) error { _, err := c.Exchange(ctx, "code"); return err },
		"Refresh":             func(c *Config) error { _, err := c.Refresh(ctx, "rt"); return err },
		"ClientCredentials":   func(c *Config) error { _, err := c.ClientCredentials(ctx); return err },
		"PasswordCredentials": func(c *Config) error { _, err := c.PasswordCredentials(ctx, "u", "p"); return err },
		"DeviceAuth":          func(c *Config) error { _, err := c.DeviceAuth(ctx); return err },
		"Revoke":              func(c *Config) error { return c.Revoke(ctx, "rt", "") },
		"Introspect":          func(c *Config) error { _, err := c.Introspect(ctx, "at", ""); return err },
		"TokenSource":         func(c *Config) error { _, err := c.TokenSource(&Token{RefreshToken: "rt"}).Token(ctx); return err },
	}
	for _, tc := range []struct {
		base  string
		allow bool
		sent  bool
	}{
		{"http://idp.example", false, false},
		{"HTTP://idp.example:8080", false, false},
		{"http://localhost.example", false, false},
		{"http://10.0.0.1", false, false},
		{"http://idp.example", true, true},
		{"https://idp.example", false, true},
		{"http://LOCALHOST:8080", false, true},
		{"http://127.0.0.2:8080", false, true},
		{"http://[::1]:8080", false, true},
	} {
		for name, call := range calls {
			sent := false
			c := &Config{ClientID: "app", ClientSecret: "s3cret", AllowInsecureAuth: tc.allow, AuthStyle: AuthStyleHeader,
				TokenURL: tc.base + "/token", DeviceAuthURL: tc.base + "/device", RevokeURL: tc.base + "/revoke", IntrospectURL: tc.base + "/introspect",
				HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
					sent = true
					return &http.Response{StatusCode: 200, Header: http.Header{}, Request: r, Body: io.NopCloser(strings.NewReader(
						`{"access_token":"a","active":true,"device_code":"d","user_code":"u","verification_uri":"https://v.example"}`))}, nil
				})}}
			err := call(c)
			if sent != tc.sent || errors.Is(err, ErrInsecureAuth) == tc.sent || (tc.sent && err != nil) {
				t.Errorf("%s to %s, allowed %v: sent %v, %v", name, tc.base, tc.allow, sent, err)
			}
		}
	}
}

// The user is not sent to sign in when the code could not be exchanged.
func TestInsecureAuthorizeLoopback(t *testing.T) {
	c := &Config{ClientID: "app", AuthURL: "https://as.example/auth", TokenURL: "http://as.example/token"}
	_, err := c.AuthorizeLoopback(context.Background(), func(string) error {
		t.Error("the browser was opened")
		return errors.New("stop")
	}, nil)
	if !errors.Is(err, ErrInsecureAuth) {
		t.Error(err)
	}
}

// A server that promises "iss" (RFC 9207) must send it, with errors too.
func TestRequireIssuer(t *testing.T) {
	const issuer = "https://as.example"
	m := &ServerMetadata{Issuer: issuer, AuthorizationEndpoint: issuer + "/auth", TokenEndpoint: "http://127.0.0.1:1/token"}
	signIn := func(c *Config, opt *LoopbackOptions, answer string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := c.AuthorizeLoopback(ctx, func(authURL string) error {
			u, err := url.Parse(authURL)
			if err != nil {
				return err
			}
			res, err := http.Get(u.Query().Get("redirect_uri") + "?" + answer + "&state=" + u.Query().Get("state"))
			if err != nil {
				return err
			}
			return res.Body.Close()
		}, opt)
		return err
	}
	iss := "&iss=" + url.QueryEscape(issuer)
	const refused, reached = "oauth2: redirect without the issuer", "127.0.0.1:1"
	for _, tc := range []struct {
		promised bool
		opt      *LoopbackOptions
		answer   string
		want     string
	}{
		{true, nil, "code=c", refused},
		{true, &LoopbackOptions{}, "code=c&iss=", refused},
		{true, nil, "error=access_denied", refused},
		{false, &LoopbackOptions{RequireIssuer: true}, "code=c", refused},
		{false, nil, "code=c", reached},
		{true, nil, "code=c" + iss, reached},
		{true, nil, "error=access_denied" + iss, "access_denied"},
	} {
		m.AuthorizationResponseIssParameterSupported = tc.promised
		if err := signIn(m.Config("app", "", ""), tc.opt, tc.answer); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("promised %v, options %+v, %q: %v, want %q", tc.promised, tc.opt, tc.answer, err, tc.want)
		}
	}
	if _, err := NewLoopback("s", &LoopbackOptions{RequireIssuer: true}); err == nil {
		t.Error("NewLoopback took RequireIssuer without an Issuer")
	}
}
