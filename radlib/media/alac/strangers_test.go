package alac

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

func unzipped(t *testing.T, name string) *Reader {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestLoudMix has a mix of the channels that gives 24 bits in a 16-bit file.
func TestLoudMix(t *testing.T) {
	x := readAll(t, unzipped(t, "loud.caf.gz"))
	if len(x) != 200 {
		t.Fatal(len(x), "samples")
	}
	for i, v := range x {
		if v < -1<<15 || v >= 1<<15 {
			t.Fatalf("sample %d is %d", i, v)
		}
	}
}

// TestMadeUpSilence reads a file of 64 KB with 65,000 empty packets that
// stand for 148 hours.
func TestMadeUpSilence(t *testing.T) {
	r := unzipped(t, "silence.caf.gz")
	buf := make([]int32, 1<<19)
	for total := 0; ; {
		n, err := r.ReadInt32(buf)
		if total += n; total > 1<<30 {
			t.Fatal("silence without a limit")
		}
		if err == io.EOF {
			return
		}
		if err != nil && !errors.Is(err, audio.ErrDamaged) {
			t.Fatal(err)
		}
	}
}
