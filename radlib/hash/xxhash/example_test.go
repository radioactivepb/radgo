package xxhash_test

import (
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/hash/xxhash"
)

func Example() {
	data := []byte("xxHash")
	fmt.Printf("%08x\n", xxhash.Sum32(data, 0))
	fmt.Printf("%016x\n", xxhash.Sum64(data, 0))
	fmt.Printf("%016x\n", xxhash.Sum3(data, 0)) // XXH3, 64-bit

	// The digests are hash.Hash64 values for streaming.
	h := xxhash.New64(0)
	io.WriteString(h, "xx")
	io.WriteString(h, "Hash")
	fmt.Println(h.Sum64() == xxhash.Sum64(data, 0))
	// Output:
	// aea3647d
	// 4accf427f5f217fb
	// d8f3fb13522584ba
	// true
}
