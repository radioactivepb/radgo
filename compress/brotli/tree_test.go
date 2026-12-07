package brotli

import (
	"math/rand"
	"testing"
)

func TestStoreTree(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for it := 0; it < 2000; it++ {
		alpha := []int{256, 704, 64, 26, 10}[it%5]
		count := make([]uint32, alpha)
		n := 1 + rng.Intn(alpha)
		for i := 0; i < n; i++ {
			count[rng.Intn(alpha)] += uint32(1 + rng.Intn(1<<uint(rng.Intn(12))))
		}
		var p prefixCode
		p.build(count)
		var bw bitWriter
		p.store(&bw, alpha)
		for s := range count {
			if count[s] != 0 {
				p.put(&bw, s)
			}
		}
		bw.write(0, 32)
		bw.align()
		bw.flushBytes()
		d := &decoder{br: bitReader{r: &byteSliceReader{b: bw.out}}}
		var h huffman
		if err := d.readPrefixCode(&h, alpha); err != nil {
			t.Fatalf("iter %d alpha %d: %v (lens %v)", it, alpha, err, p.lens)
		}
		for s := range count {
			if count[s] != 0 {
				if got := d.br.decode(&h); int(got) != s {
					t.Fatalf("iter %d alpha %d: decoded %d want %d lens %v", it, alpha, got, s, p.lens)
				}
			}
		}
	}
}
