package vt

import (
	"encoding/base64"
	"fmt"
	"image"
	"strings"
	"testing"
)

// What the public test suites (esctest, vttest and kitty's own tests) have
// shown to be wrong. The wanted results are xterm's or kitty's.

func screenRows(s *Screen) string {
	_, rows := s.Size()
	var out []string
	for y := range rows {
		out = append(out, strings.TrimRight(rowText(s, y), " "))
	}
	return strings.Join(out, "|")
}

// Tab stops belong to the program: a new size leaves them alone.
func TestResizeKeepsTabStops(t *testing.T) {
	stops := func(s *Screen) (out []int) {
		s.Write([]byte("\r"))
		for {
			s.Write([]byte("\t"))
			x, _ := s.Cursor()
			if cols, _ := s.Size(); x == cols-1 {
				return out
			}
			out = append(out, x)
		}
	}
	for _, c := range []struct {
		name, in string
		cols     []int
		want     string
	}{
		{"set", "\x1b[3g\x1b[5G\x1bH", []int{40}, "[4]"},
		{"none", "\x1b[3g", []int{40}, "[]"},
		{"one cleared", "\x1b[9G\x1b[g", []int{40}, "[16 24 32]"},
		{"narrow and wide again", "\x1b[3g\x1b[18G\x1bH", []int{10, 30}, "[17]"},
		{"narrow", "", []int{10}, "[8]"},
		{"only the height", "\x1b[3g\x1b[5G\x1bH", []int{20}, "[4]"},
		{"reset", "\x1b[3g\x1bc", []int{30}, "[8 16 24]"},
		{"DECST8C", "\x1b[3g\x1b[?5W", []int{30}, "[8 16 24]"},
	} {
		s := NewScreen(20, 5, nil)
		s.Write([]byte(c.in))
		for i, cols := range c.cols {
			s.Resize(cols, 6+i)
		}
		if got := fmt.Sprint(stops(s)); got != c.want {
			t.Errorf("%s: tab stops %s, want %s", c.name, got, c.want)
		}
	}
}

