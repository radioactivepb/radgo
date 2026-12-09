package zstd

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"runtime"
	"testing"
)

// windowFrame is a frame with the given Window_Descriptor byte and one raw
// block holding "a".
func windowFrame(wd byte) []byte {
	return []byte{0x28, 0xb5, 0x2f, 0xfd, 0x00, wd, 0x09, 0x00, 0x00, 'a'}
}

// singleHeader is the header of a Single_Segment frame with a 4-byte
// Frame_Content_Size and no blocks.
func singleHeader(fcs uint32) []byte {
	return binary.LittleEndian.AppendUint32([]byte{0x28, 0xb5, 0x2f, 0xfd, 0xa0}, fcs)
}

func decodeBoth(t *testing.T, src []byte, opt *ReaderOptions) ([]byte, error) {
	t.Helper()
	out, err := DecodeOptions(src, opt)
	r, rerr := NewReaderOptions(bytes.NewReader(src), opt)
	if rerr != nil {
		t.Fatal(rerr)
	}
	defer r.Close()
	got, err2 := io.ReadAll(r)
	if (err == nil) != (err2 == nil) || errors.Is(err, ErrWindowTooLarge) != errors.Is(err2, ErrWindowTooLarge) || err == nil && !bytes.Equal(out, got) {
		t.Fatalf("DecodeOptions: %v; NewReaderOptions: %v", err, err2)
	}
	return out, err
}

func TestHTTPMaxWindowDescriptor(t *testing.T) {
	http := &ReaderOptions{MaxWindow: HTTPMaxWindow}
	for _, tc := range []struct {
		name string
		wd   byte
		ok   bool
	}{
		{"7.5 MiB", 12<<3 | 7, true},
		{"8 MiB", 13 << 3, true},
		{"9 MiB", 13<<3 | 1, false},
		{"16 MiB", 14 << 3, false},
		{"120 MiB", 16<<3 | 7, false},
	} {
		f := windowFrame(tc.wd)
		out, err := decodeBoth(t, f, http)
		if tc.ok && (err != nil || string(out) != "a") {
			t.Errorf("%s: %q %v", tc.name, out, err)
		}
		if !tc.ok && (!errors.Is(err, ErrWindowTooLarge) || err.Error() != "zstd: window size too large") {
			t.Errorf("%s: %v, want ErrWindowTooLarge", tc.name, err)
		}
		// the default limit accepts all of these
		if out, err := decodeBoth(t, f, nil); err != nil || string(out) != "a" {
			t.Errorf("%s default: %q %v", tc.name, out, err)
		}
	}
}

func TestHTTPMaxWindowEncoder(t *testing.T) {
	data := bytes.Repeat([]byte("zstd window limit test, "), 400)
	http := &ReaderOptions{MaxWindow: HTTPMaxWindow}
	for _, wlog := range []int{22, 23, 24} {
		var buf bytes.Buffer
		w, err := NewWriter(&buf, &WriterOptions{Level: 1, WindowLog: wlog})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(data)
		w.Close()
		if buf.Bytes()[4]&0x20 != 0 {
			t.Fatalf("wlog %d: frame is Single_Segment", wlog)
		}
		out, err := decodeBoth(t, buf.Bytes(), http)
		if wlog <= 23 && (err != nil || !bytes.Equal(out, data)) {
			t.Errorf("wlog %d: %v", wlog, err)
		}
		if wlog > 23 && !errors.Is(err, ErrWindowTooLarge) {
			t.Errorf("wlog %d: %v, want ErrWindowTooLarge", wlog, err)
		}
		if out, err := Decode(buf.Bytes()); err != nil || !bytes.Equal(out, data) {
			t.Errorf("wlog %d default: %v", wlog, err)
		}
	}
}

