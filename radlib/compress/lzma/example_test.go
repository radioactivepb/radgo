package lzma_test

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/compress/lzma"
)

// NewWriter and NewReader use the .lzma ("LZMA alone") format, with its
// 13-byte header.
func Example() {
	var buf bytes.Buffer
	w, err := lzma.NewWriter(&buf, &lzma.WriterOptions{Level: 6})
	if err != nil {
		panic(err)
	}
	io.WriteString(w, strings.Repeat("lzma ", 300))
	w.Close()

	r, err := lzma.NewReader(&buf)
	if err != nil {
		panic(err)
	}
	back, _ := io.ReadAll(r)
	fmt.Println(len(back), string(back[:9]))
	// Output: 1500 lzma lzma
}
