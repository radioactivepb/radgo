package sevenzip

import (
	"bytes"
	"encoding/hex"
	"io"
	"testing"
)

// TestIssue357PPMdSevenByteProps: a 151-byte archive written by py7zr 1.1.4
// (filters=[{'id': FILTER_PPMD, 'order': 6, 'mem': 16}]) holding a.txt =
// "hello, hello, hello\n". py7zr stores seven bytes of PPMd coder
// properties (order, memory size, two zero bytes). 7-Zip reads the first
// five and accepts any length from 5 up (PpmdDecoder.cpp,
// SetDecoderProperties2: "if (size < 5) return E_INVALIDARG").
func TestIssue357PPMdSevenByteProps(t *testing.T) {
	data, _ := hex.DecodeString("377abcaf271c0004a7793b9d6300000000000000140000000000000069dd03570067fb837d703731d56e6f3a8600e00050004d5d0000813307ae0fcec75c81092aaed56266fa624c8c3b3e4ab71aeaa3d66d283c3fd5390f509f17991e933ba89dc11460d32344a9a4e4b8a7ba392091743c17d029a7ff3e9038bd311bb8d10000000017060e01095500070b010001212101180c510000")
	r, err := NewReader(bytes.NewReader(data), int64(len(data)), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.File) != 1 || r.File[0].Name != "a.txt" {
		t.Fatalf("files: %+v", r.File)
	}
	rc, err := r.File[0].Open()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	b, err := io.ReadAll(rc)
	if err != nil || string(b) != "hello, hello, hello\n" {
		t.Fatalf("read %q, %v", b, err)
	}
}
