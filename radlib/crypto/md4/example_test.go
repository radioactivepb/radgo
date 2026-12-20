package md4_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/crypto/md4"
)

// MD4 is broken; it is here for NTLM and old formats that need it.
func Example() {
	fmt.Printf("%x\n", md4.Sum([]byte("abc")))
	// Output: a448017aaf21d8525fc10ae87aa6729d
}
