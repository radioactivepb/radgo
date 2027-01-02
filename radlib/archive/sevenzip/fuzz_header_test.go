package sevenzip

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// FuzzHeader fuzzes the header parser and the readers it sets up. The
// input is the plain (unpacked, unencrypted) header and the pack area
// before it; the test wraps them in a start header with correct CRCs, so
// mutations reach the parser instead of failing the checksum as most of
// FuzzReader's do. Seeds are the decoded headers of testdata/*.7z.
//
// Run it with a short minimize time, or the default 60 s minimization of
// each new input stalls the run:
//
//	go test -run '^$' -fuzz '^FuzzHeader$' -fuzzminimizetime 5s ./archive/sevenzip
func FuzzHeader(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.7z")
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		pack, hdr, err := decodedHeader(data)
		if err != nil {
			f.Fatalf("%s: %v", name, err)
		}
		f.Add(pack, hdr)
	}
	opt := &ReaderOptions{MaxFiles: 1 << 10, MaxHeaderSize: 1 << 20}
	f.Fuzz(func(t *testing.T, pack, hdr []byte) {
		if len(pack) > 1<<20 || len(hdr) > 1<<20 {
			return
		}
		data := wrapHeader(pack, hdr)
		r, err := NewReaderOptions(bytes.NewReader(data), int64(len(data)), opt)
		if err != nil {
			return
		}
		for _, e := range r.File {
			if rc, err := e.Open(); err == nil {
				io.Copy(io.Discard, io.LimitReader(rc, 1<<16))
			}
		}
	})
}

// wrapHeader returns an archive whose pack area is pack and whose plain
// header, right after it, is hdr, with valid start-header CRCs.
func wrapHeader(pack, hdr []byte) []byte {
	sh := make([]byte, 32, 32+len(pack)+len(hdr))
	copy(sh, signature)
	sh[7] = 4
	binary.LittleEndian.PutUint64(sh[12:], uint64(len(pack)))
	binary.LittleEndian.PutUint64(sh[20:], uint64(len(hdr)))
	binary.LittleEndian.PutUint32(sh[28:], crc32.ChecksumIEEE(hdr))
	binary.LittleEndian.PutUint32(sh[8:], crc32.ChecksumIEEE(sh[12:32]))
	return append(append(sh, pack...), hdr...)
}

// decodedHeader returns a test archive's pack area and its header,
// unpacked if it is packed (only the last, plain header is returned).
func decodedHeader(data []byte) (pack, hdr []byte, err error) {
	if len(data) < 32 {
		return nil, nil, ErrFormat
	}
	off := binary.LittleEndian.Uint64(data[12:])
	n := binary.LittleEndian.Uint64(data[20:])
	if 32+off+n > uint64(len(data)) {
		return nil, nil, ErrFormat
	}
	pack, hdr = data[32:32+off], data[32+off:32+off+n]
	ra := bytes.NewReader(data)
	r := &Reader{ra: ra, password: "Secret1", dataPos: 32, cacheFolder: -1}
	lim := &limits{max: 1 << 20, budget: 1 << 30, total: 1 << 30, header: 1 << 30}
	for hdr[0] == idEncodedHeader {
		p := &buf{b: hdr[1:], lim: lim}
		s := p.streamsInfo()
		if p.err != nil {
			return nil, nil, p.err
		}
		if err := r.setStreams(s, int64(len(data))); err != nil {
			return nil, nil, err
		}
		rd, err := r.folderReader(0)
		if err != nil {
			return nil, nil, err
		}
		hdr = make([]byte, s.folders[0].unpackSize())
		if _, err := io.ReadFull(rd, hdr); err != nil {
			return nil, nil, err
		}
		r.cacheFolder = -1
	}
	return pack, hdr, nil
}

// TestWrapHeader checks that FuzzHeader's seeds are real archives: each
// test archive, rewrapped with its decoded header, lists the same files.
func TestWrapHeader(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.7z")
	for _, name := range files {
		data, _ := os.ReadFile(name)
		pack, hdr, err := decodedHeader(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		a, err := NewReader(bytes.NewReader(data), int64(len(data)), "Secret1")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		w := wrapHeader(pack, hdr)
		b, err := NewReader(bytes.NewReader(w), int64(len(w)), "Secret1")
		if err != nil {
			t.Fatalf("%s rewrapped: %v", name, err)
		}
		if len(a.File) != len(b.File) || len(a.File) == 0 {
			t.Fatalf("%s: %d files, rewrapped %d", name, len(a.File), len(b.File))
		}
		for i := range a.File {
			if a.File[i].Name != b.File[i].Name || a.File[i].Size != b.File[i].Size {
				t.Errorf("%s: file %d %q/%d, rewrapped %q/%d", name, i, a.File[i].Name, a.File[i].Size, b.File[i].Name, b.File[i].Size)
			}
		}
	}
}

// A header that puts the sizes of the files before the folders that hold
// them made the reader index an empty list (found by FuzzHeader).
func TestSubStreamsBeforeFolders(t *testing.T) {
	hdr := []byte{
		idHeader, idMainStreamsInfo,
		idPackInfo, 0, 1, idSize, 0, idEnd,
		idSubStreamsInfo, idEnd,
		idUnpackInfo, idFolder, 1, 0, 1, 1, 0, idCodersUnpackSize, 0, idEnd,
		idEnd,
		idFilesInfo, 1, idEnd,
		idEnd,
	}
	data := wrapHeader(nil, hdr)
	if _, err := NewReader(bytes.NewReader(data), int64(len(data)), ""); err != ErrFormat {
		t.Fatalf("NewReader = %v, want ErrFormat", err)
	}
}
