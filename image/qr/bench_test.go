package qr

import (
	"image"
	_ "image/png"
	"os"
	"testing"
)

func BenchmarkDecodePhoto(b *testing.B) {
	f, err := os.Open("testdata/zxing/q3-13.png")
	if err != nil {
		b.Fatal(err)
	}
	img, _, _ := image.Decode(f)
	f.Close()
	for b.Loop() {
		if _, err := Decode(img); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncode(b *testing.B) {
	for b.Loop() {
		Encode("https://example.com/a/fairly/long/url?with=parameters&and=more", M)
	}
}
