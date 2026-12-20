package icc

import "testing"

func benchBytes(b *testing.B, src, dst string) {
	tr, err := NewTransform(loadTest(b, src), loadTest(b, dst), Perceptual, 0)
	if err != nil {
		b.Fatal(err)
	}
	const n = 1 << 16
	in := make([]byte, n*tr.SrcChannels())
	for i := range in {
		in[i] = byte(i * 7)
	}
	out := make([]byte, n*tr.DstChannels())
	tr.Bytes(out, in)
	b.SetBytes(n)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tr.Bytes(out, in)
	}
}

func BenchmarkMatrixShaper(b *testing.B) { benchBytes(b, "DisplayP3-v4.icc", "srgb") }
func BenchmarkCMYK(b *testing.B)         { benchBytes(b, "CGATS001Compat-v2-micro.icc", "srgb") }
func BenchmarkGrey(b *testing.B)         { benchBytes(b, "sGrey-v4.icc", "srgb") }

func BenchmarkNewTransform(b *testing.B) {
	p := loadTest(b, "CGATS001Compat-v2-micro.icc")
	for i := 0; i < b.N; i++ {
		NewTransform(p, SRGB(), Perceptual, 0)
	}
}
