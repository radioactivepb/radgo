package sevenzip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/radlib/compress/lzma"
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
	return packHeader(t, hdr)
}

// packHeader returns a 7z archive whose header is hdr, LZMA-packed.
// It packs at level 1: the bombs are megabytes of zeros, and at the
// default level packing them took most of this package's time under
// -race (#143). The reader decodes any level the same way.
func packHeader(t *testing.T, hdr []byte) []byte {
	t.Helper()
	var packed bytes.Buffer
	w, err := lzma.NewRawWriter(&packed, &lzma.WriterOptions{Level: 1}, true)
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

// foldersHeader is a header (from the security audit's probes) whose
// main streams have the given number of folders, each a chain of coders
// one-byte coders with no method, bound one to the next.
func foldersHeader(folders, coders int) []byte {
	h := []byte{idHeader, idMainStreamsInfo, idPackInfo, 0x00}
	h = append(h, num32(uint32(folders))...)
	h = append(h, idSize)
	h = append(h, make([]byte, folders)...) // every pack size 0
	h = append(h, idEnd, idUnpackInfo, idFolder)
	h = append(h, num32(uint32(folders))...)
	h = append(h, 0x00)
	one := []byte{byte(coders)}
	for range coders {
		one = append(one, 0x00) // no id, one in and one out, no props
	}
	for b := 0; b < coders-1; b++ {
		one = append(one, byte(b+1), byte(b)) // in b+1 takes out b
	}
	for range folders {
		h = append(h, one...)
	}
	h = append(h, idCodersUnpackSize)
	h = append(h, make([]byte, folders*coders)...)
	return append(h, idEnd, idEnd, idEnd)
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

// TestHeaderBudget checks the shared budget across entry kinds (the
// audit's second round): folders of many coders stay within the per-kind
// count but not within the memory MaxFiles allows, and used to keep
// 1.9 GiB live from a 9.6 KB file at the defaults.
func TestHeaderBudget(t *testing.T) {
	data := packHeader(t, foldersHeader(4096, 32)) // 4,096 folders of 32 coders
	_, err := NewReaderOptions(bytes.NewReader(data), int64(len(data)), &ReaderOptions{MaxFiles: 4096})
	if !errors.Is(err, ErrTooManyEntries) || !errors.Is(err, ErrTooLarge) {
		t.Errorf("32-coder folders: err %v, want ErrTooManyEntries", err)
	}
	// The same folders with one coder each fit.
	data = packHeader(t, foldersHeader(4096, 1))
	if _, err := NewReaderOptions(bytes.NewReader(data), int64(len(data)), &ReaderOptions{MaxFiles: 4096}); errors.Is(err, ErrTooLarge) {
		t.Errorf("1-coder folders: err %v", err)
	}
	// More than 32 coders in a folder is malformed.
	data = packHeader(t, foldersHeader(1, 33))
	if _, err := NewReader(bytes.NewReader(data), int64(len(data)), ""); !errors.Is(err, ErrFormat) {
		t.Errorf("33 coders: err %v, want ErrFormat", err)
	}
}

// TestHeaderBudgetExtractShape is the audit's extract.File shape: MaxFiles
// 65,536 and a 16 MiB header of 32-coder folders. It used to keep 488 MiB
// live; now it fails within the budget.
func TestHeaderBudgetExtractShape(t *testing.T) {
	data := packHeader(t, foldersHeader(1<<16, 32))
	var err error
	n := allocated(func() {
		_, err = NewReaderOptions(bytes.NewReader(data), int64(len(data)), &ReaderOptions{MaxFiles: 1 << 16})
	})
	t.Logf("%d byte file, %d MiB allocated, %v", len(data), n>>20, err)
	if !errors.Is(err, ErrTooManyEntries) {
		t.Errorf("err %v, want ErrTooManyEntries", err)
	}
	if n > 128<<20 { // 64 MiB budget plus the 16 MiB header and decoder
		t.Errorf("allocated %d MiB", n>>20)
	}
}

// TestRepeatedSections checks that each header section may appear once:
// the audit's 12 AdditionalStreams sections allocated 3.7 GiB in turn.
func TestRepeatedSections(t *testing.T) {
	one := foldersHeader(16, 1)
	body := one[2 : len(one)-1] // the streams info, with its End
	for _, id := range []byte{idAdditionalStreams, idMainStreamsInfo} {
		h := []byte{idHeader, id}
		h = append(h, body...)
		h = append(h, id)
		h = append(h, body...)
		h = append(h, idEnd)
		data := packHeader(t, h)
		if _, err := NewReader(bytes.NewReader(data), int64(len(data)), ""); !errors.Is(err, ErrFormat) {
			t.Errorf("section %#x twice: err %v, want ErrFormat", id, err)
		}
	}
	// A FilesInfo property given twice is malformed too.
	prop := []byte{idHeader, idFilesInfo, 0x08, idEmptyStream, 0x01, 0xFF, idEmptyStream, 0x01, 0xFF, idEnd, idEnd}
	data := packHeader(t, prop)
	if _, err := NewReader(bytes.NewReader(data), int64(len(data)), ""); !errors.Is(err, ErrFormat) {
		t.Errorf("EmptyStream twice: err %v, want ErrFormat", err)
	}
	files := []byte{idHeader, idFilesInfo, 0x00, idEnd, idFilesInfo, 0x00, idEnd, idEnd}
	data = packHeader(t, files)
	if _, err := NewReader(bytes.NewReader(data), int64(len(data)), ""); !errors.Is(err, ErrFormat) {
		t.Errorf("FilesInfo twice: err %v, want ErrFormat", err)
	}
}

// filesSection is a FilesInfo section for n empty files, each named with
// nameLen UTF-16 units of U+4E00 (3 bytes each in UTF-8), from the
// security audit's second-round probes.
func filesSection(n uint32, nameLen int) []byte {
	b := []byte{idFilesInfo}
	b = append(b, num32(n)...)
	b = append(b, idEmptyStream)
	b = append(b, num32((n+7)/8)...)
	for range (n + 7) / 8 {
		b = append(b, 0xFF)
	}
	if nameLen > 0 {
		per := (nameLen + 1) * 2
		b = append(b, idName)
		b = append(b, num32(uint32(int(n)*per+1))...)
		b = append(b, 0x00)
		one := make([]byte, 0, per)
		for range nameLen {
			one = append(one, 0x00, 0x4E)
		}
		one = append(one, 0, 0)
		for range n {
			b = append(b, one...)
		}
	}
	return append(b, idEnd)
}

// multiIOHeader is a header of folders whose coders each have 32 in and
// 32 out streams, bound in a chain.
func multiIOHeader(folders, coders int) []byte {
	enc := func(x int) []byte {
		if x < 0x80 {
			return []byte{byte(x)}
		}
		return []byte{0x80 | byte(x>>8), byte(x)}
	}
	one := []byte{byte(coders)}
	for range coders {
		one = append(one, 0x10, 32, 32)
	}
	for b := 0; b < coders*32-1; b++ {
		one = append(one, enc(b+1)...)
		one = append(one, enc(b)...)
	}
	h := []byte{idHeader, idMainStreamsInfo, idPackInfo, 0x00}
	h = append(h, num32(uint32(folders))...)
	h = append(h, idSize)
	h = append(h, make([]byte, folders)...)
	h = append(h, idEnd, idUnpackInfo, idFolder)
	h = append(h, num32(uint32(folders))...)
	h = append(h, 0x00)
	for range folders {
		h = append(h, one...)
	}
	h = append(h, idCodersUnpackSize)
	h = append(h, make([]byte, folders*coders*32)...)
	return append(h, idEnd, idEnd, idEnd)
}

// liveAfter returns the heap NewReaderOptions leaves live with its result
// held, and the error.
func liveAfter(data []byte, opt *ReaderOptions) (uint64, error) {
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	r, err := NewReaderOptions(bytes.NewReader(data), int64(len(data)), opt)
	runtime.GC()
	runtime.ReadMemStats(&m1)
	runtime.KeepAlive(r)
	if m1.HeapAlloc < m0.HeapAlloc {
		return 0, err
	}
	return m1.HeapAlloc - m0.HeapAlloc, err
}

// TestHeaderBudgetLiveHeap checks the documented bound, MaxFiles x 1 KiB
// of live header structures, on the worst shapes the audit found, scaled
// down to MaxFiles 16,384 (a 16 MiB budget): folders of 8 coders with
// files (accepted at the defaults with about 300 MiB live), long names,
// and coders with 32 in and 32 out streams.
func TestHeaderBudgetLiveHeap(t *testing.T) {
	const maxFiles = 1 << 14
	opt := &ReaderOptions{MaxFiles: maxFiles}
	bound := uint64(headerBudget(maxFiles)) + 4<<20 // plus slack for the runtime
	mixed := func(folders, coders int, files uint32, nameLen int) []byte {
		h := foldersHeader(folders, coders)
		h = h[:len(h)-1] // drop the header's End
		h = append(h, filesSection(files, nameLen)...)
		return append(h, idEnd)
	}
	for _, c := range []struct {
		name string
		hdr  []byte
	}{
		{"folders of 8 coders", foldersHeader(maxFiles, 8)},
		{"folders of 4 coders and files", mixed(maxFiles, 4, maxFiles, 0)},
		{"long names", mixed(1, 1, maxFiles, 440)},
		{"names and folders", mixed(maxFiles, 2, maxFiles, 100)},
		{"32x32-stream coders", multiIOHeader(64, 32)},
	} {
		data := packHeader(t, c.hdr)
		live, err := liveAfter(data, opt)
		t.Logf("%s: %d byte file, %d KiB header, %d KiB live, %v", c.name, len(data), len(c.hdr)>>10, live>>10, err)
		if err != nil && !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrFormat) {
			t.Errorf("%s: err %v", c.name, err)
		}
		if live > bound {
			t.Errorf("%s: %d KiB live, more than the %d KiB bound", c.name, live>>10, bound>>10)
		}
	}
}
