package oauth2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// ServerMetadata is OAuth 2.0 authorization server metadata (RFC 8414).
// OpenID Connect discovery documents use the same members.
type ServerMetadata struct {
	Issuer                                     string   `json:"issuer"`
	AuthorizationEndpoint                      string   `json:"authorization_endpoint,omitempty"`
	TokenEndpoint                              string   `json:"token_endpoint,omitempty"`
	JWKSURI                                    string   `json:"jwks_uri,omitempty"`
	RegistrationEndpoint                       string   `json:"registration_endpoint,omitempty"`
	ScopesSupported                            []string `json:"scopes_supported,omitempty"`
	ResponseTypesSupported                     []string `json:"response_types_supported,omitempty"`
	GrantTypesSupported                        []string `json:"grant_types_supported,omitempty"`
	TokenEndpointAuthMethodsSupported          []string `json:"token_endpoint_auth_methods_supported,omitempty"`
	RevocationEndpoint                         string   `json:"revocation_endpoint,omitempty"`
	IntrospectionEndpoint                      string   `json:"introspection_endpoint,omitempty"`
	CodeChallengeMethodsSupported              []string `json:"code_challenge_methods_supported,omitempty"`
	DeviceAuthorizationEndpoint                string   `json:"device_authorization_endpoint,omitempty"`
	PushedAuthorizationRequestEndpoint         string   `json:"pushed_authorization_request_endpoint,omitempty"`
	AuthorizationResponseIssParameterSupported bool     `json:"authorization_response_iss_parameter_supported,omitempty"`

	// Raw holds every member of the document.
	Raw map[string]json.RawMessage `json:"-"`
}

// Config returns a client Config for this server, with RequireIssuer set
// when AuthorizationResponseIssParameterSupported is.
func (m *ServerMetadata) Config(clientID, clientSecret, redirectURL string, scopes ...string) *Config {
	return &Config{
		ClientID: clientID, ClientSecret: clientSecret, RedirectURL: redirectURL, Scopes: scopes,
		Issuer: m.Issuer, AuthURL: m.AuthorizationEndpoint, TokenURL: m.TokenEndpoint,
		DeviceAuthURL: m.DeviceAuthorizationEndpoint, RevokeURL: m.RevocationEndpoint,
		IntrospectURL: m.IntrospectionEndpoint,
		RequireIssuer: m.AuthorizationResponseIssParameterSupported,
	}
}

// FetchMetadata fetches and checks a metadata document. wellKnown is the
// suffix, "oauth-authorization-server" (RFC 8414) or "openid-configuration"
// (OpenID Connect Discovery). The document's issuer must equal issuer.
// A nil client means the context's HTTPClientKey client, else
// http.DefaultClient.
//
// RFC 8414 inserts the well-known path before the issuer's path;
// OpenID Connect appends it. For an issuer with a path, both are tried.
//
// Experimental: its arguments may move into an options struct, as a
// parameter cannot be added later.
func FetchMetadata(ctx context.Context, client *http.Client, issuer, wellKnown string) (*ServerMetadata, error) {
	if client == nil {
		client, _ = ctx.Value(HTTPClientKey).(*http.Client)
	}
	if client == nil {
		client = http.DefaultClient
	}
	u, err := url.Parse(issuer)
	if err != nil || u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("oauth2: issuer %q must be an https URL without query or fragment", issuer)
	}
	path := strings.TrimSuffix(u.Path, "/")
	var urls []string
	inserted := *u
	inserted.Path = "/.well-known/" + wellKnown + path
	appended := *u
	appended.Path = path + "/.well-known/" + wellKnown
	if wellKnown == "openid-configuration" {
		urls = []string{appended.String(), inserted.String()}
	} else {
		urls = []string{inserted.String(), appended.String()}
	}
	if path == "" {
		urls = urls[:1]
	}
	var firstErr error // the standard location's, the more telling one
	for _, mu := range urls {
		m, err := fetchMetadata(ctx, client, mu)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if m.Issuer != issuer {
			return nil, fmt.Errorf("oauth2: metadata issuer %q does not match %q", m.Issuer, issuer)
		}
		return m, nil
	}
	return nil, firstErr
}

func fetchMetadata(ctx context.Context, client *http.Client, u string) (*ServerMetadata, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("oauth2: fetching metadata: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("oauth2: metadata at %s: HTTP %d", u, resp.StatusCode)
	}
	m := &ServerMetadata{}
	if err := json.Unmarshal(body, m); err != nil {
		return nil, fmt.Errorf("oauth2: metadata: %v", err)
	}
	if err := json.Unmarshal(body, &m.Raw); err != nil {
		return nil, err
	}
	if m.Issuer == "" {
		return nil, errors.New("oauth2: metadata without issuer")
	}
	return m, nil
}

// isLoopbackHost reports whether h is "localhost" or a loopback IP address:
// the hosts net/http never sends through a proxy.
func isLoopbackHost(h string) bool {
	ip := net.ParseIP(h)
	return strings.EqualFold(h, "localhost") || ip != nil && ip.IsLoopback()
}
