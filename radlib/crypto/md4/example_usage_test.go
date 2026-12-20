package md4_test

import (
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/crypto/md4"
)

// New returns a hash.Hash for data that arrives in pieces.
func ExampleNew() {
	h := md4.New()
	io.WriteString(h, "a")
	io.WriteString(h, "bc")
	fmt.Printf("%x\n", h.Sum(nil))
	// Output: a448017aaf21d8525fc10ae87aa6729d
}
