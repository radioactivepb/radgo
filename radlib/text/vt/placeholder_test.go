package vt

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
)

// ph returns a placeholder with marks for row, col and, when msb >= 0,
// the top byte of the image id; a negative row or col leaves it out.
func ph(row, col, msb int) string {
	s := string(rune(PlaceholderRune))
	for _, v := range []int{row, col, msb} {
		if v < 0 {
			break
		}
		s += string(placeholderMarks[v])
	}
	return s
}

func TestPlaceholderMarksTable(t *testing.T) {
	m := placeholderMarks
	if len(m) != 297 || m[0] != 0x305 || m[1] != 0x30D || m[len(m)-1] != 0x1D244 {
		t.Fatalf("table: %d marks, %U %U .. %U", len(m), m[0], m[1], m[len(m)-1])
	}
	for _, r := range m {
		if !isMark(r) {
			t.Errorf("%U does not join the character before it", r)
		}
	}
}

func TestKittyPlaceholders(t *testing.T) {
	s, rep := newGfxScreen(20, 6)
	// A 30x40 image, shown in a 3x2 grid of cells, placement 5.
	s.Write([]byte("\x1b_Ga=T,f=100,i=42,p=5,U=1,c=3,r=2,q=2;" + pngB64(t, 30, 40, color.RGBA{0, 255, 0, 255}) + "\x1b\\"))
	if len(*rep) != 0 {
		t.Fatalf("reply %q", *rep)
	}
	if len(s.Images(0)) != 0 {
		t.Fatal("a virtual placement was drawn where it was made")
	}
	if x, y := s.Cursor(); x != 0 || y != 0 {
		t.Fatalf("virtual placement moved the cursor to %d,%d", x, y)
	}
	// Row 0: marks on the first cell only; row 1: marks on every cell.
	// The image id is in the text colour, the placement id in the
	// underline colour.
	s.Write([]byte("\x1b[38;5;42m\x1b[58;5;5m" + ph(0, 0, -1) + ph(-1, -1, -1) + ph(-1, -1, -1) + "x\r\n"))
	s.Write([]byte(" " + ph(1, 0, -1) + ph(1, 1, -1) + ph(1, 2, -1) + "\x1b[m\r\n"))

	got := func(y int) string {
		var b strings.Builder
		for _, v := range s.Placeholders(s.ViewLine(y, 0)) {
			fmt.Fprintf(&b, "%d:%d,%d ", v.Col, v.PR, v.PC)
			if v.P.Image.ID != 42 || v.P.ID != 5 {
				t.Errorf("row %d col %d shows image %d placement %d", y, v.Col, v.P.Image.ID, v.P.ID)
			}
		}
		return b.String()
	}
	if g := got(0); g != "0:0,0 1:0,1 2:0,2 " {
		t.Errorf("row 0: %q", g)
	}
	if g := got(1); g != "1:1,0 2:1,1 3:1,2 " {
		t.Errorf("row 1: %q", g)
	}
	p := s.gfx.virtual[0]
	if p.Cols != 3 || p.Rows != 2 {
		t.Errorf("grid %dx%d", p.Cols, p.Rows)
	}
	// Fit 30x40 in 3x2 cells of 10x20 (30x40): exactly, no offset.
	if w, h, x, y := FitPlaceholder(p, 10, 20); w != 30 || h != 40 || x != 0 || y != 0 {
		t.Errorf("fit %d %d %d %d", w, h, x, y)
	}
	// Twice as wide cells: height bound, centred across.
	if w, h, x, y := FitPlaceholder(p, 20, 20); w != 30 || h != 40 || x != 15 || y != 0 {
		t.Errorf("wide fit %d %d %d %d", w, h, x, y)
	}

	// Outside the grid, another placement id, another image: nothing.
	s.Write([]byte("\x1b[38;5;42m\x1b[58;5;5m" + ph(2, 0, -1) + "\x1b[58;5;6m" + ph(0, 0, -1) + "\x1b[38;5;43m\x1b[59m" + ph(0, 0, -1) + "\x1b[m"))
	if g := got(2); g != "" {
		t.Errorf("row 2: %q", g)
	}

	// Deleting the placement leaves the placeholders blank.
	s.Write([]byte("\x1b_Ga=d,d=i,i=42,p=5,q=2\x1b\\"))
	if g := got(0); g != "" {
		t.Errorf("after delete: %q", g)
	}
}

// A true colour image id, its top byte in the third mark, and a
// placeholder without a placement id showing any placement of the image.
func TestKittyPlaceholderRGBAndMSB(t *testing.T) {
	s, _ := newGfxScreen(20, 4)
	id := 3<<24 | 0x010203
	s.Write([]byte(fmt.Sprintf("\x1b_Ga=T,f=100,i=%d,U=1,q=2;%s\x1b\\", id, pngB64(t, 20, 20, color.RGBA{0, 0, 255, 255}))))
	p := s.gfx.virtual[0]
	if p.Cols != 2 || p.Rows != 1 {
		t.Fatalf("grid from the image size: %dx%d", p.Cols, p.Rows)
	}
	s.Write([]byte("\x1b[38;2;1;2;3m" + ph(0, 0, 3) + ph(-1, -1, -1) + "\x1b[m"))
	v := s.Placeholders(s.ViewLine(0, 0))
	if len(v) != 2 || v[0].P != p || v[1].PC != 1 {
		t.Fatalf("placeholders %+v", v)
	}
	// Without the top byte the id is another image's.
	s.Write([]byte("\r\n\x1b[38;2;1;2;3m" + ph(0, 0, -1) + "\x1b[m"))
	if v := s.Placeholders(s.ViewLine(1, 0)); len(v) != 0 {
		t.Fatalf("matched without the top byte: %+v", v)
	}
}
