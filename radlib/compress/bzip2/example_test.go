package bzip2_test

import (
	"bytes"
	stdbzip2 "compress/bzip2"
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/compress/bzip2"
)

// The standard library reads bzip2; this package writes it.
func Example() {
	var buf bytes.Buffer
	w, err := bzip2.NewWriter(&buf, nil) // nil: level 9
	if err != nil {
		panic(err)
	}
	io.Copy(w, strings.NewReader(strings.Repeat("bzip2 ", 1000)))
	if err := w.Close(); err != nil {
		panic(err)
	}
	back, _ := io.ReadAll(stdbzip2.NewReader(&buf))
	fmt.Println(len(back), string(back[:12]))
	// Output: 6000 bzip2 bzip2
}
