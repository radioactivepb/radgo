package vt

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/image/sixel"
)

// Fuzz targets for the image decoders and the kitty graphics command
// parser. Each must not panic and must keep images within their limits.

// fuzzImageBytes is the image budget the fuzz targets give a screen: small,
// so short inputs can reach it (a 128 x 128 image).
const fuzzImageBytes = 64 << 10

// checkImageBytes fails if s keeps more than limit bytes of pixels, or the
// count it keeps disagrees with its images.
func checkImageBytes(t *testing.T, s *Screen, limit int) {
	t.Helper()
	n := 0
	for _, im := range s.gfx.images {
		n += im.size()
	}
	if n != s.gfx.bytes || n > limit {
		t.Fatalf("images: %d bytes counted, %d held, limit %d", s.gfx.bytes, n, limit)
	}
	checkImageCounts(t, s)
}

func FuzzSixel(f *testing.F) {
	f.Add([]byte("#0;2;100;0;0#0~~~~$-#1;2;0;100;0!10~"))
	f.Add([]byte("\"1;1;20;20#3!20~-!20~"))
	f.Add([]byte("!999999999~"))
	f.Add([]byte("#255;1;360;50;100~"))
	f.Fuzz(func(t *testing.T, data []byte) {
		const limit = fuzzImageBytes
		img := sixel.DecodeOptions(data, &sixel.Options{MaxSide: maxImageSide, MaxPixels: limit / 4})
		if img == nil {
			return
		}
		b := img.Bounds()
		if b.Dx() < 0 || b.Dy() < 0 || b.Dx()*b.Dy()*4 > limit {
			t.Fatalf("sixel image %v is over the limit", b)
		}
		if len(img.Pix) < b.Dx()*b.Dy()*4 {
			t.Fatalf("pixels %d for %v", len(img.Pix), b)
		}
	})
}

func FuzzKittyCommand(f *testing.F) {
	for _, s := range []string{
		"a=T,f=24,s=1,v=1", "a=t,f=100,i=7,m=1", "a=p,i=7,x=1,y=2,w=3,h=4,c=5,r=6,X=1,Y=2,z=-1,C=1",
		"a=d,d=I,i=7", "a=q,i=1,t=f", "=,,==,a", "s=-1,v=999999999999",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, ctrl string) {
		if c := parseKitty(ctrl); c == nil {
			t.Fatal("nil command")
		}
	})
}

// FuzzKittyAPC feeds whole APC graphics commands (control data and
// payload) to a screen, so transmission, chunking, placement and deletion
// all see random input.
func FuzzKittyAPC(f *testing.F) {
	f.Add("a=T,f=24,s=1,v=1", "AAAA")
	f.Add("a=T,f=32,s=2,v=2,i=3", "AAAAAAAAAAAAAAAAAAAAAA==")
	f.Add("a=t,f=100,i=9,m=1", "iVBORw0KGgo=")
	f.Add("a=p,i=9,c=4,r=2", "")
	f.Add("a=d,d=a", "")
	f.Add("a=T,t=f", "L2V0Yy9wYXNzd2Q=")
	f.Add("a=T,f=24,s=100000,v=100000", "AAAA")
	f.Fuzz(func(t *testing.T, ctrl, payload string) {
		s := NewScreen(20, 10, &Options{OnReply: func([]byte) {}, MaxImageBytes: fuzzImageBytes})
		s.SetCellPixels(8, 16)
		feed(s, "\x1b_G"+ctrl+";"+payload+"\x1b\\")
		// A second chunk and a placement of whatever id was used.
		feed(s, "\x1b_Gm=0;"+payload+"\x1b\\\x1b_Ga=p\x1b\\")
		checkImageBytes(t, s, fuzzImageBytes)
		for _, v := range s.Images(0) {
			if v.Image == nil {
				t.Fatal("placement without an image")
			}
		}
	})
}
