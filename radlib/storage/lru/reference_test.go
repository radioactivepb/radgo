package lru

import (
	"bufio"
	"fmt"
	"math/rand/v2"
	"os"
	"testing"
)

// referenceTrace is a fixed stream of requests that mixes what tells cache
// policies apart: a skewed popular set, keys asked for again soon after,
// one-off scans and a loop. It uses integers only, so it is the same
// everywhere.
func referenceTrace() []int {
	r := rand.NewPCG(1, 2)
	n := func(k int) int { return int(r.Uint64() % uint64(k)) }
	trace := make([]int, 0, 120000)
	scan, loop := 1000000, 0
	for len(trace) < cap(trace) {
		switch phase := n(1000); {
		case phase == 0: // a one-off scan
			for i := 0; i < 1000+n(3000) && len(trace) < cap(trace); i++ {
				trace = append(trace, scan)
				scan++
			}
		case phase == 1: // a loop over a fixed set
			for i := 0; i < 2000 && len(trace) < cap(trace); i++ {
				trace = append(trace, 500000+loop%700)
				loop++
			}
		case phase < 300 && len(trace) > 200: // asked for again soon
			trace = append(trace, trace[len(trace)-1-n(200)])
		default: // popular keys, low numbers far more often
			trace = append(trace, min(n(20000), n(20000), n(20000)))
		}
	}
	return trace
}

// TestReferenceHits replays referenceTrace and compares the number of hits
// with what other programs get on it: libCacheSim 0.3.5 for LRU, ARC and
// S3-FIFO (its S3FIFOv0, the paper's Algorithm 1). The numbers were
// recorded with testdata/reference/record.py, which says how to redo them.
func TestReferenceHits(t *testing.T) {
	trace := referenceTrace()
	if path := os.Getenv("RADLIB_LRU_TRACE"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		w := bufio.NewWriter(f)
		for _, k := range trace {
			fmt.Fprintln(w, k)
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []struct {
		size             int
		lru, arc, s3fifo int
	}{
		{100, 5334, 4973, 3209},
		{500, 8647, 12505, 21482},
		{1000, 44769, 53319, 56277},
		{3000, 52034, 59523, 60443},
		{8000, 59857, 63765, 62794},
	} {
		for p, hits := range map[Policy]int{PolicyLRU: want.lru, PolicyARC: want.arc, PolicyS3FIFO: want.s3fifo} {
			c := NewUnlocked[int, int](want.size, &Options[int, int]{Policy: p})
			got := 0
			for _, k := range trace {
				if _, ok := c.Get(k); ok {
					got++
				} else {
					c.Add(k, k)
				}
			}
			if got != hits {
				t.Errorf("%v of %d: %d hits, libCacheSim has %d", p, want.size, got, hits)
			}
		}
	}
}
