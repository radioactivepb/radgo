package zstd

import (
	"bytes"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestCorruptNoPanic(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.zst")
	if len(files) == 0 {
		t.Skip()
	}
	rng := rand.New(rand.NewSource(1))
	for _, f := range files {
		c, _ := os.ReadFile(f)
		for k := 0; k < 20 && len(c) > 0; k++ {
			m := append([]byte(nil), c...)
			switch k % 3 {
			case 0:
				m[rng.Intn(len(m))] ^= byte(1 << rng.Intn(8))
			case 1:
				m = m[:rng.Intn(len(m))]
			case 2:
				m[rng.Intn(len(m))] = byte(rng.Intn(256))
			}
			Decode(m)
		}
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.zst")
	for _, name := range files {
		if c, err := os.ReadFile(name); err == nil && len(c) < 1<<16 {
			f.Add(c)
		}
	}
	f.Add([]byte{0x28, 0xb5, 0x2f, 0xfd, 0x20, 0x00, 0x01, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<12 {
			return
		}
		// The in-memory and streaming decoders must agree.
		out, err := Decode(b)
		got, err2 := io.ReadAll(io.LimitReader(NewReader(bytes.NewReader(b)), 1<<24))
		if len(out) < 1<<24 && ((err == nil) != (err2 == nil) || err == nil && !bytes.Equal(out, got)) {
			t.Fatalf("Decode: %d bytes, %v; NewReader: %d bytes, %v", len(out), err, len(got), err2)
		}
	})
}

// FuzzDecodeOptions checks that a window limit only ever refuses a frame
// with ErrWindowTooLarge: anything else decodes exactly as without it.
func FuzzDecodeOptions(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.zst")
	for _, name := range files {
		if c, err := os.ReadFile(name); err == nil && len(c) < 1<<16 {
			f.Add(c, uint8(13))
			f.Add(c, uint8(5))
		}
	}
	f.Add([]byte{0x28, 0xb5, 0x2f, 0xfd, 0x00, 0x69, 0x09, 0x00, 0x00, 'a'}, uint8(13))
	f.Add([]byte{0x28, 0xb5, 0x2f, 0xfd, 0xa0, 0x00, 0x00, 0x80, 0x00}, uint8(13))
	f.Add([]byte{0x53, 0x2a, 0x4d, 0x18, 0x01, 0x00, 0x00, 0x00, 0xff, 0x28, 0xb5, 0x2f, 0xfd, 0x00, 0x00, 0x09, 0x00, 0x00, 'a'}, uint8(0))
	f.Fuzz(func(t *testing.T, b []byte, wl uint8) {
		if len(b) > 1<<12 {
			return
		}
		opt := &ReaderOptions{MaxWindow: 1 << (10 + wl%18)}
		// Skip streams that decode to more than 1 MiB: they only slow the
		// fuzzer down, and the limit is decided from frame headers.
		r, rerr := NewReaderOptions(bytes.NewReader(b), opt)
		if rerr != nil {
			t.Fatal(rerr)
		}
		got, err2 := io.ReadAll(io.LimitReader(r, 1<<20+1))
		if len(got) > 1<<20 {
			return
		}
		out, err := DecodeOptions(b, opt)
		if (err == nil) != (err2 == nil) || err == nil && !bytes.Equal(out, got) {
			t.Fatalf("DecodeOptions: %d bytes, %v; NewReaderOptions: %d bytes, %v", len(out), err, len(got), err2)
		}
		if errors.Is(err, ErrWindowTooLarge) {
			return
		}
		want, werr := Decode(b)
		if (err == nil) != (werr == nil) || err == nil && !bytes.Equal(out, want) {
			t.Fatalf("with MaxWindow %d: %d bytes, %v; without: %d bytes, %v", opt.MaxWindow, len(out), err, len(want), werr)
		}
	})
}

func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte("hello hello hello hello"), uint8(3), false)
	f.Add(make([]byte, 1000), uint8(19), true)
	f.Add([]byte("abcabcabdabcabcabd0123456789abcabcabd"), uint8(1), true)
	dict := []byte("hello world, the quick brown fox jumps over the lazy dog 0123456789")
	f.Fuzz(func(t *testing.T, b []byte, level uint8, useDict bool) {
		if len(b) > 1<<16 {
			return
		}
		opt := &WriterOptions{Level: int(level%22) + 1}
		var dicts []*Dict
		if useDict {
			opt.Dict = RawDict(dict)
			dicts = append(dicts, opt.Dict)
		}
		c, err := Encode(b, opt)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeDict(c, dicts...)
		if err != nil || !bytes.Equal(got, b) {
			t.Fatalf("level %d dict %v: %v", opt.Level, useDict, err)
		}
		// streaming with a small window and flushes
		var buf bytes.Buffer
		w, _ := NewWriter(&buf, &WriterOptions{Level: opt.Level, WindowLog: 10, Dict: opt.Dict})
		for i := 0; i < len(b); i += 300 {
			w.Write(b[i:min(i+300, len(b))])
			if i%900 == 0 {
				w.Flush()
			}
		}
		w.Close()
		got, err = DecodeDict(buf.Bytes(), dicts...)
		if err != nil || !bytes.Equal(got, b) {
			t.Fatalf("stream level %d: %v", opt.Level, err)
		}
	})
}

func FuzzParseDict(f *testing.F) {
	if b, err := os.ReadFile("testdata/dict/dict.bin"); err == nil {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) < 8 {
			return
		}
		b[0], b[1], b[2], b[3] = 0x37, 0xA4, 0x30, 0xEC
		d, err := ParseDict(b)
		if err != nil {
			return
		}
		// a dictionary that parses must be usable both ways
		in := []byte("some text to compress with the dictionary, some text")
		c, err := Encode(in, &WriterOptions{Dict: d})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := DecodeDict(c, d); err != nil || !bytes.Equal(got, in) {
			t.Fatalf("round trip with fuzzed dictionary: %v", err)
		}
	})
}
