package extract

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/compress/xz"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

type entry struct {
	name, body, link string
	typ              byte
}

func makeTar(t *testing.T, es []entry) []byte {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, e := range es {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: e.typ, Linkname: e.link}
		if e.typ == tar.TypeDir || e.typ == tar.TypeSymlink || e.typ == tar.TypeLink {
			h.Size = 0
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			w.Write([]byte(e.body))
		}
	}
	w.Close()
	return buf.Bytes()
}

func writeFile(t *testing.T, b []byte, name string) string {
	p := filepath.Join(t.TempDir(), name)
	os.WriteFile(p, b, 0o644)
	return p
}

func TestTarCompressed(t *testing.T) {
	tb := makeTar(t, []entry{
		{name: "dir/", typ: tar.TypeDir},
		{name: "dir/a.txt", body: "alpha", typ: tar.TypeReg},
		{name: "b.txt", body: "beta", typ: tar.TypeReg},
		{name: "dir/hard", link: "dir/a.txt", typ: tar.TypeLink},
		{name: "dir/sym", link: "a.txt", typ: tar.TypeSymlink},
	})
	var gz bytes.Buffer
	g := gzip.NewWriter(&gz)
	g.Write(tb)
	g.Close()
	xzb, _ := xz.Encode(tb, nil)
	for name, data := range map[string][]byte{"x.tar": tb, "x.tar.gz": gz.Bytes(), "x.tar.xz": xzb} {
		dst := t.TempDir()
		if err := File(dst, writeFile(t, data, name), &Options{Symlinks: true}); err != nil {
			testutil.SkipIfSymlinkPrivilege(t, err)
			t.Fatalf("%s: %v", name, err)
		}
		for p, want := range map[string]string{"dir/a.txt": "alpha", "b.txt": "beta", "dir/hard": "alpha", "dir/sym": "alpha"} {
			got, err := os.ReadFile(filepath.Join(dst, p))
			if err != nil || string(got) != want {
				t.Fatalf("%s %s: %q %v", name, p, got, err)
			}
		}
		if st, _ := os.Lstat(filepath.Join(dst, "dir/sym")); st.Mode()&fs.ModeSymlink == 0 {
			t.Fatalf("%s: dir/sym is not a symlink", name)
		}
	}
}

func TestSingleCompressedFile(t *testing.T) {
	b, _ := xz.Encode([]byte("just a file"), nil)
	dst := t.TempDir()
	if err := File(dst, writeFile(t, b, "notes.txt.xz"), nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dst, "notes.txt"))
	if string(got) != "just a file" {
		t.Fatalf("%q", got)
	}
}

func TestUnsafeEntries(t *testing.T) {
	cases := [][]entry{
		{{name: "../evil", body: "x", typ: tar.TypeReg}},
		{{name: "/etc/evil", body: "x", typ: tar.TypeReg}},
		{{name: "a/../../evil", body: "x", typ: tar.TypeReg}},
		{{name: "link", link: "../../etc", typ: tar.TypeSymlink}},
		{{name: "link", link: "/etc", typ: tar.TypeSymlink}},
		// A symlink to a directory inside, then a link through it that
		// would climb out from the real location.
		{{name: "d", link: ".", typ: tar.TypeSymlink}, {name: "d/e", link: "..", typ: tar.TypeSymlink}},
		// A symlink pointing out, then a file written through it.
		{{name: "out", link: "../", typ: tar.TypeSymlink}, {name: "out/evil", body: "x", typ: tar.TypeReg}},
		{{name: "h", link: "../outside", typ: tar.TypeLink}},
		// A link up to the destination itself, then a link whose target
		// cleans to "a/b" but really resolves to the destination's parent.
		{{name: "a/b/s", link: "../..", typ: tar.TypeSymlink}, {name: "e", link: "a/b/s/..", typ: tar.TypeSymlink}},
	}
	for i, es := range cases {
		parent := t.TempDir()
		dst := filepath.Join(parent, "dst")
		err := Reader(dst, bytes.NewReader(makeTar(t, es)), "x.tar", &Options{Symlinks: true})
		if err == nil {
			t.Fatalf("case %d: no error", i)
		}
		if _, serr := os.Lstat(filepath.Join(parent, "evil")); serr == nil {
			t.Fatalf("case %d: wrote outside", i)
		}
	}
}

func TestZipAndLimits(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, _ := w.Create("big.txt")
	f.Write(bytes.Repeat([]byte("z"), 1<<20))
	f, _ = w.Create("small.txt")
	f.Write([]byte("s"))
	w.Close()
	p := writeFile(t, buf.Bytes(), "a.zip")
	if err := File(t.TempDir(), p, &Options{MaxBytes: 1000}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxBytes: %v", err)
	}
	if err := File(t.TempDir(), p, &Options{MaxFiles: 1}); !errors.Is(err, ErrTooMany) {
		t.Fatalf("MaxFiles: %v", err)
	}
	dst := t.TempDir()
	if err := File(dst, p, nil); err != nil {
		t.Fatal(err)
	}
	if err := File(dst, p, nil); err == nil {
		t.Fatal("overwrote without Overwrite")
	}
	if err := File(dst, p, &Options{Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	w = zip.NewWriter(&buf)
	f, _ = w.Create("../../evil.txt")
	f.Write([]byte("x"))
	w.Close()
	if err := File(t.TempDir(), writeFile(t, buf.Bytes(), "b.zip"), nil); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("zip slip: %v", err)
	}
}

func Test7z(t *testing.T) {
	dst := t.TempDir()
	if err := File(dst, "../sevenzip/testdata/aes-header.7z", &Options{Password: "Secret1"}); err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile("../sevenzip/testdata/src/sub/deeper/c.txt")
	got, err := os.ReadFile(filepath.Join(dst, "sub/deeper/c.txt"))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(dst, "emptydir")); err != nil || !st.IsDir() {
		t.Fatal("emptydir missing")
	}
}
