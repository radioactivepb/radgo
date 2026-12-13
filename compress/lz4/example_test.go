package lz4_test

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radlib-go/v2/compress/lz4"
)

// Frames are what the lz4 command reads and writes.
func Example() {
	var buf bytes.Buffer
	w, err := lz4.NewWriter(&buf, &lz4.WriterOptions{Level: 9})
	if err != nil {
		panic(err)
	}
	io.WriteString(w, strings.Repeat("fast ", 400))
	w.Close()

	back, _ := io.ReadAll(lz4.NewReader(&buf))
	fmt.Println(len(back))
	// Output: 2000
}

// Raw blocks have no header: the caller keeps the decoded size.
func ExampleCompressBlock() {
	src := []byte(strings.Repeat("block ", 50))
	block := lz4.CompressBlock(nil, src, 0)
	dst := make([]byte, len(src))
	n, err := lz4.DecodeBlock(dst, block)
	fmt.Println(n, err, bytes.Equal(dst, src))
	// Output: 300 <nil> true
}
