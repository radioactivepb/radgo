package xz

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"testing"

	"git.radon.win/radon/radlib-go/v2/compress/lzma"
)

// issue432File is an xz file of data whose one block declares the LZMA2
// dictionary property prop.
func issue432File(t *testing.T, data []byte, prop byte) []byte {
	t.Helper()
	b, err := Encode(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Stream header (12), then the block header: size, flags, filter
	// 0x21, properties size 1, the dictionary byte, padding, CRC32.
	h := b[12:]
	size := (int(h[0]) + 1) * 4
	if h[1] != 0 || h[2] != filterLZMA2 || h[3] != 1 {
		t.Fatalf("unexpected block header % x", h[:size])
	}
	h[4] = prop
	binary.LittleEndian.PutUint32(h[size-4:], crc32.ChecksumIEEE(h[:size-4]))
	return b
}

// Issue #432: a block's LZMA2 dictionary byte was passed through, so the
// reader kept up to 2 GiB of window for a small file. A block that needs
// more than MaxDictSize (128 MiB by default) is refused at its header.
func TestIssue432DictLimit(t *testing.T) {
	data := bytes.Repeat([]byte("hello world "), 1000)
	propFor := func(size uint32) byte { return lzma.DictSize2Byte(size) }
	for _, tc := range []struct {
		prop  byte
		opt   *ReaderOptions
		limit bool
	}{
		{40, nil, true}, // 4 GiB
		{propFor(DefaultMaxDictSize), nil, false},
		{propFor(DefaultMaxDictSize) + 1, nil, true}, // 192 MiB
		{propFor(DefaultMaxDictSize) + 1, &ReaderOptions{MaxDictSize: 192 << 20}, false},
		{40, &ReaderOptions{MaxDictSize: -1}, false},
		{40, &ReaderOptions{MaxDictSize: 1 << 32}, false},
		{propFor(8 << 20), &ReaderOptions{MaxDictSize: 1 << 20}, true},
		{propFor(1 << 20), &ReaderOptions{MaxDictSize: 1 << 20}, false},
		{propFor(8 << 20), &ReaderOptions{MaxBlocks: 5}, false},
	} {
		file := issue432File(t, data, tc.prop)
		check := func(name string, out []byte, err error) {
			t.Helper()
			switch {
			case tc.limit && !errors.Is(err, ErrDictTooLarge):
				t.Errorf("%s, property %d, %+v: err %v, want ErrDictTooLarge", name, tc.prop, tc.opt, err)
			case !tc.limit && (err != nil || !bytes.Equal(out, data)):
				t.Errorf("%s, property %d, %+v: %d bytes, %v", name, tc.prop, tc.opt, len(out), err)
			}
		}
		zr, err := NewReaderOptions(bytes.NewReader(file), tc.opt)
		if err != nil {
			t.Fatal(err)
		}
		out, err := io.ReadAll(zr)
		check("reader", out, err)
		if tc.opt == nil {
			zr, err := NewReader(bytes.NewReader(file))
			if err != nil {
				t.Fatal(err)
			}
			out, err := io.ReadAll(zr)
			check("NewReader", out, err)
		}
		sr, err := NewSeekableReaderOptions(bytes.NewReader(file), int64(len(file)), tc.opt)
		if err != nil {
			t.Fatal(err)
		}
		out = make([]byte, len(data))
		_, err = sr.ReadAt(out, 0)
		check("seekable", out, err)
	}
}
