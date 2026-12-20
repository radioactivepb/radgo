package extract_test

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/v2/archive/extract"
)

// File detects the format and unpacks into a directory; an entry that
// tries to leave it stops the extraction. (Reader does the same for
// streams, of formats that need no random access: tar and compressed
// files, not ZIP or 7z.)
func Example() {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, _ := zw.Create("docs/hello.txt")
	f.Write([]byte("hello"))
	zw.Close()

	dst, _ := os.MkdirTemp("", "extract")
	defer os.RemoveAll(dst)
	fmt.Println(extract.Detect(buf.Bytes()))
	src := filepath.Join(dst, "docs.zip")
	os.WriteFile(src, buf.Bytes(), 0o644)
	err := extract.File(filepath.Join(dst, "out"), src, &extract.Options{MaxBytes: 1 << 20})
	b, _ := os.ReadFile(filepath.Join(dst, "out", "docs", "hello.txt"))
	fmt.Println(string(b), err)

	// An archive with a ".." entry.
	buf.Reset()
	zw = zip.NewWriter(&buf)
	zw.Create("../escape.txt")
	zw.Close()
	os.WriteFile(src, buf.Bytes(), 0o644)
	err = extract.File(filepath.Join(dst, "out"), src, nil)
	fmt.Println(err != nil)
	// Output:
	// zip
	// hello <nil>
	// true
}
