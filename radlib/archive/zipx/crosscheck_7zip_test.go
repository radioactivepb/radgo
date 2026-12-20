package zipx

import (
	"archive/zip"
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCross7ZipZips has the installed 7-Zip (7zz, else 7z) write zips
// with each method it offers, plain and encrypted, and reads them back;
// then 7-Zip tests zips written here with every method.
func TestCross7ZipZips(t *testing.T) {
	var exe string
	for _, name := range []string{"7zz", "7z"} {
		if p, err := exec.LookPath(name); err == nil {
			exe = p
			break
		}
	}
	if exe == "" {
		t.Skip("7-Zip not installed")
	}
	a, _ := os.ReadFile("testdata/a.txt")
	rng := rand.New(rand.NewSource(3))
	files := map[string][]byte{
		"text.txt": bytes.Repeat(a, 1+(1<<20)/max(len(a), 1)),
		"skew.bin": make([]byte, 200000),
		"empty":    nil,
	}
	for i := range files["skew.bin"] {
		files["skew.bin"][i] = byte(rng.ExpFloat64() * 6)
	}
	src := t.TempDir()
	for n, b := range files {
		os.WriteFile(filepath.Join(src, n), b, 0o644)
	}
	dir := t.TempDir()
	for _, m := range []string{"Deflate", "Deflate64", "BZip2", "LZMA", "PPMd", "XZ", "ZSTD"} {
		for _, enc := range []string{"", "ZipCrypto", "AES128", "AES256"} {
			name := m + "-" + enc
			arc := filepath.Join(dir, name+".zip")
			args := []string{"a", "-tzip", "-bd", "-mm=" + m}
			if enc != "" {
				args = append(args, "-pSecret1", "-mem="+enc)
			}
			cmd := exec.Command(exe, append(args, arc, ".")...)
			cmd.Dir = src
			if out, err := cmd.CombinedOutput(); err != nil {
				if strings.Contains(string(out), "E_INVALIDARG") || strings.Contains(string(out), "E_NOTIMPL") || strings.Contains(string(out), "Unsupported") || strings.Contains(string(out), "Not implemented") {
					t.Logf("%s: this 7-Zip does not write it", name)
					break
				}
				t.Fatalf("%s: 7z: %v\n%s", name, err, out)
			}
			z, err := zip.OpenReader(arc)
			if err != nil {
				t.Fatal(err)
			}
			got := readAll(t, &z.Reader, "Secret1")
			z.Close()
			for n, want := range files {
				if !bytes.Equal(got[n], want) {
					t.Errorf("%s %s: %d bytes, want %d", name, n, len(got[n]), len(want))
				}
			}
		}
	}

	// The other way: every method this package writes, plain and AES.
	for _, method := range []uint16{zip.Deflate, BZIP2, LZMA, Zstd, XZ, PPMd} {
		for _, pw := range []string{"", "Secret1"} {
			var buf bytes.Buffer
			w := zip.NewWriter(&buf)
			RegisterCompressors(w)
			for n, b := range files {
				if method == XZ && len(b) == 0 {
					// 7-Zip doesn't read an xz stream for an empty entry
					// and then calls the stream extra data; see RegisterCompressors.
					continue
				}
				fh := &zip.FileHeader{Name: n, Method: method}
				var err error
				var fw interface{ Write([]byte) (int, error) }
				if pw != "" {
					c, e := CreateEncrypted(w, fh, pw)
					fw, err = c, e
					if err == nil {
						c.Write(b)
						c.Close()
						continue
					}
				} else {
					fw, err = CreateHeader(w, fh)
				}
				if err != nil {
					t.Fatalf("method %d: %v", method, err)
				}
				fw.Write(b)
			}
			w.Close()
			p := filepath.Join(dir, "ours.zip")
			os.WriteFile(p, buf.Bytes(), 0o644)
			args := []string{"t", p}
			if pw != "" {
				args = append(args, "-p"+pw)
			}
			out, err := exec.Command(exe, args...).CombinedOutput()
			if err != nil && (bytes.Contains(out, []byte("Not implemented")) || bytes.Contains(out, []byte("Unsupported Method"))) {
				t.Logf("method %d (password %q): this 7-Zip does not read it", method, pw)
				continue
			}
			if err != nil || !bytes.Contains(out, []byte("Everything is Ok")) {
				t.Errorf("7z t of method %d (password %q): %v\n%s", method, pw, err, out)
			}
		}
	}
}
