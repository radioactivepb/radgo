package xz_test

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/compress/xz"
)

func Example() {
	var buf bytes.Buffer
	w, err := xz.NewWriter(&buf, &xz.WriterOptions{Level: 6})
	if err != nil {
		panic(err)
	}
	io.WriteString(w, strings.Repeat("xz ", 1000))
	if err := w.Close(); err != nil {
		panic(err)
	}
	fmt.Printf("%q\n", buf.Bytes()[:6]) // the xz magic

	r, err := xz.NewReader(&buf)
	if err != nil {
		panic(err)
	}
	back, _ := io.ReadAll(r)
	fmt.Println(len(back))
	// Output:
	// "\xfd7zXZ\x00"
	// 3000
}

// A file written in blocks can be read from any offset without decoding
// what comes before it.
func ExampleNewSeekableReader() {
	data := []byte(strings.Repeat("0123456789", 10000))
	packed, err := xz.Encode(data, &xz.WriterOptions{Level: 1, BlockSize: 10000})
	if err != nil {
		panic(err)
	}
	sr, err := xz.NewSeekableReader(bytes.NewReader(packed), int64(len(packed)))
	if err != nil {
		panic(err)
	}
	defer sr.Close()
	buf := make([]byte, 5)
	if _, err := sr.ReadAt(buf, 54321); err != nil {
		panic(err)
	}
	fmt.Println(sr.Size(), sr.Segments(), string(buf))
	// Output: 100000 10 12345
}
