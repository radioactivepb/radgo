package deflate64

import (
	"bytes"
	stdflate "compress/flate"
	"errors"
	"io"
	"math/rand"
	"testing"
)

// Every corrupt-stream error matches ErrCorrupt and keeps its message;
// a truncated stream matches both ErrUnexpectedEOF and io.ErrUnexpectedEOF.
func TestErrorsMatch(t *testing.T) {
	var dictStream bytes.Buffer
	dict := bytes.Repeat([]byte("radlib deflate64 "), 64)
	w, _ := stdflate.NewWriterDict(&dictStream, 9, dict)
	w.Write(dict[:200])
	w.Close()

	for _, c := range []struct {
		name string
		in   []byte
		msg  string
	}{
		{"reserved block type", []byte{0x07}, "deflate64: corrupt stream: reserved block type"},
		{"stored length", []byte{0x01, 0x01, 0x00, 0x00, 0x00}, "deflate64: corrupt stream: stored block length mismatch"},
		{"distance", dictStream.Bytes(), "deflate64: corrupt stream: distance too far back"},
	} {
		_, err := Decode(c.in)
		if !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v does not match ErrCorrupt", c.name, err)
		}
		if err != nil && err.Error() != c.msg {
			t.Errorf("%s: message %q, want %q", c.name, err, c.msg)
		}
		_, err = io.ReadAll(NewReader(bytes.NewReader(c.in)))
		if !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: Reader: %v does not match ErrCorrupt", c.name, err)
		}
	}

	var buf bytes.Buffer
	w, _ = stdflate.NewWriter(&buf, 6)
	w.Write(corpus()["text"][:5000])
	w.Close()
	cut := buf.Bytes()[:buf.Len()/2]
	_, err := Decode(cut)
	if !errors.Is(err, ErrUnexpectedEOF) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("truncated: %v", err)
	}
	if err != nil && err.Error() != "deflate64: unexpected end of stream" {
		t.Errorf("truncated message %q", err)
	}
	if errors.Is(err, ErrCorrupt) {
		t.Error("truncated matches ErrCorrupt")
	}
	if _, err := io.ReadAll(NewReader(bytes.NewReader(cut))); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("truncated Reader: %v", err)
	}
}

// Over damaged streams, every error is ErrCorrupt or ErrUnexpectedEOF:
// nothing internal escapes.
func TestErrorsClassified(t *testing.T) {
	var buf bytes.Buffer
	w, _ := stdflate.NewWriter(&buf, 6)
	w.Write(corpus()["text"][:20000])
	w.Close()
	good := buf.Bytes()
	rng := rand.New(rand.NewSource(53))
	for i := 0; i < 2000; i++ {
		b := append([]byte(nil), good...)
		for j := 0; j < 1+rng.Intn(4); j++ {
			b[rng.Intn(len(b))] ^= byte(1 + rng.Intn(255))
		}
		if rng.Intn(3) == 0 {
			b = b[:rng.Intn(len(b))]
		}
		_, err := Decode(b)
		if err != nil && !errors.Is(err, ErrCorrupt) && !errors.Is(err, ErrUnexpectedEOF) {
			t.Fatalf("case %d: unclassified error %v", i, err)
		}
	}
}