func TestHTTPMaxWindowSingleSegment(t *testing.T) {
	http := &ReaderOptions{MaxWindow: HTTPMaxWindow}
	// small content: the window is the content size
	small, _ := Encode([]byte("hello, single segment"), nil)
	if small[4]&0x20 == 0 {
		t.Fatal("small frame is not Single_Segment")
	}
	if out, err := decodeBoth(t, small, http); err != nil || string(out) != "hello, single segment" {
		t.Fatalf("small: %q %v", out, err)
	}
	if testing.Short() {
		t.Skip("8 MiB frames")
	}
	for _, n := range []int{HTTPMaxWindow - 1, HTTPMaxWindow, HTTPMaxWindow + 1} {
		data := bytes.Repeat([]byte("0123456789abcdef"), n/16+1)[:n]
		c, err := Encode(data, &WriterOptions{Level: 1, WindowLog: 24})
		if err != nil {
			t.Fatal(err)
		}
		if c[4]&0x20 == 0 {
			t.Fatalf("%d bytes: frame is not Single_Segment", n)
		}
		out, err := decodeBoth(t, c, http)
		if n <= HTTPMaxWindow && (err != nil || !bytes.Equal(out, data)) {
			t.Errorf("%d bytes: %v", n, err)
		}
		if n > HTTPMaxWindow && (!errors.Is(err, ErrWindowTooLarge) || err.Error() != "zstd: frame too large") {
			t.Errorf("%d bytes: %v, want ErrWindowTooLarge", n, err)
		}
	}
}

