package zipx

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/compress/lzma"
)

func readAll(t *testing.T, z *zip.Reader, password string) map[string][]byte {
	t.Helper()
	m := map[string][]byte{}
	for _, f := range z.File {
		rc, err := Open(f, password)
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		m[f.Name] = b
	}
	return m
}

// testdata zips come from 7-Zip (Deflate, Deflate64, BZip2, LZMA, PPMd,
// ZipCrypto, AES-128 with LZMA, AES-256), Python's zipfile (bzip2, LZMA)
// and Info-ZIP (ZipCrypto with data descriptors). Encrypted ones use the
// password "Secret1".
func TestReferenceArchives(t *testing.T) {
	a, _ := os.ReadFile("testdata/a.txt")
	b, _ := os.ReadFile("testdata/b.bin")
	files, _ := filepath.Glob("testdata/*.zip")
	if len(files) < 8 {
		t.Fatal("missing testdata")
	}
	for _, f := range files {
		z, err := zip.OpenReader(f)
		if err != nil {
			t.Fatal(err)
		}
		pw := ""
		if strings.Contains(f, "crypt") || strings.Contains(f, "aes") {
			pw = "Secret1"
			if _, err := Open(z.File[0], ""); err != ErrNeedPass {
				t.Fatalf("%s: no password: %v", f, err)
			}
			if _, err := Open(z.File[0], "wrong"); err == nil {
				// ZipCrypto's check byte passes 1 time in 256; then the CRC
				// must catch it.
				rc, _ := Open(z.File[0], "wrong")
				if _, err := io.ReadAll(rc); err == nil {
					t.Fatalf("%s: wrong password accepted", f)
				}
			}
		}
		m := readAll(t, &z.Reader, pw)
		if !bytes.Equal(m["a.txt"], a) || !bytes.Equal(m["b.bin"], b) {
			t.Fatalf("%s: content mismatch", f)
		}
		z.Close()
	}
}

func TestTamperedAES(t *testing.T) {
	data, _ := os.ReadFile("testdata/7z-aes256.zip")
	z, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	f := z.File[0]
	off, _ := f.DataOffset()
	data[off+40] ^= 1 // inside the encrypted data
	z, _ = zip.NewReader(bytes.NewReader(data), int64(len(data)))
	rc, err := Open(z.File[0], "Secret1")
	if err == nil {
		_, err = io.ReadAll(rc)
	}
	if err == nil {
		t.Fatal("tampering not detected")
	}
}

// The 7-Zip in the test environment (23.01) predates Zstandard in zip, so
// this entry is only read back here.
func TestWriteZstd(t *testing.T) {
	a, _ := os.ReadFile("testdata/a.txt")
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	RegisterCompressors(w)
	fw, err := CreateHeader(w, &zip.FileHeader{Name: "a.txt", Method: Zstd})
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(a)
	w.Close()
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if m := readAll(t, z, ""); !bytes.Equal(m["a.txt"], a) || z.File[0].CompressedSize64 >= uint64(len(a)) {
		t.Fatal("zstd entry did not round trip")
	}
}

func TestWriteMethodsAndAES(t *testing.T) {
	a, _ := os.ReadFile("testdata/a.txt")
	b, _ := os.ReadFile("testdata/b.bin")
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	RegisterCompressors(w)
	for _, m := range []uint16{BZIP2, LZMA, XZ, PPMd, zip.Deflate} {
		fw, err := CreateHeader(w, &zip.FileHeader{Name: fmt.Sprintf("plain-%d.txt", m), Method: m})
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(a)
	}
	for _, m := range []uint16{zip.Store, zip.Deflate, LZMA} {
		ew, err := CreateEncrypted(w, &zip.FileHeader{Name: "secret-" + string(rune('0'+m%10)) + ".bin", Method: m}, "pa55")
		if err != nil {
			t.Fatal(err)
		}
		ew.Write(b)
		if err := ew.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	m := readAll(t, z, "pa55")
	for name, got := range m {
		want := a
		if strings.HasPrefix(name, "secret") {
			want = b
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s mismatch", name)
		}
	}
	if _, err := exec.LookPath("7z"); err == nil {
		os.WriteFile(t.TempDir()+"/x.zip", buf.Bytes(), 0o644)
		dir := t.TempDir()
		p := dir + "/x.zip"
		os.WriteFile(p, buf.Bytes(), 0o644)
		out, err := exec.Command("7z", "t", "-ppa55", p).CombinedOutput()
		if err != nil || !bytes.Contains(out, []byte("Everything is Ok")) {
			t.Fatalf("7z t: %v\n%s", err, out)
		}
	}
}

// LZMA entries without an end marker need the size from the header.
func TestLZMAWithoutEndMarker(t *testing.T) {
	a, _ := os.ReadFile("testdata/a.txt")
	var comp bytes.Buffer
	lw, _ := lzma.NewRawWriter(&comp, nil, false)
	lw.Write(a)
	lw.Close()
	p := lw.Props()
	hdr := []byte{9, 20, 5, 0, byte((p.PB*5+p.LP)*9 + p.LC)}
	hdr = binary.LittleEndian.AppendUint32(hdr, p.DictSize)
	raw := append(hdr, comp.Bytes()...)
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	fw, _ := w.CreateRaw(&zip.FileHeader{Name: "a.txt", Method: LZMA, CRC32: crc32.ChecksumIEEE(a),
		CompressedSize64: uint64(len(raw)), UncompressedSize64: uint64(len(a))})
	fw.Write(raw)
	w.Close()
	z, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if m := readAll(t, z, ""); !bytes.Equal(m["a.txt"], a) {
		t.Fatal("mismatch")
	}
}

func TestRegisterDecompressors(t *testing.T) {
	RegisterDecompressors()
	RegisterDecompressors()
	z, err := zip.OpenReader("testdata/7z-Deflate64.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	rc, err := z.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(rc); err != nil {
		t.Fatal(err)
	}
}
