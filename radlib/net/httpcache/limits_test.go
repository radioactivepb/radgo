package httpcache

import (
	"bytes"
	"math"
	"net/http"
	"testing"
)

// TestNegativeLimitsMeanNoLimit is issue #108 (DECISIONS.md, 2026-12-09):
// zero MaxBytes and MaxEntryBytes mean the defaults, and a negative value
// means no limit.
func TestNegativeLimitsMeanNoLimit(t *testing.T) {
	// The default MemoryStore (64 MiB) refuses an entry over 8 MiB.
	body := bytes.Repeat([]byte("x"), 9<<20)
	m := &Meta{URL: "https://example.com/", Header: http.Header{}}
	for _, tc := range []struct {
		max int64
		ok  bool
	}{{0, false}, {-1, true}} {
		s := &MemoryStore{MaxBytes: tc.max}
		if err := s.Put("k", m, body); (err == nil) != tc.ok {
			t.Errorf("MemoryStore.MaxBytes %d: Put of 9 MiB: %v", tc.max, err)
		}
	}

	d := &DiskStore{Dir: t.TempDir(), MaxBytes: -1}
	if err := d.Put("k", m, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if d.MaxBytes != math.MaxInt64 {
		t.Errorf("DiskStore.MaxBytes -1 became %d, want no limit", d.MaxBytes)
	}
	d = &DiskStore{Dir: t.TempDir()}
	if err := d.Put("k", m, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if d.MaxBytes != 256<<20 {
		t.Errorf("DiskStore.MaxBytes 0 became %d, want 256 MiB", d.MaxBytes)
	}

	for _, tc := range []struct{ in, want int64 }{{0, 8 << 20}, {-1, math.MaxInt64}, {5, 5}} {
		tr := &Transport{MaxEntryBytes: tc.in}
		tr.init()
		if tr.MaxEntryBytes != tc.want {
			t.Errorf("Transport.MaxEntryBytes %d became %d, want %d", tc.in, tr.MaxEntryBytes, tc.want)
		}
	}
}
