package fts

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// benchIndex builds n documents of about 300 words from a Zipf-like
// vocabulary of 50,000 words.
func benchIndex(n int) (*Index, []string) {
	r := rand.New(rand.NewSource(1))
	vocab := make([]string, 50000)
	for i := range vocab {
		vocab[i] = fmt.Sprintf("w%dx%c", i, 'a'+i%26)
	}
	z := rand.NewZipf(r, 1.1, 1, uint64(len(vocab)-1))
	ix := New(nil)
	var b strings.Builder
	for d := 0; d < n; d++ {
		b.Reset()
		for w := 0; w < 300; w++ {
			b.WriteString(vocab[z.Uint64()])
			b.WriteByte(' ')
		}
		ix.Add(fmt.Sprint(d), Field{"title", vocab[z.Uint64()] + " " + vocab[z.Uint64()]}, Field{"body", b.String()})
	}
	return ix, vocab
}

func BenchmarkAdd(b *testing.B) {
	for b.Loop() {
		benchIndex(1000)
	}
}

func BenchmarkSearch(b *testing.B) {
	ix, vocab := benchIndex(10000)
	queries := []string{vocab[3], vocab[100] + " " + vocab[7], `"` + vocab[0] + " " + vocab[1] + `"`, "w12*", vocab[500] + "~", vocab[2] + " OR " + vocab[9000]}
	for _, q := range queries {
		pq := ParseQuery(q)
		b.Run(q, func(b *testing.B) {
			for b.Loop() {
				ix.Search(pq, &SearchOptions{Limit: 20})
			}
		})
	}
}

// BenchmarkSearchRepeated searches for one word repeated 500 times.
func BenchmarkSearchRepeated(b *testing.B) {
	ix, vocab := benchIndex(10000)
	q := ParseQuery(strings.Repeat(vocab[0]+" ", 500))
	for b.Loop() {
		ix.Search(q, &SearchOptions{Limit: 20})
	}
}
