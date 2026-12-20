package deflate64_test

import (
	"bytes"
	"compress/flate"
	"fmt"

	"git.radon.win/radon/radgo/radlib/compress/deflate64"
)

// Deflate64 extends DEFLATE, so a plain DEFLATE stream without
// 258-byte matches is also valid Deflate64. Real input comes from ZIP
// entries with method 9.
func Example() {
	var buf bytes.Buffer
	w, _ := flate.NewWriter(&buf, flate.BestCompression)
	w.Write([]byte("hello, hello, hello deflate64"))
	w.Close()

	out, err := deflate64.Decode(buf.Bytes())
	fmt.Println(string(out), err)
	// Output: hello, hello, hello deflate64 <nil>
}
