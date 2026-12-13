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
