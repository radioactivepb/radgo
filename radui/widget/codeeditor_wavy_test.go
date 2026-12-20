package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// sparseWavy marks one 4-byte word wavy every gap bytes of a line.
type sparseWavy struct {
	copyStyler
	gap int
}

func (s *sparseWavy) StyleLine(i int, line string) []TextStyle {
	var st []TextStyle
	for at := 0; at+4 <= len(line); at += s.gap {
		st = append(st, TextStyle{Start: at, End: at + 4, Wavy: gfx.RGB(220, 0, 0)})
	}
	return st
}

// Radui-go issue #172: drawLong found the x of every wavy mark of a
// long line before culling, laying out again each chunk holding a mark
// whose layout had been dropped, and rebuilding a chunk's caret table
// per mark. A paint now places only the marks of the chunks it draws.
func TestCodeEditorLongLineWavyCulled(t *testing.T) {
	const n = 160 * 4096 // more chunks than keep a layout once laid out
	c, r, _ := newTestCode(t, longLine(n))
	c.SetStyler(&sparseWavy{gap: 1500})
	row := c.row(0)
	if len(row.pieces) <= 2*codeLaidMax+8 {
		t.Fatalf("row has %d chunks, want more than %d", len(row.pieces), 2*codeLaidMax+8)
	}
	lays, drawn := c.chunkLays, c.chunksDrawn
	r.Frame()
	drawn = c.chunksDrawn - drawn
	if got := c.chunkLays - lays; got > drawn+2 {
		t.Errorf("a paint drawing %d chunks laid out %d", drawn, got)
	}
	if c.marksPlaced > 2*(drawn+2)*(4096/1500+1) {
		t.Errorf("a paint drawing %d chunks placed %d mark offsets of %d marks", drawn, c.marksPlaced, len(row.marks))
	}
}
