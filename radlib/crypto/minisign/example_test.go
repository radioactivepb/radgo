package minisign_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/crypto/minisign"
)

func Example() {
	// Once, offline: make a key pair. Keep the secret key file safe and
	// ship the public key (pub.String()) inside the application.
	priv, err := minisign.GenerateKey(nil)
	if err != nil {
		panic(err)
	}
	pub := priv.Public()

	// At release time: sign the file.
	file := []byte("contents of the release")
	sig, err := minisign.Sign(priv, file, "app 1.4.0")
	if err != nil {
		panic(err)
	}

	// In the application: verify it.
	comment, err := pub.Verify(file, sig)
	fmt.Println(comment, err)
	// Output: app 1.4.0 <nil>
}
