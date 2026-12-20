package avif

import (
	"math/rand"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// Regression test for #268: samples walked stsc once per chunk, so N chunks
// with N stsc entries cost O(N^2) (200k entries took about 20 s). At 2M the
// old code runs for far longer than the default test timeout; the linear
// walk takes well under a second.
func TestSamplesLinearInStsc(t *testing.T) {
	n := 2_000_000
	if testutil.RaceEnabled || testing.Short() {
		n = 200_000
	}
	tr := &track{allSize: 1}
	for i := 0; i < n; i++ {
		tr.chunks = append(tr.chunks, uint64(i))
		tr.stsc = append(tr.stsc, [2]uint32{uint32(i + 1), 1})
	}
	ss, err := tr.samples(n)
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != n {
		t.Fatalf("got %d samples, want %d", len(ss), n)
	}
	d := tr.deltas(n)
	if len(d) != n || d[n-1] != 1 {
		t.Fatalf("deltas: len %d", len(d))
	}
}

// refChunkCount and refDelta are the old per-index searches.
func refChunkCount(t *track, chunk int) uint32 {
	for i := len(t.stsc) - 1; i >= 0; i-- {
		if uint64(t.stsc[i][0]) <= uint64(chunk)+1 {
			return t.stsc[i][1]
		}
	}
	return 0
}

func refDelta(t *track, i int) uint32 {
	max := 0
	for k, e := range t.stts {
		max += int(e[0])
		if i < max || k == len(t.stts)-1 {
			return e[1]
		}
	}
	return 1
}

func TestChunkCountsAndDeltasMatchReference(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for iter := 0; iter < 500; iter++ {
		tr := &track{}
		for c := rng.Intn(20); c > 0; c-- {
			tr.chunks = append(tr.chunks, 0)
		}
		first := uint32(1)
		for e := rng.Intn(6); e > 0; e-- {
			tr.stsc = append(tr.stsc, [2]uint32{first, uint32(rng.Intn(4))})
			first += uint32(1 + rng.Intn(5))
		}
		for e := rng.Intn(5); e > 0; e-- {
			tr.stts = append(tr.stts, [2]uint32{uint32(rng.Intn(4)), uint32(rng.Intn(100))})
		}
		counts := tr.chunkCounts()
		for c := range tr.chunks {
			if want := refChunkCount(tr, c); counts[c] != want {
				t.Fatalf("stsc %v chunk %d: got %d, want %d", tr.stsc, c, counts[c], want)
			}
		}
		nf := rng.Intn(30)
		d := tr.deltas(nf)
		for i := 0; i < nf; i++ {
			if want := refDelta(tr, i); d[i] != want {
				t.Fatalf("stts %v frame %d: got %d, want %d", tr.stts, i, d[i], want)
			}
		}
	}
}
