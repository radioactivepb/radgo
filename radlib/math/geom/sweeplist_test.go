package geom

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// A sweepList behaves as one sorted slice under searches and
// replacements of every size.
func TestSweepList(t *testing.T) {
	for seed := range uint64(5) {
		rng := rand.New(rand.NewPCG(seed, 7))
		var l sweepList
		var want []int32
		for step := range 2000 {
			// Values are spread out so that new ones fit in between.
			v := int32(rng.IntN(1 << 30))
			lo := l.search(func(id int32) bool { return id >= v })
			at, _ := slices.BinarySearch(want, v)
			if got, ok := l.at(lo); ok != (at < len(want)) || ok && got != want[at] {
				t.Fatalf("seed %d step %d: search finds %d, %v", seed, step, got, ok)
			}
			if got, ok := l.before(lo); ok != (at > 0) || ok && got != want[at-1] {
				t.Fatalf("seed %d step %d: before gives %d, %v", seed, step, got, ok)
			}
			// Mostly small changes; sometimes across many blocks.
			del, add := rng.IntN(3), rng.IntN(4)
			if rng.IntN(20) == 0 {
				del, add = rng.IntN(2000), rng.IntN(1500)
			}
			end := min(at+del, len(want))
			hi := lo
			for range end - at {
				hi = l.next(hi)
			}
			limit := int32(1 << 30)
			if end < len(want) {
				limit = want[end]
			}
			var ids []int32
			for k := range int32(add) {
				if v+k < limit {
					ids = append(ids, v+k)
				}
			}
			l.replace(lo, hi, ids)
			want = slices.Replace(want, at, end, ids...)
			var got []int32
			for _, b := range l.blocks {
				if len(b) == 0 || len(b) > sweepBlock {
					t.Fatalf("seed %d step %d: block of %d entries", seed, step, len(b))
				}
				got = append(got, b...)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("seed %d step %d: lists differ", seed, step)
			}
		}
	}
}
