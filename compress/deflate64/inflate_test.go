package deflate64

import (
	"bufio"
	"bytes"
	stdflate "compress/flate"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

// corpus returns test inputs of different character.
func corpus() map[string][]byte {
	rng := rand.New(rand.NewSource(1))
	m := map[string][]byte{}
	m["empty"] = nil
	m["one"] = []byte{'a'}
	rnd := make([]byte, 300<<10)
	rng.Read(rnd)
	m["random"] = rnd
	zeros := make([]byte, 1<<20)
	m["zeros"] = zeros
	var text bytes.Buffer
	words := []string{"the", "quick", "brown", "fox", "jumps", "over", "lazy", "dog", "compress", "deflate", "\n", "radlib", "window"}
	for text.Len() < 1<<20 {
		text.WriteString(words[rng.Intn(len(words))])
		text.WriteByte(' ')
	}
	m["text"] = text.Bytes()
	small := make([]byte, 200<<10)
	for i := range small {
		small[i] = byte(rng.Intn(4) + 'a')
	}
	m["4sym"] = small
	if b, err := os.ReadFile("/usr/share/dict/words"); err == nil {
		m["dict"] = b
	}
	for _, p := range []string{"inflate.go", "../brotli/brotli.go"} {
		if b, err := os.ReadFile(p); err == nil {
			m[filepath.Base(p)] = b
		}
	}
	return m
}

func TestDeflateStdlibStreams(t *testing.T) {
	for name, data := range corpus() {
		for level := -2; level <= 9; level++ {
			var buf bytes.Buffer
			w, _ := stdflate.NewWriter(&buf, level)
			w.Write(data)
			w.Close()
			comp := buf.Bytes()
			got, n, err := decodeAppend(nil, comp, false, nil)
			if err != nil || !bytes.Equal(got, data) || n != len(comp) {
				t.Fatalf("%s level %d: DecodeAppend err=%v eq=%v n=%d/%d", name, level, err, bytes.Equal(got, data), n, len(comp))
			}
			r := newReader(bytes.NewReader(comp), false, nil)
			got, err = io.ReadAll(r)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("%s level %d: Reader err=%v", name, level, err)
			}
			if len(comp) < 200<<10 {
				r = newReader(iotest.OneByteReader(bytes.NewReader(comp)), false, nil)
				got, err = io.ReadAll(iotest.OneByteReader(r))
				if err != nil || !bytes.Equal(got, data) {
					t.Fatalf("%s level %d: one-byte Reader err=%v", name, level, err)
				}
			}
		}
	}
}

// The decoder must not read past the stream's end from a bufio.Reader.
func TestDeflateNoOverread(t *testing.T) {
	data := corpus()["text"][:100000]
	var buf bytes.Buffer
	w, _ := stdflate.NewWriter(&buf, 6)
	w.Write(data)
	w.Close()
	buf.WriteString("TRAILER")
	br := bufio.NewReader(&buf)
	got, err := io.ReadAll(newReader(br, false, nil))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(br)
	if string(rest) != "TRAILER" {
		t.Fatalf("rest = %q", rest)
	}
}

// With sync flushes, all data before a flush must come out without more input.
func TestDeflateSyncFlush(t *testing.T) {
	// os.Pipe has a kernel buffer, so the writer never waits on the reader.
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Skip(err)
	}
	defer pr.Close()
	defer pw.Close()
	w, _ := stdflate.NewWriter(pw, 6)
	r := newReader(bufio.NewReader(pr), false, nil)
	msgs := make(chan []byte)
	go func() {
		for m := range msgs {
			w.Write(m)
			w.Flush()
		}
	}()
	defer close(msgs)
	for i := 0; i < 50; i++ {
		msg := bytes.Repeat([]byte{byte('a' + i%26)}, 1+i*37)
		msgs <- msg
		got := make([]byte, len(msg))
		if _, err := io.ReadFull(r, got); err != nil || !bytes.Equal(got, msg) {
			t.Fatalf("msg %d: %v", i, err)
		}
	}
}

func TestDeflateDict(t *testing.T) {
	data := corpus()["text"][:50000]
	dict := corpus()["text"][50000:90000]
	var buf bytes.Buffer
	w, _ := stdflate.NewWriterDict(&buf, 9, dict)
	w.Write(data)
	w.Close()
	got, _, err := decodeAppend(nil, buf.Bytes(), false, dict)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("DecodeAppendDict", err)
	}
	got, err = io.ReadAll(newReader(bytes.NewReader(buf.Bytes()), false, dict))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("NewReaderDict", err)
	}
}

func TestDeflateTruncated(t *testing.T) {
	data := corpus()["text"][:20000]
	var buf bytes.Buffer
	w, _ := stdflate.NewWriter(&buf, 6)
	w.Write(data)
	w.Close()
	c := buf.Bytes()
	for i := 0; i < len(c); i += 7 {
		if _, _, err := decodeAppend(nil, c[:i], false, nil); err == nil {
			t.Fatalf("truncated at %d: no error", i)
		}
		if _, err := io.ReadAll(newReader(bytes.NewReader(c[:i]), false, nil)); err == nil {
			t.Fatalf("truncated at %d: Reader no error", i)
		}
	}
}

func TestDeflateAppendKeepsPrefix(t *testing.T) {
	var buf bytes.Buffer
	w, _ := stdflate.NewWriter(&buf, 6)
	w.Write([]byte("hello hello hello"))
	w.Close()
	got, _, err := decodeAppend([]byte("pre:"), buf.Bytes(), false, nil)
	if err != nil || string(got) != "pre:hello hello hello" {
		t.Fatalf("%q %v", got, err)
	}
}

// Reference streams from 7-Zip's Deflate64 encoder at levels 1, 5 and 9.
// long.raw repeats 45,000 random bytes, so it needs distances past 32 KiB.
func TestReferenceFiles(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.deflate64")
	if len(files) == 0 {
		t.Fatal("no testdata")
	}
	for _, f := range files {
		comp, _ := os.ReadFile(f)
		base := strings.TrimSuffix(f, ".deflate64")
		raw, err := os.ReadFile(base[:strings.LastIndexByte(base, '-')] + ".raw")
		if err != nil {
			t.Fatal(err)
		}
		got, n, err := DecodeAppend(nil, comp)
		if err != nil || !bytes.Equal(got, raw) || n != len(comp) {
			t.Fatalf("%s: err=%v n=%d/%d", f, err, n, len(comp))
		}
		got, err = io.ReadAll(NewReader(iotest.HalfReader(bytes.NewReader(comp))))
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%s: Reader err=%v", f, err)
		}
		got, err = io.ReadAll(NewReader(iotest.OneByteReader(bytes.NewReader(comp))))
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%s: one-byte Reader err=%v", f, err)
		}
		for i := 0; i < len(comp); i += 1 + len(comp)/50 {
			if _, err := Decode(comp[:i]); err == nil {
				t.Fatalf("%s truncated at %d: no error", f, i)
			}
		}
	}
}
