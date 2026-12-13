package xz

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"runtime"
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

// Many empty streams before a stream of many blocks used to cost one copy
// of every block found so far per stream (the list was prepended to), so
// opening was quadratic in a hostile file. The bytes allocated while
// opening now grow with the file, not with streams times blocks.
func TestSeekableManyStreamsLinear(t *testing.T) {
	empty, err := Encode(nil, &WriterOptions{Level: 0})
	if err != nil {
		t.Fatal(err)
	}
	blocks, data := repeatBlockStream(t, []byte("0123456789"), 2000)
	const streams = 20000
	file := append(bytes.Repeat(empty, streams), blocks...)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	r, err := NewSeekableReader(bytes.NewReader(file), int64(len(file)))
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if r.Segments() != 2000 {
		t.Fatalf("%d segments, want 2000", r.Segments())
	}
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read %d bytes, %v; want the %d input bytes", len(got), err, len(data))
	}
	// Prepending allocated about streams*blocks*72 bytes (2.9 GB here).
	if n := after.TotalAlloc - before.TotalAlloc; n > 64<<20 {
		t.Errorf("opening allocated %d bytes, want at most 64 MiB", n)
	}
}

// Empty streams count against MaxBlocks too, so 32-byte streams cannot
// make opening a file arbitrarily slow.
func TestSeekableMaxStreams(t *testing.T) {
	empty, err := Encode(nil, &WriterOptions{Level: 0})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		streams, max int
		ok           bool
	}{
		{3, 3, true},
		{4, 3, false},
		{4, -1, true},
	} {
		file := bytes.Repeat(empty, tc.streams)
		_, err := NewSeekableReaderOptions(bytes.NewReader(file), int64(len(file)), &SeekableOptions{MaxBlocks: tc.max})
		if tc.ok && err != nil {
			t.Errorf("%d streams, MaxBlocks %d: %v", tc.streams, tc.max, err)
		}
		if !tc.ok && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%d streams, MaxBlocks %d: got %v, want ErrTooLarge", tc.streams, tc.max, err)
		}
	}
}

// repeatBlockStream returns one xz stream of n blocks that each hold unit,
// and the n units it decodes to. It is built from one encoded block, as
// encoding thousands of blocks one by one is slow.
func repeatBlockStream(t *testing.T, unit []byte, n int) (file, data []byte) {
	one, err := Encode(unit, &WriterOptions{Level: 0})
	if err != nil {
		t.Fatal(err)
	}
	f := one[len(one)-12:]
	indexSize := (int(binary.LittleEndian.Uint32(f[4:])) + 1) * 4
	indexStart := len(one) - 12 - indexSize
	recs, err := parseIndex(one[indexStart:len(one)-12], 1)
	if err != nil || len(recs) != 1 {
		t.Fatalf("index of the one-block stream: %v", err)
	}
	file = append(file, one[:12]...) // stream header
	block := one[12:indexStart]
	idx := appendVLI([]byte{0}, uint64(n))
	for range n {
		file = append(file, block...)
		data = append(data, unit...)
		idx = appendVLI(idx, uint64(recs[0].unpadded))
		idx = appendVLI(idx, uint64(recs[0].uncompressed))
	}
	for len(idx)%4 != 0 {
		idx = append(idx, 0)
	}
	idx = binary.LittleEndian.AppendUint32(idx, crc32.ChecksumIEEE(idx))
	foot := make([]byte, 4, 12)
	foot = binary.LittleEndian.AppendUint32(foot, uint32(len(idx)/4-1))
	foot = append(foot, f[8], f[9])
	binary.LittleEndian.PutUint32(foot, crc32.ChecksumIEEE(foot[4:10]))
	foot = append(foot, footerMagic...)
	file = append(append(file, idx...), foot...)
	return file, data
}
