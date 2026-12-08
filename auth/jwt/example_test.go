package jwt_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radlib-go/auth/jose"
	"git.radon.win/radon/radlib-go/auth/jwt"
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
