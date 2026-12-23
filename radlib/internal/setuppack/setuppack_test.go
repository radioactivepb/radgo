package setuppack

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

// testPE is a small PE32+ program with one section: the headers in 512
// bytes, then 512 bytes of data.
func testPE() []byte {
	b := make([]byte, 1024)
	le := binary.LittleEndian
	copy(b, "MZ")
	le.PutUint32(b[0x3c:], 64)
	copy(b[64:], "PE\x00\x00")
	le.PutUint16(b[68:], 0x8664)
	le.PutUint16(b[70:], 1)   // sections
	le.PutUint16(b[84:], 240) // optional header size
	opt := 88
	le.PutUint16(b[opt:], 0x20b)
	le.PutUint32(b[opt+60:], 512) // SizeOfHeaders
	le.PutUint32(b[opt+108:], 16) // directories
	s := opt + 240
	le.PutUint32(b[s+16:], 512) // SizeOfRawData
	le.PutUint32(b[s+20:], 512) // PointerToRawData
	return b
}

const securityDir = 88 + 112 + 4*8

// sign appends a certificate table to a PE program as signtool does.
func sign(b []byte) []byte {
	b = slices.Clone(b)
	for len(b)%8 != 0 {
		b = append(b, 0)
	}
	cert := bytes.Repeat([]byte{0x30}, 64)
	binary.LittleEndian.PutUint32(b[securityDir:], uint32(len(b)))
	binary.LittleEndian.PutUint32(b[securityDir+4:], uint32(len(cert)))
	return append(b, cert...)
}

// wrap places zipped behind stub with a header that fits it.
func wrap(stub, zipped []byte) []byte {
	b := slices.Clone(stub)
	b = append(b, make([]byte, round8(int64(len(b)))-int64(len(b)))...)
	b = append(b, magic...)
	b = binary.LittleEndian.AppendUint64(b, uint64(len(zipped)))
	sum := sha256.Sum256(zipped)
	b = append(append(b, sum[:]...), zipped...)
	return append(b, make([]byte, round8(int64(len(b)))-int64(len(b)))...)
}

var mtime = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

func testManifest() *Manifest {
	return &Manifest{Format: 1, ID: "org.example.Pad", Name: "Pad", Version: "1.0", Publisher: "Example",
		Summary: "Edits text", Homepage: "https://example.org",
		Types:   assoc.Types{Schemes: []string{"pad"}, Files: []assoc.FileType{{MIME: "text/x-pad", Patterns: []string{"*.pad"}}}},
		Program: "pad.exe", Uninstaller: "uninstall.exe"}
}

var contents = map[string]string{"pad.exe": "MZ pad", "uninstall.exe": "MZ un", "data/é.txt": strings.Repeat("text ", 1000), "empty": ""}

// testFiles writes contents to a folder and lists them, in no order.
func testFiles(t testing.TB) []File {
	t.Helper()
	dir := t.TempDir()
	var files []File
	i := 0
	for name, c := range contents {
		p := filepath.Join(dir, string(rune('a'+i)))
		i++
		if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, File{Name: name, Path: p})
	}
	return files
}

func writeStub(t testing.TB, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "stub.exe")
	if err := os.WriteFile(p, b, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// build is a setup program over testPE.
func build(t testing.TB) []byte {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "setup.exe")
	if err := Append(dst, writeStub(t, testPE()), testManifest(), testFiles(t), mtime); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func open(b []byte) (*Payload, error) { return Open(bytes.NewReader(b), int64(len(b))) }

func TestRoundTrip(t *testing.T) {
	b := build(t)
	if len(b)%8 != 0 || !bytes.HasPrefix(b, testPE()) {
		t.Fatalf("%d bytes, or the stub changed", len(b))
	}
	if !bytes.Equal(b, build(t)) {
		t.Error("the same input gave other bytes")
	}
	for name, setup := range map[string][]byte{"unsigned": b, "signed": sign(b)} {
		p, err := open(setup)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want, got := testManifest(), p.Manifest
		if !reflect.DeepEqual(got, *want) {
			t.Errorf("%s: manifest %+v", name, got)
		}
		n := 0
		err = fs.WalkDir(p.Files, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			n++
			c, err := fs.ReadFile(p.Files, path)
			if err != nil || string(c) != contents[path] || !d.Type().IsRegular() {
				t.Errorf("%s: %s = %q, %v", name, path, c, err)
			}
			return nil
		})
		if err != nil || n != len(contents) {
			t.Errorf("%s: %d files, %v", name, n, err)
		}
	}
}

