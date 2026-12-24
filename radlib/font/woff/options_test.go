package woff

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"testing"
)

func TestDecodeOptions(t *testing.T) {
	for _, name := range []string{"sub.woff", "sub.woff2"} {
		w, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		want, err := Decode(w, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, opt := range []*Options{nil, {}, {MaxSize: -1}, {MaxSize: len(want) + 64}} {
			got, md, err := DecodeOptions(w, opt)
			if err != nil {
				t.Errorf("%s %+v: %v", name, opt, err)
				continue
			}
			if md == nil || !bytes.Equal(got, want) {
				t.Errorf("%s %+v: differs from Decode (metadata %v)", name, opt, md)
			}
		}
		_, md, err := DecodeOptions(w, &Options{MaxSize: 1000})
		if !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrTooBig) || md != nil {
			t.Errorf("%s over MaxSize: %v, %v", name, md, err)
		}
		// The deprecated form is the same call.
		if got, _, err := DecodeMetadata(w, 0); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s DecodeMetadata: %v", name, err)
		}
	}
	if _, _, err := DecodeOptions([]byte("OTTO...."), nil); err != ErrFormat {
		t.Errorf("not woff: %v", err)
	}
}

func TestSkipMetadata(t *testing.T) {
	be := binary.BigEndian
	for name, h := range map[string]int{"sub.woff": 24, "sub.woff2": 28} { // where metaOffset is
		w, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		want, err := Decode(w, 0)
		if err != nil {
			t.Fatal(err)
		}
		// Add metadata that does not unpack.
		for len(w)%4 != 0 {
			w = append(w, 0)
		}
		be.PutUint32(w[h:], uint32(len(w)))
		be.PutUint32(w[h+4:], 4)
		be.PutUint32(w[h+8:], 100)
		w = append(w, 0xFF, 0xFF, 0xFF, 0xFF)
		be.PutUint32(w[8:], uint32(len(w)))
		if _, _, err := DecodeOptions(w, nil); err == nil {
			t.Errorf("%s: broken metadata accepted", name)
		}
		got, md, err := DecodeOptions(w, &Options{SkipMetadata: true})
		if err != nil || !bytes.Equal(got, want) || md == nil || md.XML != nil {
			t.Errorf("%s: metadata not skipped: %v", name, err)
		}
	}
}
