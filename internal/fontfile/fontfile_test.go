package fontfile

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

const testFont = "../../radui/text/testdata/dejavu.ttf"

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// fontCopy returns the path of a copy of the test font, and its bytes.
func fontCopy(t *testing.T) (string, []byte) {
	t.Helper()
	b, err := os.ReadFile(testFont)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "f.ttf")
	write(t, p, b)
	return p, b
}

func testShared(t *testing.T, read func(string) (*File, error)) {
	p, b := fontCopy(t)
	files := make([]*File, 8)
	var wg sync.WaitGroup
	for i := range files {
		wg.Add(1)
		go func() {
			defer wg.Done()
			files[i], _ = read(p)
		}()
	}
	wg.Wait()
	for _, f := range files {
		if f == nil || f != files[0] {
			t.Fatal("a file held by the program was read again")
		}
	}

	// A new file under the name is read, and the old one stays as it was.
	write(t, p+".new", append(bytes.Clone(b), 0, 0, 0, 0))
	if err := os.Rename(p+".new", p); err != nil {
		t.Fatal(err)
	}
	f, err := read(p)
	if err != nil || f == files[0] || f.Info.Size() != int64(len(b))+4 {
		t.Fatalf("after a new file: %v, %v", f, err)
	}
	if _, err := files[0].Fonts.Font(0); err != nil {
		t.Errorf("the old file: %v", err)
	}
	runtime.KeepAlive(files)

	// The file can be deleted while it is in use.
	if err := os.Remove(p); err != nil {
		t.Error(err)
	}
	if _, err := read(p); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("no file: %v", err)
	}
	if _, err := read(filepath.Dir(p)); err == nil {
		t.Error("a folder was read")
	}
	write(t, p, []byte("not a font"))
	if _, err := read(p); err == nil {
		t.Error("read what is not a font")
	}
}

func TestReadShares(t *testing.T) { testShared(t, Read) }

func TestMapShares(t *testing.T) { testShared(t, Map) }

// What nothing holds is collected.
func TestReadCollected(t *testing.T) {
	p, _ := fontCopy(t)
	if _, err := Read(p); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		runtime.GC()
		if slots[p].file.Value() == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Error("the file is kept")
}

// changing is a file that another program rewrites after its first n reads
// began.
type changing struct {
	*os.File
	path string
	next [][]byte
	t    *testing.T
}

func (c *changing) ReadAt(b []byte, off int64) (int, error) {
	n, err := c.File.ReadAt(b[:len(b)/2], off)
	if err != nil {
		return n, err
	}
	if len(c.next) > 0 {
		write(c.t, c.path, c.next[0])
		at := time.Unix(1e9+int64(len(c.next)), 0) // whatever the clock's steps
		if err := os.Chtimes(c.path, at, at); err != nil {
			c.t.Fatal(err)
		}
		c.next = c.next[1:]
	}
	m, err := c.File.ReadAt(b[n:], off+int64(n))
	return n + m, err
}

// A file written to while it is read is not put together of two versions.
func TestReadWhileWritten(t *testing.T) {
	version := func(b byte, n int) []byte { return bytes.Repeat([]byte{b}, n) }
	for _, tt := range []struct {
		next [][]byte
		want []byte // nil: an error
	}{
		{nil, version(1, 1000)},
		{[][]byte{version(2, 1000)}, version(2, 1000)},
		{[][]byte{version(2, 1000), version(3, 700)}, version(3, 700)},
		{[][]byte{version(2, 1000), version(3, 1001), version(4, 1002), version(5, 1003), version(6, 1004)}, nil},
	} {
		p := filepath.Join(t.TempDir(), "f")
		write(t, p, version(1, 1000))
		fh, info, err := Open(p)
		if err != nil {
			t.Fatal(err)
		}
		b, info, err := readAll(&changing{fh, p, tt.next, t}, info)
		fh.Close()
		if !bytes.Equal(b, tt.want) || (err == nil) != (tt.want != nil) {
			t.Errorf("%d changes: %d bytes, %v", len(tt.next), len(b), err)
		}
		if err == nil && info.Size() != int64(len(b)) {
			t.Errorf("%d changes: the state of another version", len(tt.next))
		}
	}
}
