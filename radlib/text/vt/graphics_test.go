package vt

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func pngB64(t *testing.T, w, h int, c color.Color) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func newGfxScreen(cols, rows int) (*Screen, *[]byte) {
	var replies []byte
	s := NewScreen(cols, rows, &Options{OnReply: func(b []byte) { replies = append(replies, b...) }})
	s.SetCellPixels(10, 20)
	return s, &replies
}

func TestKittyTransmitAndDisplayPNG(t *testing.T) {
	s, rep := newGfxScreen(20, 10)
	s.Write([]byte("ab\x1b_Ga=T,f=100,i=7;" + pngB64(t, 25, 30, color.RGBA{255, 0, 0, 255}) + "\x1b\\"))
	if got := string(*rep); got != "\x1b_Gi=7;OK\x1b\\" {
		t.Fatalf("reply %q", got)
	}
	v := s.Images(0)
	if len(v) != 1 {
		t.Fatalf("%d placements", len(v))
	}
	p := v[0]
	if p.Col != 2 || p.Row != 0 || p.Cols != 3 || p.Rows != 2 || p.W != 25 || p.H != 30 {
		t.Fatalf("placement %+v row %d", *p.Placement, p.Row)
	}
	// Cursor: down rows-1, right by cols.
	if x, y := s.Cursor(); x != 5 || y != 1 {
		t.Fatalf("cursor %d,%d", x, y)
	}
	if px := p.Image.Pix.RGBAAt(0, 0); px.R != 255 || px.A != 255 {
		t.Fatalf("pixel %v", px)
	}
}

func TestKittyChunkedRawAndPut(t *testing.T) {
	s, rep := newGfxScreen(20, 10)
	raw := make([]byte, 4*4*4)
	for i := 0; i < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = 0, 0, 255, 128
	}
	enc := base64.StdEncoding.EncodeToString(raw)
	s.Write([]byte("\x1b_Ga=t,f=32,s=4,v=4,i=3,m=1;" + enc[:20] + "\x1b\\"))
	s.Write([]byte("\x1b_Gm=1;" + enc[20:40] + "\x1b\\"))
	s.Write([]byte("\x1b_Gm=0;" + enc[40:] + "\x1b\\"))
	if len(s.Images(0)) != 0 {
		t.Fatal("transmit alone shouldn't place")
	}
	s.Write([]byte("\x1b[3;5H\x1b_Ga=p,i=3,c=2,r=1,C=1,q=1\x1b\\"))
	v := s.Images(0)
	if len(v) != 1 || v[0].Col != 4 || v[0].Row != 2 || v[0].W != 20 || v[0].H != 20 {
		t.Fatalf("placements %+v", v)
	}
	if x, y := s.Cursor(); x != 4 || y != 2 {
		t.Fatalf("C=1 moved the cursor to %d,%d", x, y)
	}
	// Premultiplied: blue 255 at alpha 128 -> 128.
	if px := v[0].Image.Pix.RGBAAt(1, 1); px.B != 128 || px.A != 128 {
		t.Fatalf("pixel %v", px)
	}
	if strings.Contains(string(*rep), "p=") || !strings.HasPrefix(string(*rep), "\x1b_Gi=3;OK") {
		t.Fatalf("replies %q", *rep)
	}
	s.Write([]byte("\x1b_Ga=d,d=I,i=3\x1b\\"))
	if len(s.Images(0)) != 0 || len(s.gfx.images) != 0 {
		t.Fatal("delete didn't free the image")
	}
}

func TestKittyErrors(t *testing.T) {
	s, rep := newGfxScreen(20, 10)
	s.Write([]byte("\x1b_Ga=p,i=99\x1b\\"))
	if !strings.Contains(string(*rep), "ENOENT") {
		t.Fatalf("reply %q", *rep)
	}
	*rep = nil
	s.Write([]byte("\x1b_Ga=q,i=1,s=1,v=1,f=24;AAAA\x1b\\"))
	if string(*rep) != "\x1b_Gi=1;OK\x1b\\" {
		t.Fatalf("query reply %q", *rep)
	}
	if len(s.gfx.images) != 0 {
		t.Fatal("query stored an image")
	}
}

