package lzma

import (
	"bytes"
	"io"
	"math/rand"
	"testing"
)

// btGen builds run-heavy input (deterministic for a seed).
func btGen(r *rand.Rand, n int) []byte {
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

// LZMA analogue of zstd #299: btStep grafted the candidate's subtrees when
// a match reached lenLimit even when lenLimit was the buffered end rather
// than nice. Once more input arrived the tree was out of order and later
// searches reported matches whose bytes differ. Every pair btStep reports
// must be a real match while the end grows.
func TestBtStepGrowingEnd(t *testing.T) {
	for seed := int64(0); seed < 4; seed++ {
		r := rand.New(rand.NewSource(seed))
		b := btGen(r, 64<<10)
		for _, lvl := range []int{2, 6, 9} {
			var e encoder
			e.init(Props{LC: 3, PB: 2, DictSize: 4096}, levels[lvl], 16)
			e.buf = b
			e.nextPos = -1
			end := 0
			for i := 0; i < len(b)-4; i++ {
				for i >= end-4 {
					end = min(len(b), end+1+r.Intn(600))
				}
				e.end = end
				e.btStep(i, true)
				for k := 0; k < len(e.pairs); k += 2 {
					l, d := e.pairs[k], e.pairs[k+1]
					if !bytes.Equal(b[i-d:i-d+l], b[i:i+l]) {
						t.Fatalf("seed %d level %d: false match at %d: length %d distance %d", seed, lvl, i, l, d)
					}
				}
			}
		}
	}
}

// The same through Writer: a small buffer puts a refill boundary every few
// KiB (the real buffer is the dictionary plus 1 MiB, so it needs MiB of
// input per boundary). Before the fix level 6 wrote corrupt data and
// level 9 data that decoded without error to different bytes.
func TestBtStepRefillRoundTrip(t *testing.T) {
	b := btGen(rand.New(rand.NewSource(4)), 64<<10)
	for _, lvl := range []int{6, 9} {
		var buf bytes.Buffer
		w, err := NewWriter(&buf, &WriterOptions{Level: lvl, DictSize: 4096})
		if err != nil {
			t.Fatal(err)
		}
		w.e.buf = make([]byte, 0, 4096+3000)
		if _, err := w.Write(b); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := NewReader(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, b) {
			t.Errorf("level %d: %d-byte input does not round-trip: %v", lvl, len(b), err)
		}
	}
}
