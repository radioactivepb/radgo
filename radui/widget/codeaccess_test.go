package widget

import (
	"testing"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/unicode/segment"
	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
)

func codeAccessNode(t *testing.T, r *Root) *a11y.Node {
	t.Helper()
	tr := r.AccessTree("code")
	for _, n := range tr.Nodes {
		if n.Role == a11y.RoleTextArea {
			return n
		}
	}
	t.Fatal("no text area node")
	return nil
}

// TestCodeEditorAccessBig checks what a CodeEditor gives assistive
// technology for a big file (radui-go issue #115): the text is copied
// once per change, not per update, and a long line in view gives only
// its part in view, not an x per byte of the whole line.
func TestCodeEditorAccessBig(t *testing.T) {
	long := longLine(1 << 20)
	c, r, _ := newTestCode(t, "short line\n"+long+"\nlast")
	n := codeAccessNode(t, r)
	v1 := n.Text.Value
	if v1 != c.Text() {
		t.Fatal("Value is not the text")
	}
	if n2 := codeAccessNode(t, r); unsafe.StringData(n2.Text.Value) != unsafe.StringData(v1) {
		t.Error("the text was copied again with no change to it")
	}
	ls := len("short line\n")
	check := func(what string, wantNear int) {
		t.Helper()
		n := codeAccessNode(t, r)
		var ln *a11y.TextLine
		for i := range n.Text.Lines {
			if l := &n.Text.Lines[i]; l.Start >= ls && l.Start <= ls+len(long) {
				ln = l
			}
		}
		if ln == nil {
			t.Fatalf("%s: the long line is not described", what)
		}
		// The line's offsets are the whole line (AT line reading);
		// only X, from XStart, is clipped to the part in view.
		if ln.Start != ls || ln.End != ls+len(long) {
			t.Fatalf("%s: line [%d, %d), want the whole line [%d, %d)", what, ln.Start, ln.End, ls, ls+len(long))
		}
		xe := ln.XStart + len(ln.X) - 1
		if got := len(ln.X); got > 2000 || ln.XStart < ln.Start || xe > ln.End {
			t.Fatalf("%s: %d x positions from byte %d in [%d, %d)", what, got, ln.XStart, ln.Start, ln.End)
		}
		if ln.XStart > ls+wantNear || xe < ls+wantNear {
			t.Fatalf("%s: bytes [%d, %d] described, want about %d", what, ln.XStart-ls, xe-ls, wantNear)
		}
		for i := 1; i < len(ln.X); i++ {
			if ln.X[i] < ln.X[i-1] {
				t.Fatalf("%s: x goes back at byte %d", what, ln.XStart+i)
			}
		}
		if wr := c.WindowRect(); ln.X[0] > wr.X+c.gutterW()+c.cellW()*2 || ln.X[len(ln.X)-1] < wr.X+wr.W-c.cellW()*2 {
			t.Fatalf("%s: x from %v to %v, view from %v to %v", what, ln.X[0], ln.X[len(ln.X)-1], wr.X+c.gutterW(), wr.X+wr.W)
		}
		if b := ln.Bounds; b.X != ln.X[0] || b.W != ln.X[len(ln.X)-1]-ln.X[0] {
			t.Fatalf("%s: bounds %v", what, b)
		}
	}
	check("at the start", 0)
	c.ScrollTo(gfx.Point{X: c.cellW() * 500000})
	check("scrolled", 500000)
	c.Replace(0, 0, "x")
	if n := codeAccessNode(t, r); n.Text.Value != c.Text() {
		t.Fatal("Value not updated after an edit")
	}
}

// BenchmarkCodeEditorAccessBig builds the accessibility tree of a 10 MB
// file and of a 5 MB line after a repaint (a caret blink) and after a
// keystroke.
func BenchmarkCodeEditorAccessBig(b *testing.B) {
	for _, bc := range bigCases {
		b.Run(bc.name, func(b *testing.B) {
			src := bigInput(bc.name, bc.src)
			c, r, h := newTestCode(b, src)
			c.Select(len(src)/2, len(src)/2)
			benchFrame(b, r, h)
			b.Run("blink", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					c.Invalidate()
					r.AccessTree("code")
				}
			})
			b.Run("keystroke", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					typeText(r, "x")
					r.AccessTree("code")
				}
			})
		})
	}
}

// TestCodeEditorShortCarets checks that carets, which reads a short
// row's caret positions in one pass for Access, gives what caretAt
// gives at every cluster boundary.
func TestCodeEditorShortCarets(t *testing.T) {
	src := "plain ascii\n\tx := 1 // tab\né combining\nمرحبا abc\n👍🏽 emoji  \n"
	c, _, _ := newTestCode(t, src)
	for ln := 0; ln < c.buf.LineCount(); ln++ {
		r := c.row(ln)
		car := r.carets()
		d := 0
		for d <= len(r.lay.Text) {
			if got, want := car(d), r.caretAt(d); got != want {
				t.Fatalf("line %d offset %d: carets %v, caretAt %v", ln, d, got, want)
			}
			if d == len(r.lay.Text) {
				break
			}
			d += max(1, segment.FirstGrapheme(r.lay.Text[d:]))
		}
	}
}
