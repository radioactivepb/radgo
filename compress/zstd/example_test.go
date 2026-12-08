package zstd_test

import (
	"bytes"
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
