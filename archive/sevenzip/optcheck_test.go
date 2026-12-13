package sevenzip

import (
	"runtime"
	"strconv"
	"testing"
)

// NewWriter checks the LZMA options without building a throwaway encoder,
// which at level 9 allocated about 9 times the dictionary (#197).
func TestNewWriterOptionCheckAllocates(t *testing.T) {
	for _, m := range []Method{LZMA2, LZMA} {
		var buf seekBuffer
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		w, err := NewWriter(&buf, &WriterOptions{Method: m, Level: 9})
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatal(err)
		}
		_ = w
		if n := after.TotalAlloc - before.TotalAlloc; n > 4<<20 {
			t.Errorf("method %v: NewWriter allocated %d bytes", m, n)
		}
	}
}

func TestNewWriterBadLZMAOptions(t *testing.T) {
	for _, opt := range []WriterOptions{
		{Method: LZMA2, DictSize: 1<<30 + 1},
		{Method: LZMA, DictSize: 1<<30 + 1},
	} {
		var buf seekBuffer
		if _, err := NewWriter(&buf, &opt); err == nil {
			t.Errorf("%+v: no error", opt)
		}
	}
	if strconv.IntSize == 32 {
		var buf seekBuffer
		if _, err := NewWriter(&buf, &WriterOptions{Method: LZMA2, DictSize: 64 << 20}); err == nil {
			t.Error("64 MiB dictionary accepted on 32-bit")
		}
	}
}
