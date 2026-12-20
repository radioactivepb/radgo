package lzma_test

import (
	"bytes"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/compress/lzma"
)

// A truncated .lzma stream fails with an error rather than returning
// silently short output.
func ExampleNewReader_truncated() {
	var buf bytes.Buffer
	w, err := lzma.NewWriter(&buf, nil)
	if err != nil {
		panic(err)
	}
	io.WriteString(w, "a stream that gets cut short in transit")
	w.Close()

	cut := buf.Bytes()[:buf.Len()-8]
	r, err := lzma.NewReader(bytes.NewReader(cut))
	if err != nil {
		panic(err)
	}
	_, err = io.ReadAll(r)
	fmt.Println(err != nil)
	// Output: true
}