// A header claiming a window over the limit fails before anything is
// allocated for the window, whatever the input claims.
func TestMaxWindowNoAllocation(t *testing.T) {
	http := &ReaderOptions{MaxWindow: HTTPMaxWindow}
	for name, f := range map[string][]byte{
		"descriptor 120 MiB": windowFrame(16<<3 | 7),
		"descriptor 2 TiB":   windowFrame(31<<3 | 7),
		"single 120 MiB":     singleHeader(120 << 20),
		"single 4 GiB":       singleHeader(0xffffffff),
	} {
		r, err := NewReaderOptions(bytes.NewReader(f), http)
		if err != nil {
			t.Fatal(err)
		}
		z := r.(*reader)
		buf := make([]byte, 16)
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		_, err = z.Read(buf)
		runtime.ReadMemStats(&m1)
		if !errors.Is(err, ErrWindowTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
		if z.d.hist != nil || cap(z.d.block) != 0 {
			t.Errorf("%s: buffers allocated (hist %d, block %d)", name, cap(z.d.hist), cap(z.d.block))
		}
		if a := m1.TotalAlloc - m0.TotalAlloc; a > 256<<10 {
			t.Errorf("%s: %d bytes allocated", name, a)
		}
		r.Close()

		runtime.GC()
		runtime.ReadMemStats(&m0)
		_, err = DecodeOptions(f, http)
		runtime.ReadMemStats(&m1)
		if !errors.Is(err, ErrWindowTooLarge) {
			t.Errorf("%s DecodeOptions: %v", name, err)
		}
		if a := m1.TotalAlloc - m0.TotalAlloc; a > 256<<10 {
			t.Errorf("%s DecodeOptions: %d bytes allocated", name, a)
		}
	}
}

func TestReaderOptionsRange(t *testing.T) {
	for _, mw := range []int{-1, 1, MinMaxWindow - 1, DefaultMaxWindow + 1, 1 << 30} {
		if _, err := NewReaderOptions(bytes.NewReader(nil), &ReaderOptions{MaxWindow: mw}); err == nil {
			t.Errorf("MaxWindow %d accepted", mw)
		}
		if _, err := DecodeOptions(nil, &ReaderOptions{MaxWindow: mw}); err == nil {
			t.Errorf("DecodeOptions MaxWindow %d accepted", mw)
		}
		if _, err := NewSeekableReaderOptions(bytes.NewReader(nil), 0, &ReaderOptions{MaxWindow: mw}); err == nil || err == ErrSeekTable {
			t.Errorf("NewSeekableReaderOptions MaxWindow %d: %v", mw, err)
		}
	}
	// the smallest limit still decodes a 1 KiB window
	if out, err := decodeBoth(t, windowFrame(0), &ReaderOptions{MaxWindow: MinMaxWindow}); err != nil || string(out) != "a" {
		t.Fatalf("1 KiB window: %q %v", out, err)
	}
	if _, err := decodeBoth(t, windowFrame(1), &ReaderOptions{MaxWindow: MinMaxWindow}); !errors.Is(err, ErrWindowTooLarge) {
		t.Fatalf("1.125 KiB window: %v", err)
	}
	// the largest is the default
	if out, err := decodeBoth(t, windowFrame(17<<3), &ReaderOptions{MaxWindow: DefaultMaxWindow}); err != nil || string(out) != "a" {
		t.Fatalf("128 MiB window: %q %v", out, err)
	}
	if _, err := decodeBoth(t, windowFrame(17<<3|1), nil); !errors.Is(err, ErrWindowTooLarge) {
		t.Fatalf("144 MiB window: %v", err)
	}
	// unchanged message for existing callers
	if _, err := Decode(windowFrame(0xa4)); err == nil || err.Error() != "zstd: window size too large" {
		t.Fatalf("Decode: %v", err)
	}
}

func TestReaderOptionsSkippable(t *testing.T) {
	skip := binary.LittleEndian.AppendUint32(nil, skippableMagic+3)
	skip = binary.LittleEndian.AppendUint32(skip, 64<<10)
	skip = append(skip, make([]byte, 64<<10)...)
	in := append(skip, windowFrame(0)...)
	if out, err := decodeBoth(t, in, &ReaderOptions{MaxWindow: MinMaxWindow}); err != nil || string(out) != "a" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestReaderOptionsDict(t *testing.T) {
	d := RawDict(bytes.Repeat([]byte("dictionary content for the window limit test "), 100))
	data := bytes.Repeat([]byte("dictionary content for the window limit test, with changes "), 300)
	http := &ReaderOptions{MaxWindow: HTTPMaxWindow, Dicts: []*Dict{d}}
	c, err := Encode(data, &WriterOptions{Dict: d})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := decodeBoth(t, c, http); err != nil || !bytes.Equal(out, data) {
		t.Fatalf("single segment: %v", err)
	}
	for _, wlog := range []int{23, 24} {
		var buf bytes.Buffer
		w, _ := NewWriter(&buf, &WriterOptions{WindowLog: wlog, Dict: d})
		w.Write(data)
		w.Close()
		out, err := decodeBoth(t, buf.Bytes(), http)
		if wlog == 23 && (err != nil || !bytes.Equal(out, data)) {
			t.Errorf("wlog %d: %v", wlog, err)
		}
		if wlog == 24 && !errors.Is(err, ErrWindowTooLarge) {
			t.Errorf("wlog %d: %v", wlog, err)
		}
	}
	// without the dictionary the frame still fails as before
	if _, err := DecodeOptions(c, &ReaderOptions{MaxWindow: HTTPMaxWindow}); err == nil {
		t.Fatal("decoded without its dictionary")
	}
}

func TestSeekableReaderOptions(t *testing.T) {
	data := bytes.Repeat([]byte("seekable window limit "), 10000) // 220 KB
	var buf bytes.Buffer
	w, err := NewSeekableWriter(&buf, 64<<10, &WriterOptions{Level: 1})
	if err != nil {
		t.Fatal(err)
	}
	w.Write(data)
	w.Close()
	comp := buf.Bytes()
	r, err := NewSeekableReaderOptions(bytes.NewReader(comp), int64(len(comp)), &ReaderOptions{MaxWindow: 64 << 10})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("64 KiB limit: %v", err)
	}
	r, err = NewSeekableReaderOptions(bytes.NewReader(comp), int64(len(comp)), &ReaderOptions{MaxWindow: 32 << 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(r); !errors.Is(err, ErrWindowTooLarge) {
		t.Fatalf("32 KiB limit: %v", err)
	}
	if _, err := r.ReadAt(make([]byte, 10), 100<<10); !errors.Is(err, ErrWindowTooLarge) {
		t.Fatalf("32 KiB limit ReadAt: %v", err)
	}
}

// A frame over the limit after a valid one: the first frame's output
// arrives, then the error.
func TestMaxWindowSecondFrame(t *testing.T) {
	in := append(windowFrame(13<<3), windowFrame(13<<3|1)...)
	http := &ReaderOptions{MaxWindow: HTTPMaxWindow}
	r, err := NewReaderOptions(bytes.NewReader(in), http)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if string(got) != "a" || !errors.Is(err, ErrWindowTooLarge) {
		t.Fatalf("NewReaderOptions: %q %v", got, err)
	}
	if out, err := DecodeOptions(in, http); out != nil || !errors.Is(err, ErrWindowTooLarge) {
		t.Fatalf("DecodeOptions: %q %v", out, err)
	}
	if out, err := Decode(in); err != nil || string(out) != "aa" {
		t.Fatalf("Decode: %q %v", out, err)
	}
}
