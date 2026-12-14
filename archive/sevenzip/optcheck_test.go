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

// The PPMd option check builds no model, whose memory is allocated in full
// up front (#201), and refuses bad options.
func TestNewWriterPPMdOptionCheckAllocates(t *testing.T) {
	opt := &WriterOptions{Method: PPMd, Level: 9}
	if n := testing.AllocsPerRun(20, func() {
		var z Writer
		z.opt = *opt
		if _, err := z.compressor(nil, true); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Errorf("PPMd option check allocated %v times", n)
	}
	var before, after runtime.MemStats
	var buf seekBuffer
	runtime.ReadMemStats(&before)
	_, err := NewWriter(&buf, opt)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 4<<20 {
		t.Errorf("NewWriter allocated %d bytes", n)
	}
}

func TestNewWriterBadPPMdOptions(t *testing.T) {
	for _, opt := range []WriterOptions{
		{Method: PPMd, Level: 10},
		{Method: PPMd, Order: 1},
		{Method: PPMd, Order: 65},
		{Method: PPMd, DictSize: 100},
	} {
		var buf seekBuffer
		if _, err := NewWriter(&buf, &opt); err == nil {
			t.Errorf("%+v: no error", opt)
		}
	}
}
