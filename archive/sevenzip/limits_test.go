package sevenzip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"runtime"
	"testing"

	"git.radon.win/radon/radlib-go/compress/lzma"
)

func num32(v uint32) []byte {
	return []byte{0xF0, byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}
}

// packedFilesBomb is the security audit's F1 repro: a 7z archive whose
// LZMA-packed header declares n files and is padded with zeros, so a few
// kilobytes unpack to a header of about n bytes.
func packedFilesBomb(t *testing.T, n uint32) []byte {
	t.Helper()
	hdr := append([]byte{idHeader, idFilesInfo}, num32(n)...)
	hdr = append(hdr, make([]byte, int(n)+8)...)
	var packed bytes.Buffer
	w, err := lzma.NewRawWriter(&packed, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(hdr)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p := w.Props()
	props := []byte{byte((p.PB*5+p.LP)*9 + p.LC), 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(props[1:], p.DictSize)

	eh := []byte{idEncodedHeader, idPackInfo, 0x00, 0x01, idSize}
	eh = append(eh, num32(uint32(packed.Len()))...)
	eh = append(eh, idEnd)
	eh = append(eh, idUnpackInfo, idFolder, 0x01, 0x00, 0x01, 0x23, 0x03, 0x01, 0x01, 0x05) // one LZMA folder
	eh = append(eh, props...)
	eh = append(eh, idCodersUnpackSize)
	eh = append(eh, num32(uint32(len(hdr)))...)
	eh = append(eh, idCRC, 0x01)
	eh = binary.LittleEndian.AppendUint32(eh, crc32.ChecksumIEEE(hdr))
	eh = append(eh, idEnd, idEnd)

	sh := make([]byte, 32)
	copy(sh, []byte{'7', 'z', 0xBC, 0xAF, 0x27, 0x1C, 0, 4})
	binary.LittleEndian.PutUint64(sh[12:], uint64(packed.Len()))
	binary.LittleEndian.PutUint64(sh[20:], uint64(len(eh)))
	binary.LittleEndian.PutUint32(sh[28:], crc32.ChecksumIEEE(eh))
	binary.LittleEndian.PutUint32(sh[8:], crc32.ChecksumIEEE(sh[12:32]))
	return append(append(sh, packed.Bytes()...), eh...)
}

// plainFilesBomb is a 7z archive whose plain header declares n files.
func plainFilesBomb(n uint32) []byte {
	hdr := append([]byte{idHeader, idFilesInfo}, num32(n)...)
	hdr = append(hdr, make([]byte, int(n)+8)...)
	sh := make([]byte, 32)
	copy(sh, []byte{'7', 'z', 0xBC, 0xAF, 0x27, 0x1C, 0, 4})
	binary.LittleEndian.PutUint64(sh[20:], uint64(len(hdr)))
	binary.LittleEndian.PutUint32(sh[28:], crc32.ChecksumIEEE(hdr))
	binary.LittleEndian.PutUint32(sh[8:], crc32.ChecksumIEEE(sh[12:32]))
	return append(sh, hdr...)
}

// allocated returns the bytes f allocates.
func allocated(f func()) uint64 {
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	f()
	runtime.ReadMemStats(&m1)
	return m1.TotalAlloc - m0.TotalAlloc
}

// TestHeaderBombs checks that small archives declaring millions of
// entries fail with ErrTooLarge without allocating for them. Before the
// limits the packed case (2.5 KB) allocated 1.7 GiB in NewReader.
func TestHeaderBombs(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"packed 16Mi files", packedFilesBomb(t, 16<<20)},
		{"plain 4Mi files", plainFilesBomb(4 << 20)},
	} {
		var err error
		n := allocated(func() { _, err = NewReader(bytes.NewReader(c.data), int64(len(c.data)), "") })
		t.Logf("%s: %d byte file, %d MiB allocated, %v", c.name, len(c.data), n>>20, err)
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: err %v, want ErrTooLarge", c.name, err)
		}
		if n > 64<<20 {
			t.Errorf("%s: allocated %d MiB", c.name, n>>20)
		}
	}
}

func TestReaderOptionsLimits(t *testing.T) {
	small := packedFilesBomb(t, 1000) // a 1,000-file header of about 1 KB
	for _, c := range []struct {
		opt     *ReaderOptions
		tooMany bool
	}{
		{nil, false},
		{&ReaderOptions{MaxFiles: 1000}, false},
		{&ReaderOptions{MaxFiles: 999}, true},
		{&ReaderOptions{MaxFiles: -1}, false},
		{&ReaderOptions{MaxHeaderSize: 100}, true},
		{&ReaderOptions{MaxHeaderSize: -1}, false},
	} {
		_, err := NewReaderOptions(bytes.NewReader(small), int64(len(small)), c.opt)
		if got := errors.Is(err, ErrTooLarge); got != c.tooMany {
			t.Errorf("%+v: err %v, want ErrTooLarge %v", c.opt, err, c.tooMany)
		}
	}
	// Real archives within the limits still read.
	var buf seekBuffer
	w, err := NewWriter(&buf, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		fw, err := w.Create(&FileHeader{Name: fmt.Sprint("f", i)})
		if err != nil {
			t.Fatal(err)
		}
		fw.Write([]byte("x"))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		max     int
		tooMany bool
	}{{3, false}, {2, true}} {
		r, err := NewReaderOptions(bytes.NewReader(buf.b), int64(len(buf.b)), &ReaderOptions{MaxFiles: c.max})
		if errors.Is(err, ErrTooLarge) != c.tooMany || (!c.tooMany && (err != nil || len(r.File) != 3)) {
			t.Errorf("MaxFiles %d: err %v", c.max, err)
		}
	}
}
