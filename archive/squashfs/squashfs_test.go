package squashfs

import (
	"bytes"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// makeTree builds a directory covering the cases the writer handles.
func makeTree(t *testing.T) string {
	dir := t.TempDir()
	r := rand.New(rand.NewSource(3))
	w := func(name string, b []byte, mode os.FileMode) {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, mode); err != nil {
			t.Fatal(err)
		}
		os.Chmod(p, mode)
	}
	rnd := func(n int) []byte { b := make([]byte, n); r.Read(b); return b }
	w("empty", nil, 0o644)
	w("one", []byte("x"), 0o600)
	w("exact", bytes.Repeat([]byte("ab"), 64<<10), 0o644)
	w("multi", append(bytes.Repeat([]byte("text "), 100000), rnd(1000)...), 0o755)
	w("random", rnd(300000), 0o644)
	w("usr/bin/app", rnd(5000), 0o755)
	w("usr/share/doc/a/b/c/deep.txt", []byte("deep"), 0o644)
	os.Mkdir(filepath.Join(dir, "emptydir"), 0o700)
	os.Symlink("usr/bin/app", filepath.Join(dir, "AppRun"))
	os.Symlink("../../../nowhere", filepath.Join(dir, "usr/dangling"))
	// A directory big enough to need several headers and an extended inode.
	for i := 0; i < 1500; i++ {
		w(fmt.Sprintf("many/%04d-%s", i, strings.Repeat("n", 40)), []byte(strconv.Itoa(i)), 0o644)
	}
	return dir
}

func unsquash(t *testing.T, img string, offset int64) string {
	t.Helper()
	us, err := exec.LookPath("unsquashfs")
	if err != nil {
		t.Skip("unsquashfs not installed")
	}
	out := filepath.Join(t.TempDir(), "x")
	// unsquashfs gives directories their stored modes, read-only ones
	// included (fstest.MapFS's implied directories are 0555).
	testutil.MakeRemovable(t, out)
	args := []string{"-no-progress", "-no-xattrs", "-d", out}
	if offset > 0 {
		args = append(args, "-o", strconv.FormatInt(offset, 10))
	}
	args = append(args, img)
	if b, err := exec.Command(us, args...).CombinedOutput(); err != nil {
		t.Fatalf("unsquashfs: %v\n%s", err, b)
	}
	return out
}

// compare checks that two trees have the same entries, modes, symlink
// targets and contents.
func compare(t *testing.T, want, got string) {
	t.Helper()
	n := 0
	filepath.WalkDir(want, func(p string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(want, p)
		q := filepath.Join(got, rel)
		wi, _ := os.Lstat(p)
		gi, err := os.Lstat(q)
		if err != nil {
			t.Fatalf("%s missing", rel)
		}
		if wi.Mode() != gi.Mode() {
			t.Errorf("%s: mode %v, want %v", rel, gi.Mode(), wi.Mode())
		}
		switch {
		case wi.Mode()&fs.ModeSymlink != 0:
			a, _ := os.Readlink(p)
			b, _ := os.Readlink(q)
			if a != b {
				t.Errorf("%s: link %q, want %q", rel, b, a)
			}
		case wi.Mode().IsRegular():
			a, _ := os.ReadFile(p)
			b, _ := os.ReadFile(q)
			if !bytes.Equal(a, b) {
				t.Errorf("%s: content differs", rel)
			}
		case wi.IsDir():
			a, _ := os.ReadDir(p)
			b, _ := os.ReadDir(q)
			if len(a) != len(b) {
				t.Errorf("%s: %d entries, want %d", rel, len(b), len(a))
			}
		}
		n++
		return nil
	})
	if n < 1500 {
		t.Fatalf("only %d entries compared", n)
	}
}

func TestUnsquashfs(t *testing.T) {
	src := makeTree(t)
	for _, c := range []Compression{Zstd, Gzip} {
		img := filepath.Join(t.TempDir(), "img")
		f, _ := os.Create(img)
		if err := WriteDir(f, src, &Options{Compression: c, BlockSize: 64 << 10}); err != nil {
			t.Fatal(err)
		}
		f.Close()
		if st, _ := os.Stat(img); st.Size()%4096 != 0 {
			t.Errorf("image size %d not padded", st.Size())
		}
		compare(t, src, unsquash(t, img, 0))
	}
}

func TestOffsetAndModTime(t *testing.T) {
	src := makeTree(t)
	img := filepath.Join(t.TempDir(), "img")
	f, _ := os.Create(img)
	f.Write(bytes.Repeat([]byte{0x7f}, 12345)) // like an AppImage runtime
	mt := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := WriteDir(f, src, &Options{ModTime: mt}); err != nil {
		t.Fatal(err)
	}
	f.Close()
	out := unsquash(t, img, 12345)
	if st, _ := os.Stat(filepath.Join(out, "multi")); !st.ModTime().Equal(mt) {
		t.Errorf("mtime %v", st.ModTime())
	}
	// Same input, same bytes.
	img2 := filepath.Join(t.TempDir(), "img")
	f, _ = os.Create(img2)
	f.Write(bytes.Repeat([]byte{0x7f}, 12345))
	WriteDir(f, src, &Options{ModTime: mt})
	f.Close()
	a, _ := os.ReadFile(img)
	b, _ := os.ReadFile(img2)
	if !bytes.Equal(a, b) {
		t.Error("output not reproducible")
	}
}

