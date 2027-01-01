package fts

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func windowIndex(n int) *Index {
	ix := New(nil)
	for i := range n {
		ix.Add(strconv.Itoa(i), Field{Name: "body", Text: strings.Repeat("editor ", 1+i%7) + "file"})
	}
	return ix
}

func BenchmarkFirstPage(b *testing.B) {
	ix := windowIndex(10000)
	q := ParseQuery("editor")
	b.ReportAllocs()
	for b.Loop() {
		ix.Search(q, &SearchOptions{Limit: 20})
	}
}

func TestPageOrder(t *testing.T) {
	ix := windowIndex(400)
	for _, term := range []string{"editor", "file", "edit*", "editor OR file"} {
		q := ParseQuery(term)
		all := ix.Search(q, nil)
		for _, offset := range []int{0, 1, 10, 100, 398, 410} {
			for _, limit := range []int{1, 2, 17, 54, 64, 65, 99, 100, 1000, int(^uint(0) >> 1)} {
				got := ix.Search(q, &SearchOptions{Offset: offset, Limit: limit})
				want := all[min(len(all), offset):]
				want = want[:min(limit, len(want))]
				if !slices.Equal(got, want) {
					t.Fatalf("%s offset=%d limit=%d", term, offset, limit)
				}
			}
		}
	}
}
