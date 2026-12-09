package zstd_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radlib-go/compress/zstd"
)

func Example() {
	var buf bytes.Buffer
	w, err := zstd.NewWriter(&buf, &zstd.WriterOptions{Level: 3})
	if err != nil {
		panic(err)
	}
	io.WriteString(w, strings.Repeat("zstandard ", 500))
	if err := w.Close(); err != nil {
		panic(err)
	}

	r := zstd.NewReader(&buf)
	defer r.Close()
	back, _ := io.ReadAll(r)
	fmt.Println(len(back))
	// Output: 5000
}

// A dictionary trained on samples of small, similar messages makes each
// of them compress far better.
func ExampleBuildDict() {
	var samples [][]byte
	for i := range 300 {
		samples = append(samples, []byte(fmt.Sprintf(`{"user":%d,"status":"active","plan":"pro","region":"us-east"}`, i)))
	}
	raw, err := zstd.BuildDict(samples, nil)
	if err != nil {
		panic(err)
	}
	dict, err := zstd.ParseDict(raw)
	if err != nil {
		panic(err)
	}
	msg := []byte(`{"user":1234,"status":"active","plan":"pro","region":"us-east"}`)
	plain, _ := zstd.Encode(msg, nil)
	small, _ := zstd.Encode(msg, &zstd.WriterOptions{Dict: dict})
	fmt.Println(len(small) < len(plain))

	back, err := zstd.DecodeDict(small, dict)
	fmt.Println(string(back) == string(msg), err)
	// Output:
	// true
	// true <nil>
}

// An HTTP client decoding Content-Encoding: zstd limits the window to
// 8 MiB, as RFC 9659 asks.
func ExampleNewReaderOptions() {
	var buf bytes.Buffer
	w, _ := zstd.NewWriter(&buf, &zstd.WriterOptions{WindowLog: 24}) // 16 MiB
	io.WriteString(w, "a frame that asks for a large window")
	w.Close()

	r, err := zstd.NewReaderOptions(&buf, &zstd.ReaderOptions{MaxWindow: zstd.HTTPMaxWindow})
	if err != nil {
		panic(err)
	}
	defer r.Close()
	_, err = io.ReadAll(r)
	fmt.Println(errors.Is(err, zstd.ErrWindowTooLarge))
	// Output: true
}
