package brotli_test

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radlib-go/v2/compress/brotli"
)

func Example() {
	text := strings.Repeat("Brotli is the Content-Encoding br. ", 20)
	packed, err := brotli.Encode([]byte(text), &brotli.WriterOptions{Quality: 9})
	if err != nil {
		panic(err)
	}
	fmt.Println(len(text), "->", len(packed) < 80)

	// Decode in one call, or stream with NewReader (an HTTP body, say).
	r := brotli.NewReader(bytes.NewReader(packed))
	defer r.Close()
	back, _ := io.ReadAll(r)
	fmt.Println(string(back) == text)
	// Output:
	// 700 -> true
	// true
}
