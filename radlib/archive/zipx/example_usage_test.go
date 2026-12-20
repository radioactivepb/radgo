package zipx_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/archive/zipx"
)

// Open reads an entry without a password when it is not encrypted, and
// reports ErrNeedPass for one that is.
func ExampleOpen() {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	zipx.RegisterCompressors(w)

	f, _ := zipx.CreateHeader(w, &zip.FileHeader{Name: "plain.txt", Method: zipx.BZIP2})
	f.Write([]byte("bzip2 entry"))
	s, _ := zipx.CreateEncrypted(w, &zip.FileHeader{Name: "secret.txt", Method: zip.Deflate}, "hunter2")
	s.Write([]byte("encrypted entry"))
	s.Close()
	w.Close()

	zipx.RegisterDecompressors()
	r, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	for _, f := range r.File {
		rc, err := zipx.Open(f, "")
		if rc != nil {
			rc.Close()
		}
		fmt.Println(f.Name, errors.Is(err, zipx.ErrNeedPass))
	}
	// Output:
	// plain.txt false
	// secret.txt true
}
