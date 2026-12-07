package regex

import "testing"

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
