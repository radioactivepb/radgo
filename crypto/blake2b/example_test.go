package blake2b_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/crypto/blake2b"
)

func ExampleSum256() {
	fmt.Printf("%x\n", blake2b.Sum256([]byte("hello")))
	// Output: 324dcf027dd4a30a932c441f365a25e86b173defa4b8e58948253471b81b72cf
}

func ExampleNew() {
	mac, _ := blake2b.New(32, []byte("secret key"))
	mac.Write([]byte("message"))
	fmt.Printf("%d-byte tag\n", len(mac.Sum(nil)))
	// Output: 32-byte tag
}

func ExampleNew256() {
	h, err := blake2b.New256(nil) // nil key: the plain hash, as Sum256
	if err != nil {
		panic(err)
	}
	h.Write([]byte("hello"))
	fmt.Printf("%x\n", h.Sum(nil))
	// Output: 324dcf027dd4a30a932c441f365a25e86b173defa4b8e58948253471b81b72cf
}
