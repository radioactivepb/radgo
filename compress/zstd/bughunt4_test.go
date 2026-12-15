package zstd

import (
	"bytes"
	"fmt"
	"math/rand"
	"testing"
)

// b4Runs builds input from (byte, count) runs.
func b4Runs(runs ...int) []byte {
	var b []byte
	for i := 0; i+1 < len(runs); i += 2 {
		b = append(b, bytes.Repeat([]byte{byte(runs[i])}, runs[i+1])...)
	}
	return b
}

// b4Flushed writes b with a Flush after each cut and returns the frame.
func b4Flushed(t *testing.T, b []byte, cuts []int, opt *WriterOptions) []byte {
	var buf bytes.Buffer
	w, err := NewWriter(&buf, opt)
	if err != nil {
		t.Fatal(err)
	}
	p := 0
	for _, c := range cuts {
		w.Write(b[p:c])
		w.Flush()
		p = c
	}
	w.Write(b[p:])
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func b4Check(t *testing.T, name string, b, frame []byte) {
	t.Helper()
	got, err := Decode(frame)
	if err != nil || !bytes.Equal(got, b) {
		t.Errorf("%s: %d-byte input does not round-trip: %v", name, len(b), err)
	}
}

// #299: optimal-parse levels (19-22): a match cut short by the block end is
// grafted into the binary tree as if it were a full match, so a later
// block finds a "match" whose bytes differ. Output fails its checksum
// (libzstd 1.6.0 rejects it too).
func TestB4ZstdOptTreeBlockEnd(t *testing.T) {
	pat := b4Runs(0, 20, 0xff, 5, 0xfe, 1, 0, 43, 0xff, 1, 0, 69, 0xc7, 22, 0, 69, 0xff, 1)
	// Streaming with one Flush after 45 bytes.
	b4Check(t, "opt-flush-l19", pat, b4Flushed(t, pat, []int{45}, &WriterOptions{Level: 19}))
	// One-shot Encode, no Flush: the same bytes placed at the 128 KiB block end.
	pre := make([]byte, 128<<10-45)
	rand.New(rand.NewSource(7)).Read(pre)
	b := append(pre, pat...)
	for _, lvl := range []int{19, 22} {
		c, err := Encode(b, &WriterOptions{Level: lvl})
		if err != nil {
			t.Fatal(err)
		}
		b4Check(t, fmt.Sprintf("opt-encode-l%d", lvl), b, c)
	}
}

// btlazy2 levels (13-15) share the bug in lazyMatcher.btStep.
func TestB4ZstdBtLazyTreeBlockEnd(t *testing.T) {
	b := b4Runs(0, 13, 0xfe, 2, 0, 1, 0xff, 2, 0, 12, 0xff, 1, 0, 16, 0xff, 1)
	b4Check(t, "btlazy-flush-l14", b, b4Flushed(t, b, []int{16, 18, 27}, &WriterOptions{Level: 14}))
}

// b4Gen builds run-heavy input (deterministic for a seed).
func b4Gen(r *rand.Rand, n int) []byte {
	alpha := []byte{0, 0xff, 0xfe, 0xc7, 'a'}
	var b []byte
	for len(b) < n {
		switch r.Intn(6) {
		case 0:
			if len(b) > 10 {
				s := r.Intn(len(b))
				l := r.Intn(min(len(b)-s, 300))
				b = append(b, b[s:s+l]...)
			}
		case 1:
			for i := r.Intn(20); i > 0; i-- {
				b = append(b, byte(r.Intn(256)))
			}
		default:
			b = append(b, bytes.Repeat([]byte{alpha[r.Intn(len(alpha))]}, 1+r.Intn(40))...)
		}
	}
	return b[:n]
}

// One-shot Encode at level 15 (archive/squashfs's default zstd level)
// with NoChecksum (as archive/squashfs uses it): a 300 KiB input spans
// three 128 KiB blocks and decodes without error to different bytes.
func TestB4ZstdBtLazyOneShotSilent(t *testing.T) {
	r := rand.New(rand.NewSource(21))
	var b []byte
	for it := 0; it <= 282; it++ {
		b = b4Gen(r, 300<<10)
	}
	c, err := Encode(b, &WriterOptions{Level: 15, NoChecksum: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(c)
	if err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if !bytes.Equal(got, b) {
		i := 0
		for i < len(got) && i < len(b) && got[i] == b[i] {
			i++
		}
		t.Errorf("level 15 Encode: decodes with no error to different data (first difference at byte %d of %d)", i, len(b))
	}
}
