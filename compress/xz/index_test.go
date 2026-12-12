package xz

import (
	"encoding/binary"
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
