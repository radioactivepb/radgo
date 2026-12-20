package extract_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/archive/extract"
)

// Reader unpacks a stream, such as an HTTP response body, without
// seeking. Here a gzip-compressed tar stream is unpacked into a directory.
func ExampleReader() {
	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	body := []byte("streamed")
	tw.WriteHeader(&tar.Header{Name: "logs/app.log", Mode: 0o644, Size: int64(len(body))})
	tw.Write(body)
	tw.Close()
	gz.Close()

	dst, _ := os.MkdirTemp("", "reader")
	defer os.RemoveAll(dst)
	err := extract.Reader(dst, &tgz, "logs.tar.gz", nil)
	b, _ := os.ReadFile(filepath.Join(dst, "logs", "app.log"))
	fmt.Println(string(b), err)
	// Output: streamed <nil>
}
