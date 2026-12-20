package grammars_test

import (
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
)

func benchFile(b *testing.B, file, lang string) {
	src, err := os.ReadFile(file)
	if err != nil {
		b.Fatal(err)
	}
	r := grammars.New()
	g := r.ForFile("x."+lang, "")
	lines := strings.Split(string(src), "\n")
	g.Tokenize(string(src)) // compile rules
	b.ReportMetric(float64(len(lines)), "lines")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		g.Tokenize(string(src))
	}
	b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N*len(lines)), "µs/line")
}

func BenchmarkTypeScript(b *testing.B) { benchFile(b, "testdata/sample.ts", "ts") }
func BenchmarkGo(b *testing.B)         { benchFile(b, "../testdata/sample.go", "go") }

// BenchmarkLongWord is the reviewer's case: time grew with the square of
// an identifier's length.
func BenchmarkLongWord(b *testing.B) {
	g := grammars.New().ForFile("x.ts", "")
	line := "const " + strings.Repeat("a", 1000) + " = 1;"
	for i := 0; i < b.N; i++ {
		g.TokenizeLine(line, nil)
	}
}
