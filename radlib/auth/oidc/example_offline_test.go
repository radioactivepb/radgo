package oidc_test

import (
	"fmt"
	"log"
	"net/url"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/oauth2"
	"git.radon.win/radon/radgo/radlib/auth/oidc"
)

// HalfHash computes at_hash and c_hash (OpenID Connect Core 3.1.3.6).
func ExampleHalfHash() {
	h, err := oidc.HalfHash("RS256", "jHkWEdUXMU1BwAsC4vtUsZwnNvTIxEl0z9K3vx5KF0Y")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(h)
	// Output: 77QmUPtjPfzWtF2AnpK9RQ
}

// Add nonce and max_age to the authorization request.
func ExampleNonceOption() {
	p := &oidc.Provider{}
	p.Issuer = "https://accounts.example.com"
	p.AuthorizationEndpoint = "https://accounts.example.com/authorize"
	cfg := p.OAuth2Config("client-id", "", "https://app.example.com/callback", "openid")

	nonce := oauth2.GenerateState() // keep it in the session for IDToken.VerifyNonce
	u, err := url.Parse(cfg.AuthCodeURL("state-1", oidc.NonceOption(nonce), oidc.MaxAgeOption(5*time.Minute)))
	if err != nil {
		log.Fatal(err)
	}
	q := u.Query()
	fmt.Println(q.Get("nonce") == nonce, q.Get("max_age"), q.Get("client_id"))
	// Output: true 300 client-id
}

// Build a logout URL for RP-initiated logout.
func ExampleProvider_EndSessionURL() {
	p := &oidc.Provider{EndSessionEndpoint: "https://accounts.example.com/logout"}
	u, err := p.EndSessionURL(&oidc.EndSessionOptions{
		IDTokenHint: "id-token", ClientID: "client-id",
		PostLogoutRedirectURL: "https://app.example.com/bye", State: "s1",
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(u)
	// Output: https://accounts.example.com/logout?client_id=client-id&id_token_hint=id-token&post_logout_redirect_uri=https%3A%2F%2Fapp.example.com%2Fbye&state=s1
}
