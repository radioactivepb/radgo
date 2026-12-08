package spell

import (
	"os"
	"testing"
)

func benchDict(b *testing.B, lang string) *Dictionary {
	if os.Getenv("SPELL_BENCH") == "" {
		b.Skip("SPELL_BENCH not set")
	}
	d, err := OpenLang(lang)
	if err != nil {
		b.Skip(err)
	}
	return d
}

func BenchmarkCheckEnUS(b *testing.B) {
	d := benchDict(b, "en_US")
	words := []string{"hello", "world", "dictionaries", "unbelievably", "misspeled", "Washington's"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Check(words[i%len(words)])
	}
}

func BenchmarkSuggestEnUS(b *testing.B) {
	d := benchDict(b, "en_US")
	words := []string{"misspeled", "helo", "recieve", "definately", "acommodate"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Suggest(words[i%len(words)])
	}
}

func BenchmarkLoadEnUS(b *testing.B) {
	benchDict(b, "en_US")
	aff, dic, _ := Find("en_US")
	for i := 0; i < b.N; i++ {
		Open(aff, dic)
	}
}