func TestAppendRefuses(t *testing.T) {
	files := testFiles(t)
	with := func(name string) []File { return append(slices.Clone(files), File{Name: name, Path: files[0].Path}) }
	manifestWith := func(f func(*Manifest)) *Manifest { m := testManifest(); f(m); return m }
	for _, c := range []struct {
		name  string
		stub  []byte
		m     *Manifest
		files []File
		want  string
	}{
		{"not a program", []byte("text"), testManifest(), files, "not a PE"},
		{"signed stub", sign(testPE()), testManifest(), files, "signed already"},
		{"overlay", append(testPE(), 1), testManifest(), files, "does not end"},
		{"cut stub", testPE()[:1000], testManifest(), files, "does not end"},
		{"bad name", testPE(), testManifest(), with("a:b"), "a:b"},
		{"climbing", testPE(), testManifest(), with("../a"), "../a"},
		{"case", testPE(), testManifest(), with("PAD.exe"), "only in case"},
		{"twice", testPE(), testManifest(), with("pad.exe"), "twice"},
		{"format", testPE(), manifestWith(func(m *Manifest) { m.Format = 0 }), files, "format"},
		{"no program", testPE(), manifestWith(func(m *Manifest) { m.Program = "x.exe" }), files, "not one of the files"},
		{"no uninstaller", testPE(), manifestWith(func(m *Manifest) { m.Uninstaller = "x.exe" }), files, "not one of the files"},
		{"line break", testPE(), manifestWith(func(m *Manifest) { m.Publisher = "X\n\nVerified" }), files, "control"},
		{"reordered text", testPE(), manifestWith(func(m *Manifest) { m.Name = "Pad\u202Eexe" }), files, "control"},
		{"program uninstalls", testPE(), manifestWith(func(m *Manifest) { m.Uninstaller = m.Program }), files, "is the program"},
		{"large manifest", testPE(), manifestWith(func(m *Manifest) { m.Types.Schemes = []string{strings.Repeat("a", maxManifest)} }), files, "larger"},
		{"missing file", testPE(), testManifest(), append(slices.Clone(files), File{Name: "gone", Path: "/does/not/exist"}), "gone"},
		{"a folder", testPE(), testManifest(), append(slices.Clone(files), File{Name: "dir", Path: t.TempDir()}), "not a regular file"},
	} {
		dir := t.TempDir()
		err := Append(filepath.Join(dir, "setup.exe"), writeStub(t, c.stub), c.m, c.files, mtime)
		if err == nil || !strings.Contains(err.Error(), c.want) && c.name != "missing file" {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("%s: left %v", c.name, left)
		}
	}
}

