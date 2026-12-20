package brotli_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/compress/brotli"
)

// NewWriter streams data into a Brotli stream. Writes can come in pieces,
// such as log lines; Decode reads the result back in one call.
func ExampleNewWriter() {
	var buf bytes.Buffer
	w, err := brotli.NewWriter(&buf, &brotli.WriterOptions{Quality: 4})
	if err != nil {
		panic(err)
	}
	for i := 1; i <= 3; i++ {
		fmt.Fprintf(w, "chunk %d\n", i)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}

	out, err := brotli.Decode(buf.Bytes())
	fmt.Printf("%s", out)
	fmt.Println(err)
	// Output:
	// chunk 1
	// chunk 2
	// chunk 3
	// <nil>
}
