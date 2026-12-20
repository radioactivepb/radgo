package lz4

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// A skippable frame of 2 GiB (legal: the size field is 32 bits) followed by
// a normal frame. On 32-bit platforms int(n) used to be negative and
// bufio.Discard failed with "negative count" (#258).
func TestSkippable2GiB(t *testing.T) {
	if testutil.RaceEnabled {
		t.Skip("reads 2 GiB; too slow under -race")
	}
	frame, err := Encode([]byte("hello"), nil)
	if err != nil {
		t.Fatal(err)
	}
	var h [8]byte
	binary.LittleEndian.PutUint32(h[:], skippableMagic)
	binary.LittleEndian.PutUint32(h[4:], 1<<31)
	src := io.MultiReader(bytes.NewReader(h[:]), io.LimitReader(zeros{}, 1<<31), bytes.NewReader(frame))
	got, err := io.ReadAll(NewReader(src))
	if err != nil || string(got) != "hello" {
		t.Fatalf("got %q, %v; want \"hello\", nil", got, err)
	}
}

// A skippable frame cut short is an unexpected EOF.
func TestSkippableTruncated(t *testing.T) {
	var h [8]byte
	binary.LittleEndian.PutUint32(h[:], skippableMagic)
	binary.LittleEndian.PutUint32(h[4:], 100)
	src := io.MultiReader(bytes.NewReader(h[:]), bytes.NewReader(make([]byte, 10)))
	if _, err := io.ReadAll(NewReader(src)); err != io.ErrUnexpectedEOF {
		t.Fatalf("err = %v, want io.ErrUnexpectedEOF", err)
	}
}