func TestImagesScrollWithText(t *testing.T) {
	s, _ := newGfxScreen(10, 5)
	s.SetScrollback(100)
	s.Write([]byte("\x1b_Ga=T,f=100;" + pngB64(t, 10, 20, color.White) + "\x1b\\"))
	s.Write([]byte("\r\n1\r\n2\r\n3\r\n4\r\n5\r\n6"))
	if v := s.Images(0); len(v) != 0 {
		t.Fatalf("image still visible at row %d", v[0].Row)
	}
	if v := s.Images(2); len(v) != 1 || v[0].Row != 0 {
		t.Fatalf("scrolled view: %+v", v)
	}
	// Clearing the screen keeps history images; ED 3 drops them.
	s.Write([]byte("\x1b[2J"))
	if len(s.Images(3)) != 1 {
		t.Fatal("ED 2 removed a history image")
	}
	s.Write([]byte("\x1b[3J"))
	if len(s.Images(3)) != 0 {
		t.Fatal("ED 3 kept a history image")
	}
}

func TestImagesInScrollRegion(t *testing.T) {
	s, _ := newGfxScreen(10, 6)
	s.Write([]byte("\x1b[?1049h\x1b[2;5r\x1b[3;1H"))
	s.Write([]byte("\x1b_Ga=T,f=100,C=1;" + pngB64(t, 10, 20, color.White) + "\x1b\\"))
	s.Write([]byte("\x1b[5;1H\n")) // scroll the region up one line
	if v := s.Images(0); len(v) != 1 || v[0].Row != 1 {
		t.Fatalf("after scroll: %+v", v)
	}
	s.Write([]byte("\n"))
	if v := s.Images(0); len(v) != 0 {
		t.Fatalf("image should have scrolled out of the region: %+v", v)
	}
	s.Write([]byte("\x1b_Ga=T,f=100;" + pngB64(t, 10, 20, color.White) + "\x1b\\\x1b[?1049l"))
	if v := s.Images(0); len(v) != 0 {
		t.Fatal("alt screen image visible on the primary screen")
	}
}

func TestSixel(t *testing.T) {
	s, rep := newGfxScreen(20, 10)
	// 2 colours, a 12x12 image: red top band, green bottom band.
	s.Write([]byte("\x1b[c"))
	if !strings.Contains(string(*rep), ";4;") {
		t.Fatalf("DA doesn't advertise sixel: %q", *rep)
	}
	s.Write([]byte("\x1bPq\"1;1;12;12#1;2;100;0;0#2;2;0;100;0#1!12~-#2!12~\x1b\\"))
	v := s.Images(0)
	if len(v) != 1 {
		t.Fatalf("%d placements", len(v))
	}
	img := v[0].Image.Pix
	if img.Bounds().Dx() != 12 || img.Bounds().Dy() != 12 {
		t.Fatalf("size %v", img.Bounds())
	}
	if c := img.RGBAAt(3, 2); c.R != 255 || c.G != 0 {
		t.Fatalf("top %v", c)
	}
	if c := img.RGBAAt(3, 9); c.G != 255 || c.R != 0 {
		t.Fatalf("bottom %v", c)
	}
	if x, y := s.Cursor(); x != 0 || y != 1 {
		t.Fatalf("cursor %d,%d", x, y)
	}
	// Drawing again at the same spot replaces it.
	s.Write([]byte("\x1b[H\x1bPq#1!12~\x1b\\"))
	if n := len(s.gfx.images); n != 1 {
		t.Fatalf("%d images kept", n)
	}
}

func TestPixelSizeReports(t *testing.T) {
	s, rep := newGfxScreen(20, 10)
	s.Write([]byte("\x1b[16t\x1b[14t\x1b[?2;1S"))
	want := "\x1b[6;20;10t\x1b[4;200;200t\x1b[?2;0;200;200S"
	if string(*rep) != want {
		t.Fatalf("got %q want %q", *rep, want)
	}
}

