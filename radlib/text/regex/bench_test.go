package regex

import (
	"strings"
	"testing"
)

func BenchmarkCompileRGI(b *testing.B) {
	for i := 0; i < b.N; i++ {
		MustCompile(`\p{RGI_Emoji}`, "v")
	}
}
func BenchmarkCompileRGIi(b *testing.B) {
	for i := 0; i < b.N; i++ {
		MustCompile(`[\p{RGI_Emoji}--\q{a}]`, "iv")
	}
}
func BenchmarkCompileLu(b *testing.B) {
	for i := 0; i < b.N; i++ {
		MustCompile(`\p{L}`, "iu")
	}
}

func BenchmarkMatch(b *testing.B) {
	in := ""
	for len(in) < 100000 {
		in += "The quick brown fox jumps over the lazy dog 12345 foo@example.com "
	}
	for _, c := range [][2]string{{`\p{RGI_Emoji}`, "v"}, {`[a-z0-9.]+@[a-z]+\.com`, ""}, {`(\w+)\s+\1`, ""}, {`zzz`, ""}, {`\bfox\b`, "i"}} {
		re := MustCompile(c[0], c[1])
		b.Run(c[0], func(b *testing.B) {
			b.SetBytes(int64(len(in)))
			for i := 0; i < b.N; i++ {
				re.FindAllStringSubmatchIndex(in, -1)
			}
		})
	}
}

// Compile benchmarks for large classes and repeated properties (security
// R2, TASKS L30).
func BenchmarkCompileLargeClass(b *testing.B) {
	pat := "[" + string(shuffledCJK(100000)) + "]" // about 300 KB
	for i := 0; i < b.N; i++ {
		MustCompile(pat, "u")
	}
}

func BenchmarkCompileLargeQ(b *testing.B) {
	rs := shuffledCJK(66000)
	var q strings.Builder
	q.WriteString(`[\q{`)
	for i := 0; i+1 < len(rs); i += 2 {
		if i > 0 {
			q.WriteByte('|')
		}
		q.WriteRune(rs[i])
		q.WriteRune(rs[i+1])
	}
	q.WriteString("}]")
	pat := q.String() // about 200 KB
	for i := 0; i < b.N; i++ {
		MustCompile(pat, "v")
	}
}

func BenchmarkCompileRepeatedPropertyIU(b *testing.B) {
	pat := strings.Repeat(`\p{L}`, 20000)
	for i := 0; i < b.N; i++ {
		MustCompile(pat, "iu")
	}
}
