package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// A right-to-left text's layout is as wide as the width it may wrap at,
// which is not the width it needs.

func TestTooltipRightToLeftWidth(t *testing.T) {
	r, _ := newTestRoot(t, 800, 400, NewSpacer())
	for _, s := range []string{"Save", "שמור", "حفظ",
		"שמור את כל השינויים במסמך הנוכחי ובכל המסמכים הפתוחים לפני שהחלון נסגר ולפני שהמחשב נכבה"} {
		tip := newTooltip(s)
		l := &Layer{Widget: tip, Anchor: gfx.Rect{X: 600, Y: 100, H: 20}, passive: true}
		r.Push(l)
		r.Layout()
		need := widestLine(tip.lay) + 16
		if w := tip.Rect().W; w > need+0.5 {
			t.Errorf("%q: tooltip %v wide for %v of text", s, w, need)
		}
		for _, ln := range tip.lay.Lines {
			if ln.X < -0.01 || ln.X+ln.Width > tip.Rect().W-16+0.01 {
				t.Errorf("%q: a line at %v..%v in a bubble %v wide", s, ln.X, ln.X+ln.Width, tip.Rect().W)
			}
		}
		r.Pop(l)
	}
}

type badgeCell struct {
	Base
	text string
}

func (b *badgeCell) Measure(c Constraints) Size { return c.Clamp(Size{300, 24}) }

func (b *badgeCell) Paint(p *Painter) {
	TableCell{Text: b.text, Rect: b.Bounds()}.PaintBadge(p, BadgeSuccess)
}

// A badge and a dragged label are as wide as their text.
func TestRightToLeftBadgeAndDragLabelWidth(t *testing.T) {
	for _, s := range []string{"Active", "פעיל"} {
		r, h := newTestRoot(t, 300, 100, Column(&badgeCell{text: s}))
		fb := h.Framebuffer()
		r.Paint(fb)
		bg := fb.At(299, 99)
		if fb.At(280, 12) != bg || fb.At(150, 12) != bg || fb.At(12, 12) == bg {
			t.Errorf("%q: the badge fills the column", s)
		}
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 10, Y: 60})
		if !r.BeginDrag(&Drag{Label: s}) {
			t.Fatal("no drag")
		}
		if w := r.dragImageRect(r.drag).W; w > 100 {
			t.Errorf("%q: drag image %v wide", s, w)
		}
		r.cancelDrag()
	}
}

// A wrapped label asks for its widest line in either script, and keeps
// its lines at that width.
func TestWrappedLabelRightToLeftNaturalWidth(t *testing.T) {
	for _, dir := range []Direction{DirLTR, DirRTL} {
		for _, s := range []string{"Are you sure?", "האם אתה בטוח?",
			"פסקה ארוכה מאוד שנשברת על פני יותר משורה אחת כי היא ארוכה מספיק כדי לעשות זאת בכל תיבה ברוחב שלוש מאות פיקסלים"} {
			l := NewParagraph(s)
			col := Column(l)
			col.Align = AlignStart
			col.SetDirection(dir)
			newTestRoot(t, 300, 400, col)
			lines := len(l.layoutFor(300).Lines)
			need := widestLine(l.layoutFor(300))
			if w := l.Rect().W; w > need+0.5 || w < need-0.5 {
				t.Errorf("%v %q: %v wide for %v of text", dir, s, w, need)
			}
			if got := len(l.layoutFor(l.Rect().W).Lines); got != lines {
				t.Errorf("%v %q: %d lines at its own width, %d at the column's", dir, s, got, lines)
			}
		}
	}
}
