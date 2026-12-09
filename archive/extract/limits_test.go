package extract

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"testing"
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
