package sevenzip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// ppmdArchive returns a 7z archive holding one PPMd-compressed file, its
// header stored uncompressed, with the coder's model memory set to mem.
func ppmdArchive(t *testing.T, mem uint32) ([]byte, []byte) {
	t.Helper()
	data := bytes.Repeat([]byte("PPMd memory limit test. "), 200)
	path := filepath.Join(t.TempDir(), "a.7z")
	writeTestArchive(t, path, &WriterOptions{Method: PPMd, Order: 6, DictSize: 1 << 20, NoHeaderCompression: true},
		[]testEntry{{name: "a.txt", data: data, mode: 0o644}})
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	coder := []byte{0x03, 0x04, 0x01, 0x05, 6, 0x00, 0x00, 0x10, 0x00} // PPMd, order 6, 1 MiB
	off := int(binary.LittleEndian.Uint64(b[12:])) + 32
	i := bytes.Index(b[off:], coder)
	if i < 0 || bytes.Count(b[off:], coder) != 1 {
		t.Fatal("PPMd coder properties not found in the header")
	}
	binary.LittleEndian.PutUint32(b[off+i+5:], mem)
	binary.LittleEndian.PutUint32(b[28:], crc32.ChecksumIEEE(b[off:]))
	binary.LittleEndian.PutUint32(b[8:], crc32.ChecksumIEEE(b[12:32]))
	return b, data
}

func openFirst(b []byte, opt *ReaderOptions) ([]byte, error) {
	r, err := NewReaderOptions(bytes.NewReader(b), int64(len(b)), opt)
	if err != nil {
		return nil, err
	}
	rc, err := r.File[0].Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// TestPPMdMemoryLimit is issue #69: a few-KB archive asking for a PPMd
// model of almost 4 GiB is refused with ErrTooLarge before the model is
// allocated.
func TestPPMdMemoryLimit(t *testing.T) {
	for _, mem := range []uint32{DefaultMaxPPMdMemory + 1, 1 << 30, 0xFFFFFFFF - 36} {
		b, _ := ppmdArchive(t, mem)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := openFirst(b, nil)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("mem %d: err = %v, want ErrTooLarge", mem, err)
		}
		if d := after.TotalAlloc - before.TotalAlloc; d > 16<<20 {
			t.Errorf("mem %d: allocated %d bytes", mem, d)
		}
	}
}

func TestPPMdMemoryOption(t *testing.T) {
	b, data := ppmdArchive(t, 1<<20)
	for _, tc := range []struct {
		max  int64
		fail bool
	}{
		{0, false}, {-1, false}, {1 << 20, false}, {1<<20 - 1, true}, {64 << 10, true},
	} {
		got, err := openFirst(b, &ReaderOptions{MaxPPMdMemory: tc.max})
		if tc.fail {
			if !errors.Is(err, ErrTooLarge) {
				t.Errorf("MaxPPMdMemory %d: err = %v, want ErrTooLarge", tc.max, err)
			}
			continue
		}
		if err != nil || !bytes.Equal(got, data) {
			t.Errorf("MaxPPMdMemory %d: %d bytes, %v", tc.max, len(got), err)
		}
	}
}
