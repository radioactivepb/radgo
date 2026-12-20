package sfnt

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// withDuplicates returns b, a single font, with its table directory
// grown to 65,535 entries by repeating the record of table dup, each
// copy claiming length 0xFFFFFFFF (issue #167).
func withDuplicates(t testing.TB, b []byte, dup string) []byte {
	t.Helper()
	nt := int(binary.BigEndian.Uint16(b[4:]))
	extra := 0xffff - nt
	shift := uint32(16 * extra)
	out := make([]byte, 0, len(b)+int(shift))
	out = append(out, b[:12]...)
	binary.BigEndian.PutUint16(out[4:], 0xffff)
	var rec []byte
	for i := range nt {
		r := bytes.Clone(b[12+16*i : 12+16*i+16])
		binary.BigEndian.PutUint32(r[8:], binary.BigEndian.Uint32(r[8:])+shift)
		out = append(out, r...)
		if string(r[:4]) == dup {
			rec = r
		}
	}
	if rec == nil {
		t.Fatalf("font has no %q table", dup)
	}
	binary.BigEndian.PutUint32(rec[12:], 0xffffffff)
	for range extra {
		out = append(out, rec...)
	}
	return append(out, b[12+16*nt:]...)
}

// A directory that repeats one table thousands of times is malformed
// (the OpenType directory is sorted by tag, so each tag appears once).
// Before #167 ReadInfo read every copy, allocating up to 1 MB each, and
// took tens of seconds on a 1 MB file.
func TestDuplicateTables(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("testdata", "dejavu-subset.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dup := range []string{"name", "cmap"} {
		b := withDuplicates(t, src, dup)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, _, ierr := ReadInfo(bytes.NewReader(b), 0)
		runtime.ReadMemStats(&after)
		// The directory itself is 1 MB; allow a few times that.
		if got := after.TotalAlloc - before.TotalAlloc; got > 8<<20 {
			t.Fatalf("%s: ReadInfo allocated %d bytes", dup, got)
		}
		if !errors.Is(ierr, ErrMalformed) {
			t.Errorf("%s: ReadInfo: %v, want ErrMalformed", dup, ierr)
		}
		if _, perr := Parse(b); !errors.Is(perr, ErrMalformed) {
			t.Errorf("%s: Parse: %v, want ErrMalformed", dup, perr)
		}
		// ReadInfo costs about what walking the directory in memory
		// costs, not one table read per entry.
		testutil.CheckRatio(t, 20,
			func() { Parse(b) },
			func() { ReadInfo(bytes.NewReader(b), 0) })
	}
}

// readTable allocates no more than the file holds, whatever length the
// directory claims, also for a reader with no Size method.
func TestReadTableBoundedByFile(t *testing.T) {
	file := bytes.Repeat([]byte{1}, 100)
	for _, r := range []io.ReaderAt{bytes.NewReader(file), onlyReaderAt{bytes.NewReader(file)}} {
		for _, tc := range []struct {
			off, n int64
			want   int
		}{
			{0, 1 << 26, 100},
			{40, 1 << 26, 60},
			{40, 10, 10},
			{100, 1 << 26, 0},
			{1 << 32, 1 << 26, 0},
		} {
			d, err := readTable(r, tc.off, tc.n, readerSize(r))
			if err != nil {
				t.Fatalf("%T readTable(%d, %d): %v", r, tc.off, tc.n, err)
			}
			// One 64 KiB chunk, with room for the runtime's size class.
			if len(d) != tc.want || cap(d) > 1<<17 {
				t.Errorf("%T readTable(%d, %d): len %d cap %d, want len %d", r, tc.off, tc.n, len(d), cap(d), tc.want)
			}
		}
	}
}

type onlyReaderAt struct{ r io.ReaderAt }

func (o onlyReaderAt) ReadAt(p []byte, off int64) (int, error) { return o.r.ReadAt(p, off) }

// A format 12 group whose start glyph is near 2^32 must not wrap around
// to a small glyph ID (issue #167).
func TestCmap12GlyphWrap(t *testing.T) {
	sub := make(data, 16+12)
	binary.BigEndian.PutUint16(sub[0:], 12)
	binary.BigEndian.PutUint32(sub[12:], 1)
	binary.BigEndian.PutUint32(sub[16:], 0x20)
	binary.BigEndian.PutUint32(sub[20:], 0x30)
	binary.BigEndian.PutUint32(sub[24:], 0xfffffffe)
	c := cmapTable{sub: sub, format: 12}
	for r := rune(0x20); r <= 0x30; r++ {
		if got := c.lookup(r); got != 0 {
			t.Errorf("U+%04X = %d, want 0", r, got)
		}
	}
}

// zeroReaderAt breaks the io.ReaderAt contract by returning 0, nil.
type zeroReaderAt struct{}

func (zeroReaderAt) ReadAt(p []byte, off int64) (int, error) { return 0, nil }

// readTable must not loop forever on a reader that returns 0, nil.
func TestReadTableZeroRead(t *testing.T) {
	d, err := readTable(zeroReaderAt{}, 0, 1<<20, -1)
	if err != nil || len(d) != 0 {
		t.Errorf("readTable = len %d, %v; want len 0, nil", len(d), err)
	}
}
