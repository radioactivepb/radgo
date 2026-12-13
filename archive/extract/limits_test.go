package extract

import (
	"archive/tar"
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radlib-go/v2/archive/sevenzip"
)

// manyEntries streams a tar of n empty files without holding it in memory.
func manyEntries(n int) *io.PipeReader {
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		for i := range n {
			if err := tw.WriteHeader(&tar.Header{Name: "f" + itoa(i), Mode: 0o644, Typeflag: tar.TypeReg}); err != nil {
				pw.CloseWithError(err)
				return
			}
		}
		pw.CloseWithError(tw.Close())
	}()
	return pr
}

func itoa(i int) string {
	var b [20]byte
	n := len(b)
	for {
		n--
		b[n] = byte('0' + i%10)
		i /= 10
		if i == 0 {
			return string(b[n:])
		}
	}
}

// TestZeroMaxFilesFailsClosed is the regression test for zero limits
// failing open: before v0.5.0 MaxFiles 0 meant no limit, so an archive
// with more entries than DefaultMaxFiles (65,536) extracted completely.
// Every entry is skipped by OnEntry, so nothing is written, but entries
// still count. Zero and nil options must now stop at the default; a
// negative MaxFiles still means no limit.
func TestZeroMaxFilesFailsClosed(t *testing.T) {
	const n = 1<<16 + 1
	skip := func(string, fs.FileMode) bool { return false }
	r := manyEntries(n)
	defer r.Close() // ends the writer goroutine when Reader stops early
	if err := Reader(t.TempDir(), r, "bomb.tar", &Options{OnEntry: skip}); !errors.Is(err, ErrTooMany) {
		t.Fatalf("zero MaxFiles, %d entries: got %v, want ErrTooMany", n, err)
	}
	if err := Reader(t.TempDir(), manyEntries(n), "bomb.tar", &Options{OnEntry: skip, MaxFiles: -1}); err != nil {
		t.Fatalf("MaxFiles -1 (no limit): %v", err)
	}
}

// TestZeroLimitsUseDefaults checks that zero MaxBytes and MaxFiles, and a
// nil *Options, take the package defaults. The defaults are lowered here
// so the test writes little.
func TestZeroLimitsUseDefaults(t *testing.T) {
	oldB, oldF := defaultMaxBytes, defaultMaxFiles
	t.Cleanup(func() { defaultMaxBytes, defaultMaxFiles = oldB, oldF })

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, name := range []string{"a", "b", "c"} {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 600, Typeflag: tar.TypeReg})
		tw.Write(bytes.Repeat([]byte("x"), 600))
	}
	tw.Close()
	data := buf.Bytes()

	defaultMaxBytes, defaultMaxFiles = 1000, 100
	for _, opt := range []*Options{nil, {}, {MaxFiles: 10}} {
		if err := Reader(t.TempDir(), bytes.NewReader(data), "x.tar", opt); !errors.Is(err, ErrTooLarge) {
			t.Errorf("default MaxBytes, opt %+v: got %v, want ErrTooLarge", opt, err)
		}
	}
	if err := Reader(t.TempDir(), bytes.NewReader(data), "x.tar", &Options{MaxBytes: -1}); err != nil {
		t.Errorf("MaxBytes -1 (no limit): %v", err)
	}
	if err := Reader(t.TempDir(), bytes.NewReader(data), "x.tar", &Options{MaxBytes: 5000}); err != nil {
		t.Errorf("explicit MaxBytes 5000: %v", err)
	}

	defaultMaxBytes, defaultMaxFiles = 1<<20, 2
	for _, opt := range []*Options{nil, {}} {
		if err := Reader(t.TempDir(), bytes.NewReader(data), "x.tar", opt); !errors.Is(err, ErrTooMany) {
			t.Errorf("default MaxFiles, opt %+v: got %v, want ErrTooMany", opt, err)
		}
	}
}

