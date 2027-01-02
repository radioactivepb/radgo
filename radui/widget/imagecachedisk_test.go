package widget

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/internal/filecache"
)

func imageDiskLoad(t *testing.T, c *ImageCache, src any) {
	t.Helper()
	s, err := c.Load(context.Background(), src, 0, 0)
	if err != nil || s.W != 8 {
		t.Fatalf("Load %v: %v", src, err)
	}
}

func imageDiskFiles(t *testing.T, dir string) (names []string) {
	t.Helper()
	f := filecache.Files{Dir: dir}
	f.Walk(func(p string, _ os.FileInfo) { names = append(names, p) })
	return names
}

func TestImageCacheDisk(t *testing.T) {
	dir := t.TempDir()
	f := newFlakySource(t, nil, nil)
	open := func() *ImageCache { return NewImageCache(&ImageCacheOptions{Open: f.open, DiskDir: dir}) }
	imageDiskLoad(t, open(), "a")
	c := open() // the next start
	imageDiskLoad(t, c, "a")
	if f.count("a") != 1 {
		t.Fatalf("%d opens", f.count("a"))
	}
	c.Remove("a")
	if n := imageDiskFiles(t, dir); len(n) != 0 {
		t.Fatalf("Remove left %v", n)
	}
	imageDiskLoad(t, c, "a")
	c.Purge()
	imageDiskLoad(t, c, "a")
	if f.count("a") != 2 {
		t.Fatalf("%d opens: Purge keeps the disk", f.count("a"))
	}

	// A file cut short, and one that is not a picture, are fetched again.
	p := filecache.Path(dir, "a")
	whole, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	junk := append([]byte(imageDiskMagic), 0, 0, 0, 0, 0, 0, 0, 4, 'j', 'u', 'n', 'k')
	for i, bad := range [][]byte{whole[:len(whole)-20], junk, []byte("RL")} {
		if err := os.WriteFile(p, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		imageDiskLoad(t, open(), "a")
		if f.count("a") != 3+i {
			t.Fatalf("damage %d: %d opens", i, f.count("a"))
		}
		if got, _ := os.ReadFile(p); !bytes.Equal(got, whole) {
			t.Fatalf("damage %d: not written again", i)
		}
	}
}

func TestImageCacheDiskKey(t *testing.T) {
	dir := t.TempDir()
	f := newFlakySource(t, nil, nil)
	key := func(src any) string {
		name, _, _ := strings.Cut(src.(string), "?")
		if name == "private" {
			return ""
		}
		return name
	}
	open := func() *ImageCache { return NewImageCache(&ImageCacheOptions{Open: f.open, DiskDir: dir, DiskKey: key}) }
	imageDiskLoad(t, open(), "pic?sig=1")
	imageDiskLoad(t, open(), "pic?sig=2")
	if f.count("pic?sig=2") != 0 {
		t.Error("the signature is part of the name")
	}
	imageDiskLoad(t, open(), "private")
	imageDiskLoad(t, open(), "private")
	if f.count("private") != 2 {
		t.Error("a source with no name was kept")
	}
	if n := imageDiskFiles(t, dir); len(n) != 1 {
		t.Errorf("files %v", n)
	}
}

// What is not a picture, and what was removed while loading, is not
// written.
func TestImageCacheDiskNotKept(t *testing.T) {
	dir := t.TempDir()
	c := NewImageCache(&ImageCacheOptions{DiskDir: dir, Open: func(context.Context, any) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("<html>not found</html>")), nil
	}})
	if _, err := c.Load(context.Background(), "a", 0, 0); err == nil {
		t.Fatal("decoded")
	}
	z := newChangingSource(t)
	c2 := NewImageCache(&ImageCacheOptions{Open: z.open, DiskDir: dir})
	done := make(chan struct{})
	go func() { c2.Load(context.Background(), "b", 0, 0); close(done) }()
	<-z.started
	c2.Remove("b")
	close(z.release)
	<-done
	if n := imageDiskFiles(t, dir); len(n) != 0 {
		t.Errorf("files %v", n)
	}
	// Without Open the sources are files already.
	d := filepath.Join(t.TempDir(), "none")
	p := asyncImageFile(t, "a.png", asyncImagePNG(t, 8, 8))
	imageDiskLoad(t, NewImageCache(&ImageCacheOptions{DiskDir: d}), p)
	if _, err := os.Stat(d); err == nil {
		t.Error("files kept without Open")
	}
}

func TestImageCacheDiskBounded(t *testing.T) {
	dir := t.TempDir()
	f := newFlakySource(t, nil, nil)
	one := int64(imageDiskHead + len(f.data))
	c := NewImageCache(&ImageCacheOptions{Open: f.open, DiskDir: dir, MaxDiskBytes: 10 * one})
	for _, n := range strings.Split("abcdefghijklmnop", "") {
		imageDiskLoad(t, c, n)
	}
	var total int64
	for _, p := range imageDiskFiles(t, dir) {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		total += fi.Size()
	}
	if total == 0 || total > 10*one {
		t.Errorf("%d bytes kept, bound %d", total, 10*one)
	}
}
