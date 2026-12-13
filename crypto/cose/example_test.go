package cose_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"fmt"
	"log"

	"git.radon.win/radon/radlib-go/v2/crypto/cose"
)

func Example() {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	msg, err := cose.SignSign1(priv, cose.ES256, []byte("hello"), nil, nil, nil)
	if err != nil {
		log.Fatal(err)
	}

	pub, _ := cose.NewKey(&priv.PublicKey, cose.ES256)
	keyBytes, _ := pub.Marshal() // a COSE_Key to publish
	key, _ := cose.ParseKey(keyBytes)

	s, err := cose.ParseSign1(msg)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(s.Verify(key, nil) == nil, string(s.Payload))
	// Output: true hello
}
