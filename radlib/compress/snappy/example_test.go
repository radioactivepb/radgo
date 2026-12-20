package snappy_test

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/compress/snappy"
)

// Blocks are the raw format (as in LevelDB and Parquet).
func Example() {
	src := []byte(strings.Repeat("snappy ", 100))
	block := snappy.Encode(nil, src)
	back, err := snappy.Decode(nil, block)
	fmt.Println(len(src), len(block) < 60, bytes.Equal(back, src), err)
	// Output: 700 true true <nil>
}

// The framed stream format adds checksums and can be read incrementally.
func ExampleNewWriter() {
	var buf bytes.Buffer
	w := snappy.NewWriter(&buf)
	io.WriteString(w, "framed snappy")
	w.Close()
	back, _ := io.ReadAll(snappy.NewReader(&buf))
	fmt.Println(string(back))
	// Output: framed snappy
}
