package hyphen_test

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/text/hyphen/patterns"
)

func BenchmarkHyphenate(b *testing.B) {
	d, err := patterns.Open("de")
	if err != nil {
		b.Fatal(err)
	}
	words := []string{"Silbentrennung", "Donaudampfschifffahrtsgesellschaft", "Haus", "Programmiersprache"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		d.Hyphenate(words[i%len(words)])
	}
}
