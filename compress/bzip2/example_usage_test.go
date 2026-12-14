package bzip2_test

import (
	"bytes"
	stdbzip2 "compress/bzip2"
	"fmt"
	"io"

	"git.radon.win/radon/radlib-go/v2/compress/bzip2"
)

// Encode compresses a whole slice in one call. The header's last byte is
// the block size level, here 1 for 100 kB blocks.
func ExampleEncode() {
	packed, err := bzip2.Encode([]byte("bzip2 one-shot"), &bzip2.WriterOptions{Level: 1})
	if err != nil {
		panic(err)
	}
	fmt.Println(string(packed[:4]))

	back, _ := io.ReadAll(stdbzip2.NewReader(bytes.NewReader(packed)))
	fmt.Println(string(back))
	// Output:
	// BZh1
	// bzip2 one-shot
}
