package minisign_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/crypto/minisign"
)

// Verify rejects a file that differs from the one that was signed.
func ExamplePublicKey_Verify() {
	priv, err := minisign.GenerateKey(nil)
	if err != nil {
		panic(err)
	}
	pub := priv.Public()
	sig, err := minisign.Sign(priv, []byte("v1 contents"), "app 2.0.0")
	if err != nil {
		panic(err)
	}

	_, err = pub.Verify([]byte("v1 contents"), sig)
	fmt.Println("original:", err == nil)
	_, err = pub.Verify([]byte("v1 contents, tampered"), sig)
	fmt.Println("tampered:", err != nil)
	// Output:
	// original: true
	// tampered: true
}