func TestOpenNoPayload(t *testing.T) {
	for name, b := range map[string][]byte{
		"empty":         nil,
		"text":          []byte(strings.Repeat("text", 100)),
		"stub":          testPE(),
		"signed stub":   sign(testPE()),
		"other data":    append(testPE(), "something else"...),
		"only zeros":    append(testPE(), make([]byte, 64)...),
		"cut headers":   testPE()[:100],
		"huge e_lfanew": append([]byte("MZ"), bytes.Repeat([]byte{0xff}, 100)...),
	} {
		if _, err := open(b); !errors.Is(err, ErrNoPayload) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOpenDamaged(t *testing.T) {
	b := build(t)
	zipStart := 1024 + headerSize
	zipEnd := zipStart + int(binary.LittleEndian.Uint64(b[1024+len(magic):]))
	// Cut anywhere from inside the program on.
	for n := 600; n < zipEnd; n += 7 {
		_, err := open(b[:n])
		if n == 1024 { // the whole stub and nothing else
			continue
		}
		if !errors.Is(err, ErrDamaged) {
			t.Fatalf("cut to %d: %v", n, err)
		}
	}
	for _, i := range []int{zipStart - 1, zipStart, zipStart + 100, zipEnd - 1} {
		c := slices.Clone(b)
		c[i] ^= 1
		if _, err := open(c); !errors.Is(err, ErrDamaged) {
			t.Errorf("byte %d changed: %v", i, err)
		}
	}
}

type entry struct {
	name  string
	data  string
	alter func(*zip.FileHeader)
}

// rawZip writes entries with headers a test may make wrong.
func rawZip(t testing.TB, entries ...entry) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, e := range entries {
		var packed bytes.Buffer
		fw, _ := flate.NewWriter(&packed, flate.BestCompression)
		io.WriteString(fw, e.data)
		fw.Close()
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate, CRC32: crc32.ChecksumIEEE([]byte(e.data)),
			CompressedSize64: uint64(packed.Len()), UncompressedSize64: uint64(len(e.data))}
		if e.alter != nil {
			e.alter(h)
		}
		w, err := zw.CreateRaw(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(packed.Bytes())
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

const goodManifest = `{"format":1,"id":"a.b","name":"A","program":"a"}`

func TestOpenHostile(t *testing.T) {
	m := entry{name: manifest, data: goodManifest}
	a := entry{name: "files/a", data: "a"}
	if _, err := open(wrap(testPE(), rawZip(t, m, a))); err != nil {
		t.Fatalf("the good one: %v", err)
	}
	mani := func(s string) []entry { return []entry{{name: manifest, data: s}, a} }
	plus := func(e entry) []entry { return []entry{m, a, e} }
	for name, entries := range map[string][]entry{
		"empty":            {},
		"no manifest":      {a},
		"manifest second":  {a, m},
		"unknown field":    mani(`{"format":1,"program":"a","run":"b"}`),
		"format 2":         mani(`{"format":2,"program":"a"}`),
		"trailing data":    mani(goodManifest + "{}"),
		"not JSON":         mani("x"),
		"large manifest":   mani(goodManifest + strings.Repeat(" ", maxManifest)),
		"missing program":  mani(`{"format":1,"program":"b"}`),
		"outside files":    plus(entry{name: "b", data: "b"}),
		"second manifest":  plus(m),
		"climbing":         plus(entry{name: "files/../b"}),
		"absolute":         plus(entry{name: "/files/b"}),
		"stream":           plus(entry{name: "files/b:c"}),
		"device":           plus(entry{name: "files/NUL"}),
		"case":             plus(entry{name: "files/A"}),
		"twice":            plus(a),
		"folder":           plus(entry{name: "files/d/"}),
		"file and folder":  plus(entry{name: "files/a/b"}),
		"encrypted":        plus(entry{name: "files/b", alter: func(h *zip.FileHeader) { h.Flags |= 1 }}),
		"stored":           plus(entry{name: "files/b", alter: func(h *zip.FileHeader) { h.Method = zip.Store }}),
		"link":             plus(entry{name: "files/b", alter: func(h *zip.FileHeader) { h.SetMode(fs.ModeSymlink | 0o777) }}),
		"huge size":        plus(entry{name: "files/b", alter: func(h *zip.FileHeader) { h.UncompressedSize64 = 1 << 60 }}),
		"huge packed size": plus(entry{name: "files/b", alter: func(h *zip.FileHeader) { h.CompressedSize64 = 1 << 60 }}),
		"long name":        plus(entry{name: "files/" + strings.Repeat("a/", 2000) + "b"}),
	} {
		if _, err := open(wrap(testPE(), rawZip(t, entries...))); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestSizeLimit: a file never gives more than the size it declares.
func TestSizeLimit(t *testing.T) {
	long := entry{name: "files/a", data: strings.Repeat("a", 100_000), alter: func(h *zip.FileHeader) { h.UncompressedSize64 = 10 }}
	p, err := open(wrap(testPE(), rawZip(t, entry{name: manifest, data: goodManifest}, long)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := p.Files.Open("a")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err == nil || len(b) > 10 {
		t.Errorf("read %d bytes, %v", len(b), err)
	}
}

func FuzzOpen(f *testing.F) {
	b := build(f)
	f.Add(b, false)
	f.Add(sign(b), false)
	f.Add(testPE(), false)
	f.Add(b[:1100], false)
	f.Add(rawZip(f, entry{name: manifest, data: goodManifest}, entry{name: "files/a", data: "a"}), true)
	f.Add(rawZip(f, entry{name: manifest, data: goodManifest}, entry{name: "files/a/../b", data: "a"}), true)
	f.Fuzz(func(t *testing.T, b []byte, payload bool) {
		// The checksum would stop almost every change before the zip
		// is read, so half the inputs are a zip that gets a right one.
		if payload {
			b = wrap(testPE(), b)
		}
		p, err := open(b)
		if err != nil {
			return
		}
		read := 0
		fs.WalkDir(p.Files, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if f, err := p.Files.Open(path); err == nil {
				n, _ := io.CopyN(io.Discard, f, 1<<20)
				read += int(n)
				f.Close()
			}
			if read > 1<<22 {
				return fs.SkipAll
			}
			return nil
		})
	})
}

// TestPayloadInSignature: a signature does not cover its own table, so a
// payload in there is not the signer's and counts for nothing.
func TestPayloadInSignature(t *testing.T) {
	z := rawZip(t, entry{name: manifest, data: goodManifest}, entry{name: "files/a", data: "a"})
	b := wrap(testPE(), z)
	if _, err := open(b); err != nil {
		t.Fatal(err)
	}
	table := round8(int64(len(testPE())))
	for _, at := range []int64{table, table + 8, int64(len(b)) - 8} {
		c := slices.Clone(b)
		binary.LittleEndian.PutUint32(c[securityDir:], uint32(at))
		binary.LittleEndian.PutUint32(c[securityDir+4:], uint32(int64(len(c))-at))
		if _, err := open(c); err == nil {
			t.Errorf("payload read from a certificate table at %d (payload at %d)", at, table)
		}
	}
	if _, err := open(sign(b)); err != nil {
		t.Errorf("signed after packing: %v", err)
	}
}
