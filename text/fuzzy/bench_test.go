package fuzzy

import (
	"strings"
	"testing"
)

func BenchmarkRank1000(b *testing.B) {
	var names []string
	for i := 0; i < 1000; i++ {
		names = append(names, strings.Repeat("src/internal/foo_bar", 1+i%4)+".go")
	}
	m := mustCompile(b, "fbrgo", nil).NewMatcher()
	b.ReportAllocs()
	for b.Loop() {
		m.Rank(names, &RankOptions{Limit: 20})
	}
}

func BenchmarkWorstCase(b *testing.B) {
	cand := strings.Repeat("ﷺa", DefaultMaxCandidateBytes)
	m := mustCompile(b, strings.Repeat("a", DefaultMaxPatternRunes), &Options{Diacritics: DiacriticsFold}).NewMatcher()
	b.ReportAllocs()
	for b.Loop() {
		m.Match(cand)
	}
}
