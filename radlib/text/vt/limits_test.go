package vt

import (
	"strconv"
	"strings"
	"testing"
)

// Hostile output must not grow memory or work without bound.

func TestIntermediatesBounded(t *testing.T) {
	s, rep := newTest(20, 5)
	feed(s, "\x1b["+strings.Repeat(" ", 1<<16)+"6n")
	if n := cap(s.parser.inter); n > 2*maxInter {
		t.Errorf("CSI intermediates hold %d bytes", n)
	}
	if len(*rep) != 0 {
		t.Errorf("an over-long sequence was answered: %q", *rep)
	}
	feed(s, "\x1b"+strings.Repeat("(", 1<<16)+"B")
	if n := cap(s.parser.inter); n > 2*maxInter {
		t.Errorf("ESC intermediates hold %d bytes", n)
	}
	// A normal sequence still works afterwards.
	feed(s, "\x1b[6n")
	if got := string(*rep); got != "\x1b[1;1R" {
		t.Errorf("DSR after the long ones: %q", got)
	}
}

func TestOversizedDCSDropped(t *testing.T) {
	s, rep := newTest(20, 5)
	// A query whose string is past maxStr is dropped, not answered cut off.
	s.parser.str = make([]byte, 0, 16)
	feed(s, "\x1bP$q")
	s.parser.str = append(s.parser.str, make([]byte, maxStr)...)
	feed(s, "m\x1b\\")
	if len(*rep) != 0 {
		t.Errorf("oversized DCS answered: %q", *rep)
	}
	feed(s, "\x1bP$qm\x1b\\")
	if len(*rep) == 0 {
		t.Error("the next DCS was not answered")
	}
}

func TestKittyHugePlacementRefused(t *testing.T) {
	for _, ctrl := range []string{"r=2000000000", "c=2000000000", "r=1001", "c=99999999999999999999", "r=-5,c=-5,X=-9,Y=99999"} {
		s, rep := newGfxScreen(20, 10)
		feed(s, "\x1b_Ga=T,f=24,s=1,v=1,i=1,"+ctrl+";AAAA\x1b\\")
		if s.hist.total > maxPlaceCells {
			t.Errorf("%s: scrolled %d lines", ctrl, s.hist.total)
		}
		for _, v := range s.Images(0) {
			if v.Cols > maxPlaceCells || v.Rows > maxPlaceCells || v.W < 0 || v.H < 0 {
				t.Errorf("%s: placement %+v", ctrl, *v.Placement)
			}
		}
		_ = rep
	}
}

func TestKittyCountsBounded(t *testing.T) {
	s, _ := newGfxScreen(20, 10)
	var b strings.Builder
	for i := 1; i <= maxImages+100; i++ {
		b.WriteString("\x1b_Ga=t,f=24,s=1,v=1,q=2,i=" + strconv.Itoa(i) + ";AAAA\x1b\\")
	}
	feed(s, b.String())
	if n := len(s.gfx.images); n > maxImages {
		t.Errorf("%d images kept", n)
	}
	if s.gfx.images[maxImages+100] == nil {
		t.Error("the newest image was dropped")
	}
	b.Reset()
	for range maxPlacements + 100 {
		b.WriteString("\x1b_Ga=p,i=5000,C=1,q=2\x1b\\")
		b.WriteString("\x1b_Ga=p,i=5000,U=1,q=2,p=" + "1" + "\x1b\\")
	}
	feed(s, "\x1b[?1049h"+b.String())
	if n := len(s.gfx.placements); n > maxPlacements {
		t.Errorf("%d placements kept", n)
	}
	if n := len(s.gfx.virtual); n > maxPlacements {
		t.Errorf("%d virtual placements kept", n)
	}
}

func TestMaxImageBytesOption(t *testing.T) {
	s := NewScreen(20, 10, &Options{MaxImageBytes: 100})
	for i := 1; i <= 10; i++ {
		feed(s, "\x1b_Ga=t,f=24,s=2,v=2,q=2,i="+strconv.Itoa(i)+";AAAAAAAAAAAAAAAA\x1b\\")
	}
	if s.gfx.bytes > 100 {
		t.Errorf("%d bytes of images, limit 100", s.gfx.bytes)
	}
}

func TestSetCellPixelsClamped(t *testing.T) {
	s, _ := newTest(5, 5)
	s.SetCellPixels(1<<30, -4)
	if s.cellW != maxCellPixels || s.cellH != 1 {
		t.Errorf("cell %dx%d", s.cellW, s.cellH)
	}
}
