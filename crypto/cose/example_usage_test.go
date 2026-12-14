package cose_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/crypto/cose"
)

// ParseSign1 rejects input that is not a COSE_Sign1 message, and a valid
// message reports the algorithm it was signed with.
func ExampleParseSign1() {
	_, err := cose.ParseSign1([]byte("not a message"))
	fmt.Println("garbage rejected:", err != nil)

	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	msg, err := cose.SignSign1(priv, cose.ES256, []byte("hi"), nil, nil, nil)
	if err != nil {
		panic(err)
	}
	s, err := cose.ParseSign1(msg)
	fmt.Println(err == nil, s.Algorithm() == cose.ES256)
	// Output:
	// garbage rejected: true
	// true true
}
