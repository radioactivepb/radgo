package sevenzip

import (
	"bytes"
	"runtime"
	"testing"
)

// bcj2TreeHeader builds a packed (EncodedHeader) header whose one folder
// chains k BCJ2 coders; all four inputs of coder i are bound to the
// output of coder i+1, the last BCJ2 reads a Copy coder fed by the one
// pack stream. Building readers for it naively creates 4^k BCJ2 readers.
func bcj2TreeHeader(k int) []byte {
	var f []byte
	nc := k + 2 // k BCJ2, one Copy, one dummy to make numOut = 4k+1
	f = append(f, byte(nc))
	for i := 0; i < k; i++ {
		f = append(f, 0x14, 0x03, 0x03, 0x01, 0x1B, 4, 1)
	}
	f = append(f, 0x01, 0x00)               // Copy: 1 in, 1 out
	f = append(f, 0x11, 0x00, 0, byte(3*k)) // dummy: 0 in, 3k outs
	// binds: in 4i+j -> out i+1
	for i := 0; i < k; i++ {
		for j := 0; j < 4; j++ {
			f = append(f, byte(4*i+j), byte(i+1))
		}
	}
	h := []byte{0x17, 0x06, 0x00, 0x01, 0x09, 0x01, 0x00, 0x07, 0x0B, 0x01, 0x00}
	h = append(h, f...)
	h = append(h, 0x0C)
	for i := 0; i < 4*k+1; i++ {
		h = append(h, 1)
	}
	h = append(h, 0x00, 0x00)
	return h
}

// A folder whose bind pairs reuse an out stream is rejected while the
// header is parsed, before any reader tree is built (#257).
func TestBindPairsReuseOutStream(t *testing.T) {
	data := wrapHeader([]byte{0}, bcj2TreeHeader(6)) // 4^6 BCJ2 readers, ~100 MiB, before the fix
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	_, err := NewReader(bytes.NewReader(data), int64(len(data)), "")
	runtime.ReadMemStats(&m1)
	if err == nil {
		t.Fatal("no error")
	}
	if alloc := m1.TotalAlloc - m0.TotalAlloc; alloc > 8<<20 {
		t.Errorf("a %d-byte archive allocated %d MiB", len(data), alloc>>20)
	}
}

// wellFormed: each in stream bound or packed exactly once, each out stream
// bound at most once.
func TestFolderWellFormed(t *testing.T) {
	for _, c := range []struct {
		name   string
		f      folder
		wantOK bool
	}{
		{"bcj2", folder{numIn: 7, numOut: 4, binds: []bindPair{{4, 1}, {5, 2}, {6, 3}}, packed: []int{0, 1, 2, 3}}, true},
		{"out twice", folder{numIn: 3, numOut: 3, binds: []bindPair{{0, 1}, {1, 1}}, packed: []int{2}}, false},
		{"in twice", folder{numIn: 2, numOut: 3, binds: []bindPair{{0, 1}, {0, 2}}, packed: []int{1}}, false},
		{"bound and packed", folder{numIn: 2, numOut: 2, binds: []bindPair{{0, 1}}, packed: []int{0}}, false},
	} {
		if got := c.f.wellFormed(); got != c.wantOK {
			t.Errorf("%s: wellFormed = %v, want %v", c.name, got, c.wantOK)
		}
	}
}
