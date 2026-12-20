package oauth2_test

import (
	"context"
	"fmt"
	"log"
	"net/http"

	"git.radon.win/radon/radlib-go/v2/auth/oauth2"
)

// A web server signs users in with the authorization code grant and PKCE.
func ExampleConfig_AuthCodeURL() {
	cfg := &oauth2.Config{
		ClientID:    "my-app",
		AuthURL:     "https://auth.example.com/authorize",
		TokenURL:    "https://auth.example.com/token",
		RedirectURL: "https://app.example.com/callback",
		Scopes:      []string{"openid", "email"},
	}
	state := oauth2.GenerateState()
	verifier := oauth2.GenerateVerifier()
	// Store state and verifier in the user's session, then redirect.
	authURL := cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
	_ = authURL

	// In the /callback handler:
	http.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		code, err := oauth2.ParseRedirect(r.URL, state, "")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		tok, err := cfg.Exchange(r.Context(), code, oauth2.VerifierOption(verifier))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		client := cfg.Client(r.Context(), tok) // refreshes automatically
		_ = client
	})
}

// A CLI or TV app uses the device authorization grant.
func ExampleConfig_DeviceAuth() {
	cfg := &oauth2.Config{
		ClientID:      "my-cli",
		DeviceAuthURL: "https://auth.example.com/device_authorization",
		TokenURL:      "https://auth.example.com/token",
		Scopes:        []string{"read"},
	}
	ctx := context.Background()
	da, err := cfg.DeviceAuth(ctx)
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Printf("Open %s and enter %s\n", da.VerificationURI, da.UserCode)
	tok, err := cfg.DeviceAccessToken(ctx, da) // polls until approved
	if err != nil {
		log.Print(err)
		return
	}
	_ = tok
}
