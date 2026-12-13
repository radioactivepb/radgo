package zipx_test

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"

	"git.radon.win/radon/radlib-go/v2/archive/zipx"
)

// Write a Zstandard entry and an AES-256 encrypted one, then read both
// back with Open.
func Example() {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	zipx.RegisterCompressors(w)

	f, err := zipx.CreateHeader(w, &zip.FileHeader{Name: "notes.txt", Method: zipx.Zstd})
	if err != nil {
		panic(err)
	}
	io.WriteString(f, "compressed with zstd")

	s, err := zipx.CreateEncrypted(w, &zip.FileHeader{Name: "secret.txt", Method: zip.Deflate}, "hunter2")
	if err != nil {
		panic(err)
	}
	io.WriteString(s, "only with the password")
	s.Close()
	w.Close()

	zipx.RegisterDecompressors()
	r, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	for _, f := range r.File {
		rc, err := zipx.Open(f, "hunter2")
		if err != nil {
			panic(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		fmt.Printf("%s: %s\n", f.Name, b)
	}
	_, err = zipx.Open(r.File[1], "wrong")
	fmt.Println(err == zipx.ErrPassword)
	// Output:
	// notes.txt: compressed with zstd
	// secret.txt: only with the password
	// true
}