func TestFS(t *testing.T) {
	m := fstest.MapFS{
		"a.txt":     {Data: []byte("hello"), Mode: 0o644},
		"d/b.bin":   {Data: bytes.Repeat([]byte{1}, 200000), Mode: 0o755},
		"d/e/c.txt": {Data: []byte("c"), Mode: 0o600},
	}
	img := filepath.Join(t.TempDir(), "img")
	f, _ := os.Create(img)
	if err := Write(f, m, &Options{Compression: Gzip}); err != nil {
		t.Fatal(err)
	}
	f.Close()
	out := unsquash(t, img, 0)
	if b, _ := os.ReadFile(filepath.Join(out, "d/b.bin")); len(b) != 200000 {
		t.Fatal("d/b.bin")
	}
	if st, _ := os.Stat(filepath.Join(out, "d/e/c.txt")); st.Mode().Perm() != 0o600 {
		t.Fatal("mode")
	}
}

// WriteDir follows a symlink given as the directory itself: the root of
// an image must be a directory.
func TestWriteDirRootSymlink(t *testing.T) {
	d := t.TempDir()
	real := filepath.Join(d, "real")
	os.Mkdir(real, 0o755)
	os.WriteFile(filepath.Join(real, "f"), []byte("x"), 0o644)
	if err := os.Symlink("real", filepath.Join(d, "link")); err != nil {
		t.Skip(err)
	}
	img := filepath.Join(d, "img")
	f, _ := os.Create(img)
	if err := WriteDir(f, filepath.Join(d, "link"), nil); err != nil {
		t.Fatal(err)
	}
	f.Close()
	out := unsquash(t, img, 0)
	if b, err := os.ReadFile(filepath.Join(out, "f")); err != nil || string(b) != "x" {
		t.Fatalf("f: %q %v", b, err)
	}
}

// Names longer than SquashFS's 256 bytes cannot be stored; writing one
// used to produce an image that readers reject as corrupt.
func TestLongName(t *testing.T) {
	for _, n := range []int{256, 257} {
		m := fstest.MapFS{strings.Repeat("a", n): {Data: []byte("x"), Mode: 0o644}}
		img := filepath.Join(t.TempDir(), "img")
		f, _ := os.Create(img)
		err := Write(f, m, nil)
		f.Close()
		if n > 256 {
			if err == nil {
				t.Errorf("%d-byte name accepted", n)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		// Listed, not extracted: the host's own limit is 255 bytes.
		us, err := exec.LookPath("unsquashfs")
		if err != nil {
			t.Skip("unsquashfs not installed")
		}
		b, err := exec.Command(us, "-l", img).CombinedOutput()
		if err != nil || !strings.Contains(string(b), strings.Repeat("a", n)) {
			t.Fatalf("unsquashfs -l: %v\n%s", err, b)
		}
	}
}

// linkFS is a MapFS whose entry "l" is a symlink to target. It answers
// Lstat and ReadLink for "l" itself rather than through MapFS, which
// follows symlinks (its Data is the target) from Go 1.25 on and has no
// Lstat before then (issue #65).
type linkFS struct {
	fstest.MapFS
	target string
}

func (l linkFS) ReadLink(name string) (string, error) {
	if name == "l" {
		return l.target, nil
	}
	return "", &fs.PathError{Op: "readlink", Path: name, Err: fs.ErrInvalid}
}

func (l linkFS) Lstat(name string) (fs.FileInfo, error) {
	if name == "l" {
		return linkInfo{}, nil
	}
	return fs.Stat(l.MapFS, name)
}

// linkInfo describes linkFS's symlink "l".
type linkInfo struct{}

func (linkInfo) Name() string       { return "l" }
func (linkInfo) Size() int64        { return 0 }
func (linkInfo) Mode() fs.FileMode  { return fs.ModeSymlink | 0o777 }
func (linkInfo) ModTime() time.Time { return time.Time{} }
func (linkInfo) IsDir() bool        { return false }
func (linkInfo) Sys() any           { return nil }

// From Go 1.25 fstest.MapFS implements ReadLink and Lstat itself, with a
// symlink's target in Data; Write stores its symlinks as links, not
// followed (issue #65).
func TestMapFSSymlink(t *testing.T) {
	m := fstest.MapFS{
		"d/f":  {Data: []byte("x"), Mode: 0o644},
		"link": {Data: []byte("d/f"), Mode: fs.ModeSymlink | 0o777},
		"dl":   {Data: []byte("d"), Mode: fs.ModeSymlink | 0o777},
	}
	if _, ok := fs.FS(m).(ReadLinkFS); !ok {
		t.Skip("fstest.MapFS has no ReadLink before Go 1.25")
	}
	img := filepath.Join(t.TempDir(), "img")
	f, _ := os.Create(img)
	if err := Write(f, m, nil); err != nil {
		t.Fatal(err)
	}
	f.Close()
	out := unsquash(t, img, 0)
	for name, want := range map[string]string{"link": "d/f", "dl": "d"} {
		if got, err := os.Readlink(filepath.Join(out, name)); err != nil || got != want {
			t.Errorf("%s: %q %v, want link to %q", name, got, err, want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(out, "d/f")); err != nil || string(b) != "x" {
		t.Errorf("d/f: %q %v", b, err)
	}
}

// Symlink targets longer than a page cannot be read back by the kernel
// (and over 64 KiB not by unsquashfs); writing one is an error.
func TestLongSymlink(t *testing.T) {
	for _, n := range []int{4096, 4097, 70000} {
		m := linkFS{fstest.MapFS{"l": {Mode: fs.ModeSymlink | 0o777}}, strings.Repeat("a", n)}
		f, _ := os.Create(filepath.Join(t.TempDir(), "img"))
		err := Write(f, m, nil)
		f.Close()
		if (err == nil) != (n <= 4096) {
			t.Errorf("%d-byte target: %v", n, err)
		}
	}
}
