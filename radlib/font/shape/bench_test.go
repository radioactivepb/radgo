package shape

import (
	"strings"
	"testing"
)

const benchLatin = "The quick brown fox jumps over the lazy dog. Office affluent fjord AVATAR To Wa. "

func BenchmarkShapeLatin(b *testing.B) {
	f := loadTestFont(b)
	s := strings.Repeat(benchLatin, 11) // about 900 characters
	ShapeString(f, s, nil)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	for b.Loop() {
		ShapeString(f, s, nil)
	}
}

func BenchmarkShapeArabic(b *testing.B) {
	f := loadTestFont(b)
	s := strings.Repeat("السلام عليكم ورحمة الله وبركاته لا مَرْحَبًا ", 20)
	ShapeString(f, s, nil)
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	for b.Loop() {
		ShapeString(f, s, nil)
	}
}