// TestImagesFollowCellSize checks that images stay on their cells when the
// cells change size, with their proportions, and come back to the same size
// after any number of changes.
func TestImagesFollowCellSize(t *testing.T) {
	s, _ := newGfxScreen(40, 20) // cells of 10 by 20
	s.SetCellPixels(10, 20)
	put := func(x, y int, ctl string) {
		fmt.Fprintf(s, "\x1b[%d;%dH\x1b_Ga=T,f=24,s=30,v=40,C=1,%s;%s\x1b\\", y, x, ctl,
			base64.StdEncoding.EncodeToString(make([]byte, 30*40*3)))
	}
	put(1, 1, "i=1")                   // 30 by 40, on 3 by 2 cells
	put(11, 1, "i=2,c=4,r=3")          // fills its cells
	put(21, 1, "i=3,X=5,Y=10,c=4,r=3") // and begins inside the first
	put(1, 11, "i=4,r=4")              // 60 by 80
	want := func(cw, ch int, sizes [4][4]int) {
		t.Helper()
		s.SetCellPixels(cw, ch)
		for i, v := range s.Images(0) {
			if got := [4]int{v.X, v.Y, v.W, v.H}; got != sizes[i] {
				t.Errorf("cells of %d by %d: image %d at %v, want %v", cw, ch, i+1, got, sizes[i])
			}
			if (v.X+v.W+cw-1)/cw > v.Cols || (v.Y+v.H+ch-1)/ch > v.Rows {
				t.Errorf("cells of %d by %d: image %d, %d by %d, leaves its %d by %d cells", cw, ch, i+1, v.W, v.H, v.Cols, v.Rows)
			}
		}
		if !s.Dirty(0) || !s.Dirty(10) {
			t.Errorf("cells of %d by %d: rows not dirty", cw, ch)
		}
		s.ClearDirty()
	}
	first := [4][4]int{{0, 0, 30, 40}, {0, 0, 40, 60}, {5, 10, 35, 50}, {0, 0, 60, 80}}
	want(20, 40, [4][4]int{{0, 0, 60, 80}, {0, 0, 80, 120}, {10, 20, 70, 100}, {0, 0, 120, 160}})
	want(10, 25, [4][4]int{{0, 0, 30, 40}, {0, 0, 40, 75}, {5, 12, 35, 62}, {0, 0, 60, 80}})
	want(7, 13, [4][4]int{{0, 0, 19, 26}, {0, 0, 28, 39}, {3, 6, 24, 32}, {0, 0, 39, 52}})
	want(1, 1, [4][4]int{{0, 0, 1, 2}, {0, 0, 4, 3}, {0, 0, 3, 2}, {0, 0, 3, 4}})
	want(10, 20, first)
}

// TestKittyChunkPadding sends an image in chunks that each are base64 of
// their own, as chafa does, with every length of chunk.
func TestKittyChunkPadding(t *testing.T) {
	want := make([]byte, 7*5*4)
	for i := range want {
		want[i] = byte(i * 3)
		if i%4 == 3 {
			want[i] = 255
		}
	}
	for size := 1; size <= len(want); size++ {
		s, reply := newGfxScreen(20, 10)
		s.Write([]byte("\x1b_Ga=T,i=1,f=32,s=7,v=5,m=1\x1b\\"))
		for p := want; len(p) > 0; {
			n := min(size, len(p))
			s.Write([]byte("\x1b_Gm=1;" + base64.StdEncoding.EncodeToString(p[:n]) + "\x1b\\"))
			p = p[n:]
		}
		s.Write([]byte("\x1b_Gm=0;\x1b\\"))
		if im := s.Images(0); len(im) != 1 || !bytes.Equal(im[0].Image.Pix.Pix, want) {
			t.Fatalf("chunks of %d bytes: %d images, reply %q", size, len(im), *reply)
		}
	}
}