// A tab in the last column leaves a pending wrap alone, so that the next
// character doesn't replace the row's last one.
func TestTabKeepsPendingWrap(t *testing.T) {
	for _, in := range []string{"abcdefghij\tx", "abcdefghij\t\tx", "abcdefghij\x1b[Ix"} {
		s := NewScreen(10, 3, nil)
		s.Write([]byte(in))
		if got, want := screenRows(s), "abcdefghij|x|"; got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Mode 47 shows the alternate screen as it was left, 1047 clears it when it is
// left and 1049 when it is entered.
func TestAlternateScreenClears(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"47", "\x1b[?47h\x1b[Halt\x1b[?47l\x1b[?47h", "alt||"},
		{"1047", "\x1b[?1047h\x1b[Halt\x1b[?1047l\x1b[?47h", "||"},
		{"1047 after 47", "\x1b[?47h\x1b[Halt\x1b[?47l\x1b[?1047h", "alt||"},
		{"1049", "\x1b[?47h\x1b[Halt\x1b[?47l\x1b[?1049h", "||"},
		{"the main screen", "\x1b[Hmain\x1b[?47h\x1b[Halt\x1b[?47l", "main||"},
	} {
		s := NewScreen(10, 3, nil)
		s.Write([]byte(c.in))
		if got := screenRows(s); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Images of the alternate screen go when it is cleared.
func TestAlternateScreenImages(t *testing.T) {
	s, _ := newGfxScreen(10, 5)
	s.Write([]byte("\x1b[?47h" + rawImage("i=1", 10, 20) + "\x1b[?47l"))
	if n := len(s.Images(0)); n != 0 {
		t.Errorf("%d images on the main screen", n)
	}
	s.Write([]byte("\x1b[?47h"))
	if n := len(s.Images(0)); n != 1 {
		t.Errorf("%d images after 47", n)
	}
	s.Write([]byte("\x1b[?1049l\x1b[?47h"))
	if n := len(s.Images(0)); n != 0 {
		t.Errorf("%d images after 1049", n)
	}
}

// rawImage is a kitty command that shows an image of w by h pixels.
func rawImage(keys string, w, h int) string {
	return fmt.Sprintf("\x1b_Ga=T,f=24,s=%d,v=%d,%s;%s\x1b\\", w, h, keys, base64.StdEncoding.EncodeToString(make([]byte, 3*w*h)))
}

func placed(s *Screen) string {
	var out []string
	for _, v := range s.Images(0) {
		out = append(out, fmt.Sprintf("%d: row %d+%d y %d h %d src %d-%d", v.Image.ID, v.Row, v.Rows, v.Y, v.H, v.Src.Min.Y, v.Src.Max.Y))
	}
	return strings.Join(out, ", ")
}

// An image that a scroll region moves over its edge is cut there. One that is
// only partly in the region stays.
func TestImageCutByScrollRegion(t *testing.T) {
	const region = "\x1b[2;5r"
	for _, c := range []struct{ name, in, want string }{
		{"up", region + "\x1b[2H" + rawImage("i=1,C=1", 10, 60) + "\x1b[S", "1: row 1+2 y 0 h 40 src 20-60"},
		{"up twice", region + "\x1b[2H" + rawImage("i=1,C=1", 10, 60) + "\x1b[S\x1b[S", "1: row 1+1 y 0 h 20 src 40-60"},
		{"up all", region + "\x1b[2H" + rawImage("i=1,C=1", 10, 60) + "\x1b[3S", ""},
		{"up with an offset", region + "\x1b[2H" + rawImage("i=1,C=1,Y=5", 10, 50) + "\x1b[S", "1: row 1+2 y 0 h 35 src 15-50"},
		{"down", region + "\x1b[3H" + rawImage("i=1,C=1", 10, 60) + "\x1b[T", "1: row 3+2 y 0 h 40 src 0-40"},
		{"down with an offset", region + "\x1b[4H" + rawImage("i=1,C=1,Y=5", 10, 30) + "\x1b[T", "1: row 4+1 y 5 h 15 src 0-15"},
		{"moved in it", region + "\x1b[3H" + rawImage("i=1,C=1", 10, 40) + "\x1b[S", "1: row 1+2 y 0 h 40 src 0-40"},
		{"from above it", region + "\x1b[1H" + rawImage("i=1,C=1", 10, 40) + "\x1b[S", "1: row 0+2 y 0 h 40 src 0-40"},
		{"past its end", region + "\x1b[5H" + rawImage("i=1,C=1", 10, 40) + "\x1b[S", "1: row 4+2 y 0 h 40 src 0-40"},
		{"past the end of one from the top", "\x1b[1;5r\x1b[5H" + rawImage("i=1,C=1", 10, 40) + "\x1b[S", "1: row 4+2 y 0 h 40 src 0-40"},
		{"enlarged, row by row", region + "\x1b[2H" + rawImage("i=1,C=1,c=1,r=4", 1, 2) + "\x1b[S\x1b[S", "1: row 1+2 y 0 h 40 src 1-2"},
		{"placed at the end", region + "\x1b[5H" + rawImage("i=1", 10, 40), "1: row 3+2 y 0 h 40 src 0-40"},
		{"placed at the end from the top", "\x1b[1;5r\x1b[5H" + rawImage("i=1", 10, 40), "1: row 3+2 y 0 h 40 src 0-40"},
		{"placed, too tall", region + "\x1b[4H" + rawImage("i=1", 10, 120), "1: row 1+4 y 0 h 80 src 40-120"},
		{"placed above it, too tall", region + "\x1b[1H" + rawImage("i=1", 10, 120), "1: row 0+6 y 0 h 120 src 0-120"},
		{"placed at the end, alternate screen", "\x1b[?1049h\x1b[1;5r\x1b[5H" + rawImage("i=1", 10, 40), "1: row 3+2 y 0 h 40 src 0-40"},
		{"no region", "\x1b[1H" + rawImage("i=1,C=1", 10, 60) + "\x1b[S", "1: row -1+3 y 0 h 60 src 0-60"},
	} {
		s, _ := newGfxScreen(10, 6)
		s.Write([]byte(c.in))
		if got := placed(s); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// So do sixels, with the line below them.
func TestSixelAtEndOfRegion(t *testing.T) {
	for _, region := range []string{"\x1b[1;5r", "\x1b[2;5r", "\x1b[?1049h\x1b[1;5r"} {
		s, _ := newGfxScreen(10, 6)
		s.Write([]byte(region + "\x1b[5Hab\r\n\x1bP0;1q\"1;1;10;40#1!10~-!10~-!10~-!10~-!10~-!10~-!10~\x1b\\"))
		im := s.Images(0)
		if len(im) != 1 || im[0].Row+im[0].Rows != 4 {
			t.Errorf("%q: %s, want it to end at row 4", region, placed(s))
		}
	}
}

// Images of the alternate screen stay with its text while the main one
// scrolls or gets another size.
func TestHiddenImagesStay(t *testing.T) {
	for _, in := range []string{"\x1b[6H\n", "\x1b[6H" + strings.Repeat("\n", 30)} {
		s, _ := newGfxScreen(10, 6)
		s.Write([]byte("\n\n\n\n\n\n\n\n\x1b[?47h\x1b[3H" + rawImage("i=1,C=1", 10, 40) + "\x1b[?47l" + in))
		s.Resize(5, 6)
		s.Write([]byte("\x1b[?47h"))
		if got, want := placed(s), "1: row 2+2 y 0 h 40 src 0-40"; got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Nor do they move when a shell that draws its prompt again takes rows out of
// the history.
func TestHiddenImageStaysAtRedraw(t *testing.T) {
	s, _ := newGfxScreen(10, 6)
	s.Write([]byte("\x1b[?47h\x1b[3H" + rawImage("i=1,C=1", 10, 20) + "\x1b[?47l\x1b[6H" + strings.Repeat("\n", 5)))
	s.dropHistoryFrom(1, nil)
	s.Write([]byte("\x1b[?47h"))
	if got, want := placed(s), "1: row 2+1 y 0 h 20 src 0-20"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// An image that is off the screen as soon as it is placed is not kept.
func TestSixelGoneAtOnce(t *testing.T) {
	s, _ := newGfxScreen(20, 1)
	s.Write([]byte("\x1b[?1049h" + strings.Repeat("\x1b[H\x1bP0;1q\"1;1;10;18#1!10~-!10~-!10~\x1b\\", 5)))
	if len(s.gfx.placements) != 0 || len(s.gfx.images) != 0 {
		t.Errorf("%d placements and %d images are kept", len(s.gfx.placements), len(s.gfx.images))
	}
}

// Whether an image is partly below the region depends on the screen's height.
func TestImageAfterNewHeight(t *testing.T) {
	s, _ := newGfxScreen(20, 10)
	s.Write([]byte("\x1b[?1049h\x1b[1;5r\x1b[4H" + rawImage("i=1,C=1", 10, 60) + "\x1b[S"))
	s.Resize(20, 5)
	s.Write([]byte("\x1b[S"))
	if got, want := placed(s), "1: row 2+3 y 0 h 60 src 0-60"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// Cells of another size scale what is left of a cut image.
func TestCutImageScales(t *testing.T) {
	s, _ := newGfxScreen(10, 6)
	s.Write([]byte("\x1b[2;5r\x1b[2H" + rawImage("i=1,C=1", 10, 60) + "\x1b[S"))
	s.SetCellPixels(20, 40)
	if got, want := placed(s), "1: row 1+2 y 0 h 80 src 20-60"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// An image that is cut while the cells have another form gets its own back.
func TestCutImageKeepsWidth(t *testing.T) {
	s, _ := newGfxScreen(20, 10)
	s.Write([]byte("\x1b[2;8r\x1b[2H" + rawImage("i=1,C=1", 40, 80)))
	s.SetCellPixels(10, 40)
	s.Write([]byte("\x1b[S"))
	s.SetCellPixels(10, 20)
	im := s.Images(0)
	if len(im) != 1 || im[0].W != 40 || im[0].H <= 0 || im[0].H >= 80 {
		t.Errorf("%s, %d wide; want 40", placed(s), im[0].W)
	}
}

func TestKittyDeleteRange(t *testing.T) {
	three := rawImage("i=1", 10, 20) + rawImage("i=2", 10, 20) + rawImage("i=3", 10, 20)
	for _, c := range []struct {
		del         string
		shown, kept string
	}{
		{"d=r,x=2,y=3", "[1]", "[1 2 3]"},
		{"d=R,x=2,y=3", "[1]", "[1]"},
		{"d=R,y=2", "[3]", "[3]"},
		{"d=r,x=2", "[1 2 3]", "[1 2 3]"},
	} {
		s, _ := newGfxScreen(20, 5)
		s.Write([]byte(three + "\x1b_Ga=d," + c.del + "\x1b\\"))
		shown, kept := []uint32{}, []uint32{}
		for _, v := range s.Images(0) {
			shown = append(shown, v.Image.ID)
		}
		for id := range uint32(4) {
			if s.gfx.images[id] != nil {
				kept = append(kept, id)
			}
		}
		if fmt.Sprint(shown) != c.shown || fmt.Sprint(kept) != c.kept {
			t.Errorf("%s: shows %v and keeps %v, want %s and %s", c.del, shown, kept, c.shown, c.kept)
		}
	}
}

// Ids go up to 4294967295, and images without one are not in any range.
func TestKittyDeleteLargeIDs(t *testing.T) {
	for _, c := range []struct{ del, kept string }{
		{"x=1,y=4294967295", ""},
		{"x=2000000000,y=2000000001", "[1073741824 3000000000]"},
	} {
		s, _ := newGfxScreen(20, 5)
		s.Write([]byte(rawImage("i=1073741824", 10, 20) + rawImage("i=2000000000", 10, 20) + rawImage("i=3000000000", 10, 20) + rawImage("C=1", 10, 20)))
		s.Write([]byte("\x1b_Ga=d,d=R," + c.del + "\x1b\\"))
		var kept []uint32
		for im := s.gfx.oldest; im != nil; im = im.newer {
			if !im.own {
				kept = append(kept, im.ID)
			}
		}
		if own := s.gfx.newest; own == nil || !own.own {
			t.Errorf("%s: the image without an id is gone", c.del)
		}
		if got := fmt.Sprint(kept); got != c.kept && (kept != nil || c.kept != "") {
			t.Errorf("%s keeps %s, want %s", c.del, got, c.kept)
		}
	}
}

// The base64 of a whole image may be cut anywhere.
func TestKittyChunksCutAnywhere(t *testing.T) {
	for _, bpp := range []int{3, 4} {
		for w := 9; w <= 12; w++ {
			pix := make([]byte, bpp*w)
			for i := range pix {
				if pix[i] = byte(i * 77); i%4 == 3 && bpp == 4 {
					pix[i] = 255 // opaque
				}
			}
			all := base64.StdEncoding.EncodeToString(pix)
			for k := 1; k < len(all); k++ {
				parts := []string{all[:k], all[k:]}
				for len(parts[len(parts)-1]) > k {
					last := parts[len(parts)-1]
					parts = append(parts[:len(parts)-1], last[:k], last[k:])
				}
				for _, parts := range [][]string{{all[:k], all[k:]}, parts} {
					s, rep := newGfxScreen(20, 5)
					fmt.Fprintf(s, "\x1b_Gi=1,f=%d,s=%d,v=1,m=1;%s\x1b\\", 8*bpp, w, parts[0])
					for i, part := range parts[1:] {
						more := 1
						if i == len(parts)-2 {
							more = 0
						}
						fmt.Fprintf(s, "\x1b_Gm=%d;%s\x1b\\", more, part)
					}
					if img := s.gfx.images[1]; img == nil || img.Pix.Pix[4*(w-1)] != pix[bpp*(w-1)] {
						t.Errorf("%d bytes in parts of %d: %q", len(pix), k, *rep)
					}
				}
			}
		}
	}
}

// Chunks may be encoded on their own, with and without padding.
func TestKittyChunksWithoutPadding(t *testing.T) {
	pix := make([]byte, 4*3*3)
	for i := range pix {
		pix[i] = byte(i)
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		for _, at := range []int{12, 13, 14} {
			s, rep := newGfxScreen(10, 5)
			fmt.Fprintf(s, "\x1b_Gi=1,f=24,s=4,v=3,m=1;%s\x1b\\\x1b_Gm=0;%s\x1b\\", enc.EncodeToString(pix[:at]), enc.EncodeToString(pix[at:]))
			img := s.gfx.images[1]
			if img == nil {
				t.Errorf("cut at %d: %q", at, *rep)
				continue
			}
			for i, c := range pix {
				if got := img.Pix.Pix[i/3*4+i%3]; got != c {
					t.Errorf("cut at %d: byte %d is %d", at, i, got)
					break
				}
			}
			if img.Pix.Rect != image.Rect(0, 0, 4, 3) {
				t.Errorf("cut at %d: %v", at, img.Pix.Rect)
			}
		}
	}
}

// What the kitty protocol forbids or a Screen can't do is refused with a reason,
// and nothing is shown.
func TestKittyRefused(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"an id and a number", rawImage("i=1,I=2,C=1", 1, 1), "\x1b_Gi=1,I=2;EINVAL:"},
		{"relative to another", "\x1b_Ga=p,i=9,P=1,Q=1,H=2\x1b\\", "\x1b_Gi=9;ENOTSUP:"},
	} {
		s, rep := newGfxScreen(10, 5)
		s.Write([]byte("\x1b_Gi=9,f=24,s=1,v=1;AAAA\x1b\\"))
		*rep = nil
		s.Write([]byte(c.in))
		if !strings.HasPrefix(string(*rep), c.want) || len(s.Images(0)) != 0 {
			t.Errorf("%s: %d images, reply %q, want %q", c.name, len(s.Images(0)), *rep, c.want)
		}
	}
}
