package geom

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"testing"
)

// hashCorpus runs a fixed corpus of operations and hashes every output
// coordinate bit for bit. TestOutputHash compares the hash with a
// recorded value, so a platform that rounds differently (for example
// one that fuses a multiply and an add where amd64 does not) fails.
func hashCorpus(t *testing.T) uint64 {
	h := fnv.New64a()
	put := func(mp MultiPolygon, err error) {
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(h, "%d|", len(mp))
		for _, r := range mp.Rings() {
			for _, p := range r {
				fmt.Fprintf(h, "%x,%x;", math.Float64bits(p.X), math.Float64bits(p.Y))
			}
			h.Write([]byte{'|'})
		}
	}
	rng := rand.New(rand.NewPCG(2026, 1222))
	for i := range 40 {
		s, c := randomRingSet(rng, 10+i, i%2 == 0), randomRingSet(rng, 10+i, true)
		for op := OpUnion; op <= OpXor; op++ {
			put(Boolean(op, s, c, nil))
		}
		put(Clean(s, &BoolOptions{Grid: 1.0 / 16}))
	}
	return h.Sum64()
}

// outputHash is hashCorpus's value, recorded on linux/amd64.
const outputHash = 0xf14858dd79167083

func TestOutputHash(t *testing.T) {
	if got := hashCorpus(t); got != outputHash {
		t.Errorf("output hash %#x, want %#x: results differ from the recorded ones", got, uint64(outputHash))
	}
}
