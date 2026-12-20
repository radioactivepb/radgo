package icc

import (
	"image"
	"slices"
	"sync"
	"testing"
)

// TestTransformConcurrent shares one fresh Transform (documented safe for
// concurrent use; its 8-bit, 16-bit, grid and one-channel tables are built
// lazily on first use) between goroutines that start at once, each using a
// different entry point first: Bytes, Words, Float and Image. Image on a
// picture of 2^16 pixels or more also splits its rows over worker
// goroutines inside the call. Results must equal a Transform used from one
// goroutine.
func TestTransformConcurrent(t *testing.T) {
	cases := []struct{ src, dst string }{
		{"", "DisplayP3-v4.icc"},                 // sRGB to P3: matrix middle
		{"CGATS001Compat-v2-micro.icc", ""},      // CMYK to sRGB: grid
		{"sGrey-v4.icc", ""},                     // one channel: lut1
		{"ProPhoto-v4.icc", "sRGB-v2-micro.icc"}, // two files
	}
	prof := func(name string) *Profile {
		if name == "" {
			return SRGB()
		}
		return loadTest(t, name)
	}
	for _, c := range cases {
		t.Run(c.src+"->"+c.dst, func(t *testing.T) {
			src, dst := prof(c.src), prof(c.dst)
			mk := func() *Transform {
				tr, err := NewTransform(src, dst, Perceptual, 0)
				if err != nil {
					t.Fatal(err)
				}
				return tr
			}
			seq := mk()
			nIn, nOut := seq.SrcChannels(), seq.DstChannels()

			const px = 4096
			in8 := make([]byte, px*nIn)
			in16 := make([]uint16, px*nIn)
			inF := make([]float64, px*nIn)
			for i := range in8 {
				in8[i] = byte(i * 37)
				in16[i] = uint16(i * 4099)
				inF[i] = float64(i%101) / 100
			}
			want8 := make([]byte, px*nOut)
			want16 := make([]uint16, px*nOut)
			wantF := make([]float64, px*nOut)
			seq.Bytes(want8, in8)
			seq.Words(want16, in16)
			seq.Float(wantF, inF)
			img := testImage(nIn, 300, 300) // 90,000 pixels: Image uses workers
			wantImg, err := seq.Image(img)
			if err != nil {
				t.Fatal(err)
			}

			tr := mk()
			start := make(chan struct{})
			var wg sync.WaitGroup
			for g := 0; g < 8; g++ {
				wg.Add(1)
				go func(g int) {
					defer wg.Done()
					<-start
					for k := 0; k < 4; k++ {
						switch (g + k) % 4 {
						case 0:
							out := make([]byte, len(want8))
							tr.Bytes(out, in8)
							if !slices.Equal(out, want8) {
								t.Errorf("goroutine %d: Bytes differ", g)
							}
						case 1:
							out := make([]uint16, len(want16))
							tr.Words(out, in16)
							if !slices.Equal(out, want16) {
								t.Errorf("goroutine %d: Words differ", g)
							}
						case 2:
							out := make([]float64, len(wantF))
							tr.Float(out, inF)
							if !slices.Equal(out, wantF) {
								t.Errorf("goroutine %d: Float differs", g)
							}
						case 3:
							got, err := tr.Image(img)
							if err != nil || !sameImage(got, wantImg) {
								t.Errorf("goroutine %d: Image differs (err %v)", g, err)
							}
						}
					}
				}(g)
			}
			close(start)
			wg.Wait()
		})
	}
}

// testImage returns a w×h picture in the colour model Image accepts for
// n source channels.
func testImage(n, w, h int) image.Image {
	r := image.Rect(0, 0, w, h)
	switch n {
	case 1:
		m := image.NewGray(r)
		for i := range m.Pix {
			m.Pix[i] = byte(i * 7)
		}
		return m
	case 4:
		m := image.NewCMYK(r)
		for i := range m.Pix {
			m.Pix[i] = byte(i * 13)
		}
		return m
	}
	m := image.NewNRGBA(r)
	for i := range m.Pix {
		m.Pix[i] = byte(i * 11)
		if i%4 == 3 {
			m.Pix[i] = 255
		}
	}
	return m
}

func sameImage(a, b image.Image) bool {
	switch a := a.(type) {
	case *image.NRGBA:
		b, ok := b.(*image.NRGBA)
		return ok && slices.Equal(a.Pix, b.Pix)
	case *image.Gray:
		b, ok := b.(*image.Gray)
		return ok && slices.Equal(a.Pix, b.Pix)
	case *image.CMYK:
		b, ok := b.(*image.CMYK)
		return ok && slices.Equal(a.Pix, b.Pix)
	}
	return false
}
