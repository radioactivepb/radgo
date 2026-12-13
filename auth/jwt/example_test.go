package jwt_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radlib-go/v2/auth/jose"
	"git.radon.win/radon/radlib-go/v2/auth/jwt"
)

type sessionClaims struct {
	jwt.Claims
	Scope string `json:"scope"`
}

func Example() {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)

	now := time.Now()
	token, err := jwt.Sign(sessionClaims{
		Claims: jwt.Claims{
			Issuer:    "https://auth.example.com",
			Subject:   "user-42",
			Audience:  jwt.Audience{"notes-app"},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(15 * time.Minute)),
		},
		Scope: "notes:read",
	}, jose.EdDSA, priv, nil)
	if err != nil {
		log.Fatal(err)
	}

	p := &jwt.Parser{
		Algorithms:    []string{jose.EdDSA},
		Key:           pub,
		Issuer:        "https://auth.example.com",
		Audience:      "notes-app",
		RequireExpiry: true,
		Leeway:        time.Minute,
	}
	var c sessionClaims
	if _, err := p.Parse(token, &c); err != nil {
		log.Fatal(err)
	}
	fmt.Println(c.Subject, c.Scope)
	// Output: user-42 notes:read
}

func ExampleParser_ParseContext() {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	token, err := jwt.Sign(jwt.Claims{Subject: "user-42"}, jose.EdDSA, priv, nil)
	if err != nil {
		log.Fatal(err)
	}

	// The key lookup gets the request's context, so its deadline bounds
	// a lookup that blocks (a JWKS fetch, for example).
	p := &jwt.Parser{
		Algorithms: []string{jose.EdDSA},
		Key: jose.KeyFuncContext(func(ctx context.Context, h *jose.Header) (any, error) {
			return pub, ctx.Err()
		}),
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	t, err := p.ParseContext(ctx, token, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(t.Claims.Subject)
	// Output: user-42
}
