package xz_test

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radlib-go/compress/xz"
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
