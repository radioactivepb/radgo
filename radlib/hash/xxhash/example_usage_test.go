package xxhash_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/hash/xxhash"
)

// Sum128 returns the 128-bit XXH3 digest. Uint128.Bytes gives it in
// big-endian order, the same as the Sum methods of the hash interfaces.
func ExampleSum128() {
	h := xxhash.Sum128([]byte("xxHash"), 0)
	fmt.Printf("%x\n", h.Bytes())
	// Output: 3b64636281e6277516cbb93833f66570
}
