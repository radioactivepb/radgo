package zipx

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// fuzzArchive writes a small archive with one entry per method this
// package reads and writes, plus AES and ZipCrypto entries.
func fuzzArchive(t testing.TB) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	RegisterCompressors(w)
	body := bytes.Repeat([]byte("radlib zipx fuzz "), 8)
	for _, m := range []uint16{zip.Store, zip.Deflate, BZIP2, LZMA, XZ, PPMd, Zstd} {
		fw, err := CreateHeader(w, &zip.FileHeader{Name: "m", Method: m})
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(body)
	}
	for _, m := range []uint16{zip.Store, zip.Deflate} {
		ew, err := CreateEncrypted(w, &zip.FileHeader{Name: "e", Method: m}, "Secret1")
		if err != nil {
			t.Fatal(err)
		}
		ew.Write(body)
		if err := ew.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const fuzzReadMax = 1 << 20

// readEntry opens and reads an entry, at most fuzzReadMax bytes.
func readEntry(f *zip.File) ([]byte, error) {
	rc, err := Open(f, "Secret1")
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, fuzzReadMax))
}

// FuzzOpen opens every entry of arbitrary ZIP files with Open. Nothing may
// panic, and an entry read to the end without error must have exactly its
// declared size.
func FuzzOpen(f *testing.F) {
	f.Add(fuzzArchive(f))
	files, _ := filepath.Glob("testdata/*.zip")
	for _, name := range files {
		if b, err := os.ReadFile(name); err == nil {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return
		}
		for i, e := range z.File {
			if i == 16 {
				break
			}
			got, err := readEntry(e)
			if err == nil && len(got) < fuzzReadMax && uint64(len(got)) != e.UncompressedSize64 {
				t.Fatalf("%q: read %d bytes, declared %d", e.Name, len(got), e.UncompressedSize64)
			}
		}
	})
}

// FuzzOpenMutated changes one byte of the generated archive. An entry
// that still reads without error must have its original content: the
// CRC-32 or the AES authentication code must catch any change.
func FuzzOpenMutated(f *testing.F) {
	orig := fuzzArchive(f)
	z, err := zip.NewReader(bytes.NewReader(orig), int64(len(orig)))
	if err != nil {
		f.Fatal(err)
	}
	want, err := readEntry(z.File[0])
	if err != nil {
		f.Fatal(err)
	}
	f.Add(uint16(0), byte(1))
	f.Add(uint16(100), byte(0x80))
	f.Add(uint16(len(orig)-30), byte(4))
	f.Fuzz(func(t *testing.T, pos uint16, x byte) {
		b := append([]byte(nil), orig...)
		b[int(pos)%len(b)] ^= x
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return
		}
		for _, e := range z.File {
			got, err := readEntry(e)
			if err == nil && !bytes.Equal(got, want) {
				t.Fatalf("entry %q (method %d, flags %#x) read %q after changing byte %d",
					e.Name, e.Method, e.Flags, got, int(pos)%len(b))
			}
		}
	})
}