// sevenZipFilesBomb is a 7z archive whose plain header declares n files
// it does not hold (the security audit's F1 shape, unpacked).
func sevenZipFilesBomb(n uint32) []byte {
	hdr := []byte{0x01, 0x05, 0xF0, byte(n), byte(n >> 8), byte(n >> 16), byte(n >> 24)} // Header, FilesInfo, count
	hdr = append(hdr, make([]byte, int(n)+8)...)
	sh := make([]byte, 32)
	copy(sh, []byte{'7', 'z', 0xBC, 0xAF, 0x27, 0x1C, 0, 4})
	binary.LittleEndian.PutUint64(sh[20:], uint64(len(hdr)))
	binary.LittleEndian.PutUint32(sh[28:], crc32.ChecksumIEEE(hdr))
	binary.LittleEndian.PutUint32(sh[8:], crc32.ChecksumIEEE(sh[12:32]))
	return append(sh, hdr...)
}

// TestSevenZipHeaderFileLimit checks that File hands MaxFiles to the 7z
// reader: a header declaring more entries fails with ErrTooMany before
// the reader allocates for them.
func TestSevenZipHeaderFileLimit(t *testing.T) {
	src := filepath.Join(t.TempDir(), "bomb.7z")
	if err := os.WriteFile(src, sevenZipFilesBomb(1000), 0o644); err != nil {
		t.Fatal(err)
	}
	err := File(t.TempDir(), src, &Options{MaxFiles: 999})
	if !errors.Is(err, ErrTooMany) || !errors.Is(err, sevenzip.ErrTooLarge) {
		t.Errorf("MaxFiles 999: err %v, want ErrTooMany wrapping sevenzip.ErrTooLarge", err)
	}
	// Within the limit the header is read; this one has no names or
	// streams for its files, so it is malformed rather than too large.
	err = File(t.TempDir(), src, &Options{MaxFiles: 1000})
	if errors.Is(err, ErrTooMany) {
		t.Errorf("MaxFiles 1000: err %v", err)
	}
}

// TestSevenZipHeaderBudget is the security audit's extract shape: a 7z
// header of folders with 32 coders each, within MaxFiles per kind but
// over the memory MaxFiles allows in total. It fails with ErrTooMany.
func TestSevenZipHeaderBudget(t *testing.T) {
	const folders, coders = 1024, 32
	hdr := []byte{0x01, 0x04, 0x06, 0x00, 0xF0, 0, 4, 0, 0, 0x09} // Header, MainStreamsInfo, PackInfo, 1,024 streams, Size
	hdr = append(hdr, make([]byte, folders)...)
	hdr = append(hdr, 0x00, 0x07, 0x0B, 0xF0, 0, 4, 0, 0, 0x00) // End, UnpackInfo, Folder, 1,024 folders, not external
	one := []byte{coders}
	one = append(one, make([]byte, coders)...)
	for b := 0; b < coders-1; b++ {
		one = append(one, byte(b+1), byte(b))
	}
	for range folders {
		hdr = append(hdr, one...)
	}
	hdr = append(hdr, 0x0C)
	hdr = append(hdr, make([]byte, folders*coders)...)
	hdr = append(hdr, 0x00, 0x00, 0x00)
	sh := make([]byte, 32)
	copy(sh, []byte{'7', 'z', 0xBC, 0xAF, 0x27, 0x1C, 0, 4})
	binary.LittleEndian.PutUint64(sh[20:], uint64(len(hdr)))
	binary.LittleEndian.PutUint32(sh[28:], crc32.ChecksumIEEE(hdr))
	binary.LittleEndian.PutUint32(sh[8:], crc32.ChecksumIEEE(sh[12:32]))
	src := filepath.Join(t.TempDir(), "coders.7z")
	if err := os.WriteFile(src, append(sh, hdr...), 0o644); err != nil {
		t.Fatal(err)
	}
	err := File(t.TempDir(), src, &Options{MaxFiles: folders})
	if !errors.Is(err, ErrTooMany) || !errors.Is(err, sevenzip.ErrTooManyEntries) {
		t.Errorf("err %v, want ErrTooMany wrapping sevenzip.ErrTooManyEntries", err)
	}
}
