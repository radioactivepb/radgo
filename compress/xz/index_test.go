package xz

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"testing"
)

// hugeIndexFile is a file of size bytes that holds only an xz stream
// footer at its end, claiming the largest index (2^34 bytes); every other
// read fails, as for a sparse or lying source.
type hugeIndexFile struct {
	size  int64
	reads int64 // bytes asked for outside the footer
}

func (h *hugeIndexFile) ReadAt(p []byte, off int64) (int, error) {
	if off == h.size-12 && len(p) == 12 {
		binary.LittleEndian.PutUint32(p[4:], 0xffffffff) // backward size
		p[8], p[9] = 0, byte(CheckCRC32)
		copy(p[10:], footerMagic)
		binary.LittleEndian.PutUint32(p[:4], crc32.ChecksumIEEE(p[4:10]))
		return 12, nil
	}
	h.reads += int64(len(p))
	return 0, io.ErrUnexpectedEOF
}

// A footer may claim an index of up to 2^34 bytes. That must not reach
// make: on 32-bit it panicked (issue #168), and on 64-bit it allocated
// the claimed size before reading a byte.
func TestSeekableHugeIndex(t *testing.T) {
	for _, size := range []int64{1<<34 + 24, 1<<34 + 1000, 1 << 40} {
		h := &hugeIndexFile{size: size}
		_, err := NewSeekableReader(h, size)
		if err == nil {
			t.Fatalf("size %d: no error", size)
		}
		if h.reads > 1<<20 {
			t.Errorf("size %d: asked for %d bytes of index", size, h.reads)
		}
	}
	// The index cannot be larger than the file holds.
	h := &hugeIndexFile{size: 1 << 20}
	if _, err := NewSeekableReader(h, h.size); err != ErrCorrupt || h.reads != 0 {
		t.Errorf("small file: %v after reading %d bytes, want ErrCorrupt before reading", err, h.reads)
	}
}

// An index is read into memory whole, so its block count is bounded
// (issue #174): a footer claiming an index too large for DefaultMaxBlocks
// is refused before any of it is read.
func TestSeekableIndexOverBlockLimit(t *testing.T) {
	h := &hugeIndexFile{size: 1 << 40}
	_, err := NewSeekableReader(h, h.size)
	if !errors.Is(err, ErrTooLarge) || h.reads != 0 {
		t.Fatalf("got %v after reading %d bytes, want ErrTooLarge before reading", err, h.reads)
	}
}

func TestSeekableMaxBlocks(t *testing.T) {
	data := bytes.Repeat([]byte("radlib seekable xz block limit "), 400) // 12,400 bytes
	one, err := Encode(data, &WriterOptions{Level: 0, BlockSize: 1000})
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewSeekableReader(bytes.NewReader(one), int64(len(one)))
	if err != nil {
		t.Fatal(err)
	}
	n := r.Segments()
	if n != 13 {
		t.Fatalf("%d blocks, want 13", n)
	}
	two := append(append([]byte{}, one...), one...) // two streams, 2n blocks
	for _, tc := range []struct {
		file []byte
		max  int
		ok   bool
	}{
		{one, n, true},
		{one, n - 1, false},
		{two, 2 * n, true},
		{two, 2*n - 1, false}, // the second index read goes over
		{two, n, false},
		{two, -1, true},
		{two, 0, true},
	} {
		_, err := NewSeekableReaderOptions(bytes.NewReader(tc.file), int64(len(tc.file)), &SeekableOptions{MaxBlocks: tc.max})
		if tc.ok && err != nil {
			t.Errorf("%d bytes, MaxBlocks %d: %v", len(tc.file), tc.max, err)
		}
		if !tc.ok && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%d bytes, MaxBlocks %d: got %v, want ErrTooLarge", len(tc.file), tc.max, err)
		}
	}
}
