package oidc_test

import (
	"context"
	"log"
	"net/http"

	"git.radon.win/radon/radgo/radlib/auth/oauth2"
	"git.radon.win/radon/radgo/radlib/auth/oidc"
)

func Example() {
	ctx := context.Background()
	p, err := oidc.Discover(ctx, "https://accounts.example.com")
	if err != nil {
		log.Print(err)
		return
	}
	cfg := p.OAuth2Config("client-id", "client-secret", "https://app.example.com/callback", "openid", "email")
	verifier := p.Verifier("client-id")

	state, nonce, pkce := oauth2.GenerateState(), oauth2.GenerateState(), oauth2.GenerateVerifier()
	_ = cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(pkce), oidc.NonceOption(nonce))

	http.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		code, err := oauth2.ParseRedirect(r.URL, state, p.Issuer)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		tok, err := cfg.Exchange(r.Context(), code, oauth2.VerifierOption(pkce))
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		idt, err := verifier.Verify(r.Context(), tok.IDToken)
		if err == nil {
			err = idt.VerifyNonce(nonce)
		}
		if err != nil {
			http.Error(w, err.Error(), 401)
			return
		}
		var claims struct {
			Email string `json:"email"`
		}
		idt.Claims(&claims)
		log.Printf("signed in: %s (%s)", idt.Subject, claims.Email)
	})
}
