package textenc

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestNewReader(t *testing.T) {
	// Shift_JIS split at every byte must decode as a whole.
	src := []byte("\x93\xfa\x96\x7b\x8c\xea abc \x82") // ends in half a character
	want := shiftJIS().DecodeString(src)
	for _, r := range []io.Reader{
		strings.NewReader(string(src)),
		iotest.OneByteReader(strings.NewReader(string(src))),
		iotest.DataErrReader(strings.NewReader(string(src))),
	} {
		got, err := io.ReadAll(shiftJIS().NewReader(r))
		if err != nil || string(got) != want {
			t.Errorf("got %q, %v; want %q", got, err, want)
		}
	}
	// Small reads.
	got, err := io.ReadAll(iotest.OneByteReader(shiftJIS().NewReader(strings.NewReader(string(src)))))
	if err != nil || string(got) != want {
		t.Errorf("one-byte reads: got %q, %v; want %q", got, err, want)
	}
	// A large input crosses the chunk size.
	big := strings.Repeat("caf\xe9 ", 3000)
	got, err = io.ReadAll(Windows1252.NewReader(strings.NewReader(big)))
	if err != nil || string(got) != strings.Repeat("café ", 3000) {
		t.Errorf("large input: %d bytes, %v", len(got), err)
	}
	// A read error comes after the text decoded before it.
	boom := errors.New("boom")
	r := Windows1252.NewReader(io.MultiReader(strings.NewReader("caf\xe9"), iotest.ErrReader(boom)))
	got, err = io.ReadAll(r)
	if string(got) != "café" || err != boom {
		t.Errorf("read error: got %q, %v", got, err)
	}
}

func shiftJIS() *Encoding { return Lookup("shift_jis") }

func TestCharsetReaderXML(t *testing.T) {
	doc := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><a>caf\xe9</a>"
	dec := xml.NewDecoder(strings.NewReader(doc))
	dec.CharsetReader = CharsetReader
	var v struct {
		A string `xml:",chardata"`
	}
	if err := dec.Decode(&v); err != nil || v.A != "café" {
		t.Fatalf("got %q, %v", v.A, err)
	}
	if _, err := CharsetReader("no-such-charset", strings.NewReader("")); !errors.Is(err, ErrUnknownLabel) {
		t.Errorf("unknown label: %v", err)
	}
}

// The decoded-text buffer is reused between chunks; it used to be
// reallocated for every 4 KiB chunk once drained.
func TestNewReaderReusesBuffer(t *testing.T) {
	src := strings.Repeat("reuse the output buffer ", 1<<13) // 192 KiB, 48 chunks
	p := make([]byte, 1000)
	allocs := testing.AllocsPerRun(5, func() {
		r := Lookup("windows-1252").NewReader(strings.NewReader(src))
		total := 0
		for {
			n, err := r.Read(p)
			total += n
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if total != len(src) {
			t.Fatalf("read %d bytes, want %d", total, len(src))
		}
	})
	if allocs > 16 {
		t.Errorf("%v allocations reading 48 chunks, want a few", allocs)
	}
}

// zeroReader returns (0, nil) forever.
type zeroReader struct{ calls int }

func (z *zeroReader) Read([]byte) (int, error) { z.calls++; return 0, nil }

// A source that never makes progress gives io.ErrNoProgress, as bufio does,
// instead of a Read that never returns.
func TestNewReaderNoProgress(t *testing.T) {
	src := &zeroReader{}
	n, err := Lookup("utf-8").NewReader(src).Read(make([]byte, 10))
	if n != 0 || err != io.ErrNoProgress {
		t.Fatalf("Read = %d, %v; want 0, io.ErrNoProgress", n, err)
	}
	if src.calls > 200 {
		t.Errorf("%d reads of the source before giving up", src.calls)
	}
}
