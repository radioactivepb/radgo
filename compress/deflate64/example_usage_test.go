package deflate64_test

import (
	"bytes"
	"compress/flate"
	"fmt"
	"io"

	"git.radon.win/radon/radlib-go/v2/compress/deflate64"
)

// NewReader decodes a Deflate64 stream as it is read, such as a ZIP
// entry's data.
func ExampleNewReader() {
	var buf bytes.Buffer
	w, _ := flate.NewWriter(&buf, flate.DefaultCompression)
	w.Write([]byte("streamed through a reader"))
	w.Close()

	r := deflate64.NewReader(&buf)
	defer r.Close()
	out, err := io.ReadAll(r)
	fmt.Println(string(out), err)
	// Output: streamed through a reader <nil>
}
