package lzma

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

// issue432Stream is a .lzma file of n zero bytes whose header declares
// the dictionary size dict; with known false, the size field says the
// size is unknown.
func issue432Stream(t *testing.T, n int, dict uint32, known bool) []byte {
	t.Helper()
	var enc bytes.Buffer
	zw, err := NewWriter(&enc, &WriterOptions{Level: 1})
	if err != nil {
		t.Fatal(err)
	}
	zero := make([]byte, 1<<20)
	for left := n; left > 0; left -= len(zero) {
		if _, err := zw.Write(zero[:min(left, len(zero))]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	b := enc.Bytes()
	binary.LittleEndian.PutUint32(b[1:], dict)
	if size := int64(binary.LittleEndian.Uint64(b[5:])); known {
		binary.LittleEndian.PutUint64(b[5:], uint64(n))
	} else if size != -1 {
		t.Fatalf("the writer stored a size (%d); the test needs an end marker", size)
	}
	return b
}

// Issue #432: the reader kept a window as large as the header said, up
// to 2 GiB, however fast the output was read: a 14 KB stream made it
// hold 128 MiB after 96 MiB of output. A stream that needs more than
// MaxDictSize (128 MiB by default) is now refused from its header.
func TestIssue432DictLimit(t *testing.T) {
	huge := issue432Stream(t, 1<<20, 0xFFFFFFFF, false)
	if _, err := NewReader(bytes.NewReader(huge)); !errors.Is(err, ErrDictTooLarge) {
		t.Fatalf("4 GiB dictionary, default limit: err %v, want ErrDictTooLarge", err)
	}
	for _, tc := range []struct {
		dict  uint32
		limit int64
		ok    bool
	}{
		{DefaultMaxDictSize, 0, true}, // the limit is inclusive
		{DefaultMaxDictSize + 1, 0, false},
		{0xFFFFFFFF, -1, true},
		{0xFFFFFFFF, 1 << 32, true},
		{1 << 30, 1 << 30, true},
		{1<<30 + 1, 1 << 30, false},
		{8 << 20, 1 << 20, false},
		{1 << 20, 1 << 20, true},
		{0, 4096, true},
	} {
		data := issue432Stream(t, 1<<20, tc.dict, false)
		zr, err := NewReaderOptions(bytes.NewReader(data), &ReaderOptions{MaxDictSize: tc.limit})
		if !tc.ok {
			if !errors.Is(err, ErrDictTooLarge) {
				t.Errorf("dict %d, limit %d: err %v, want ErrDictTooLarge", tc.dict, tc.limit, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("dict %d, limit %d: %v", tc.dict, tc.limit, err)
			continue
		}
		if n, err := io.Copy(io.Discard, zr); n != 1<<20 || err != nil {
			t.Errorf("dict %d, limit %d: read %d, %v", tc.dict, tc.limit, n, err)
		}
		// The window grows with the output, not to the declared size.
		if len(zr.w.buf) > 2<<20 {
			t.Errorf("dict %d: window buffer of %d bytes for 1 MiB of output", tc.dict, len(zr.w.buf))
		}
	}
}

// A stream of known size needs no more dictionary than that size, so a
// header that claims 4 GiB in front of little data still opens, and the
// window stays as small as the data.
func TestIssue432KnownSizeBoundsDict(t *testing.T) {
	data := issue432Stream(t, 3<<20, 0xFFFFFFFF, true)
	zr, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil || len(out) != 3<<20 || bytes.Count(out, []byte{0}) != len(out) {
		t.Fatalf("read %d bytes, %v", len(out), err)
	}
	if len(zr.w.buf) > 3<<20 {
		t.Errorf("window buffer of %d bytes for 3 MiB of output", len(zr.w.buf))
	}
	// A known size over the limit is refused like a declared dictionary.
	binary.LittleEndian.PutUint64(data[5:], DefaultMaxDictSize+1)
	if _, err := NewReader(bytes.NewReader(data)); !errors.Is(err, ErrDictTooLarge) {
		t.Errorf("size over the limit: err %v, want ErrDictTooLarge", err)
	}
	binary.LittleEndian.PutUint64(data[5:], DefaultMaxDictSize)
	if _, err := NewReader(bytes.NewReader(data)); err != nil {
		t.Errorf("size at the limit: %v", err)
	}
}

// The report's stream: 96 MiB of output behind a header that claims
// 4 GiB. With the size unknown it is refused; with a limit of 1 MiB and
// a true 1 MiB dictionary the reader's buffer stays at 1 MiB.
func TestIssue432WindowStaysWithinLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("decodes 96 MiB")
	}
	const total = 96 << 20
	data := issue432Stream(t, total, 1<<20, false)
	zr, err := NewReaderOptions(bytes.NewReader(data), &ReaderOptions{MaxDictSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, zr)
	if n != total || err != nil {
		t.Fatalf("read %d, %v", n, err)
	}
	if len(zr.w.buf) > 1<<20 {
		t.Fatalf("a %d-byte stream made the reader hold %d bytes with MaxDictSize 1 MiB", len(data), len(zr.w.buf))
	}
}

// NewReader2 has no error result: an oversized dictionary fails at Read.
func TestIssue432Reader2(t *testing.T) {
	var enc bytes.Buffer
	zw, err := NewWriter2(&enc, &WriterOptions{Level: 1})
	if err != nil {
		t.Fatal(err)
	}
	zw.Write([]byte("hello hello hello hello"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	big, _ := DictSize2(40)
	zr := NewReader2(bytes.NewReader(enc.Bytes()), big)
	if n, err := zr.Read(make([]byte, 16)); n != 0 || !errors.Is(err, ErrDictTooLarge) {
		t.Errorf("NewReader2, 4 GiB dictionary: Read = %d, %v", n, err)
	}
	if _, err := zr.WriteTo(io.Discard); !errors.Is(err, ErrDictTooLarge) {
		t.Errorf("WriteTo: %v", err)
	}
	if err := zr.Close(); !errors.Is(err, ErrDictTooLarge) {
		t.Errorf("Close: %v", err)
	}
	if _, err := NewReader2Options(bytes.NewReader(enc.Bytes()), big, nil); !errors.Is(err, ErrDictTooLarge) {
		t.Errorf("NewReader2Options: %v", err)
	}
	for _, opt := range []*ReaderOptions{{MaxDictSize: -1}, {MaxDictSize: 1 << 32}} {
		zr, err := NewReader2Options(bytes.NewReader(enc.Bytes()), big, opt)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := io.ReadAll(zr); string(out) != "hello hello hello hello" || err != nil {
			t.Errorf("limit %d: %q, %v", opt.MaxDictSize, out, err)
		}
	}
	// Every preset of the writers here stays inside the default.
	for level := 1; level <= 9; level++ {
		p, _, err := (&WriterOptions{Level: level}).resolve(true)
		if err != nil || p.DictSize > DefaultMaxDictSize {
			t.Errorf("level %d: dictionary %d, %v", level, p.DictSize, err)
		}
	}
}
