package woff

import (
	"bytes"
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
