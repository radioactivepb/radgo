package widget

import (
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/window"
)

// The folds, hints and lenses take the changes of an edit call together;
// they end up where they would one change at a time, for changes in order
// through the text (Apply), backwards (its undo) and in no order.
func TestCodeEditorMovesTogether(t *testing.T) {
	for seed := int64(0); seed < 3000; seed++ {
		rnd := rand.New(rand.NewSource(seed))
		c := NewCodeEditor()
		c.SetText(strings.Repeat("ab\ncd ef\n\ngh\n", 1+rnd.Intn(6)))
		n := c.buf.LineCount()
		var folds []FoldRange
		var hints []InlayHint
		var lenses []CodeLens
		for i := rnd.Intn(8); i > 0; i-- {
			a := rnd.Intn(n)
			folds = append(folds, FoldRange{Start: a, End: a + 1 + rnd.Intn(5)})
		}
		for i := rnd.Intn(20); i > 0; i-- {
			hints = append(hints, InlayHint{Offset: rnd.Intn(c.buf.Len() + 1), Text: "h", Leading: rnd.Intn(2) == 0})
		}
		for i := rnd.Intn(8); i > 0; i-- {
			lenses = append(lenses, CodeLens{Line: rnd.Intn(n), Title: "l"})
		}
		c.SetFoldRanges(folds)
		c.SetInlayHints(hints)
		c.SetCodeLenses(lenses)

		var cs []buffer.Change
		c.buf.Watch(func(ch buffer.Change) { cs = append(cs, ch) })
		edit := func() buffer.Edit {
			off := rnd.Intn(c.buf.Len() + 1)
			return buffer.Edit{Off: off, Len: rnd.Intn(min(c.buf.Len()-off, 6) + 1), Text: []byte([]string{"", "x", "\n", "  ", "y\nz"}[rnd.Intn(5)])}
		}
		many := func() {
			var es []buffer.Edit
			for off := rnd.Intn(4); off <= c.buf.Len(); off += rnd.Intn(5) {
				e := edit()
				e.Off, e.Len = off, rnd.Intn(min(c.buf.Len()-off, 4)+1)
				es = append(es, e)
				off += e.Len
			}
			if err := c.buf.Apply(es); err != nil {
				t.Fatal(err)
			}
		}
		for step := 0; step < 6; step++ {
			wasF, wasH := slices.Clone(c.folds), slices.Clone(c.hints)
			var wasL []codeLens
			for _, l := range c.lenses {
				wasL = append(wasL, codeLens{off: l.off, l: l.l})
			}
			cs = nil
			switch rnd.Intn(5) {
			case 0:
				many()
			case 1:
				c.buf.Undo()
			case 2:
				c.buf.Redo()
			case 3:
				c.buf.Group(func() {
					for i := rnd.Intn(8); i >= 0; i-- {
						e := edit()
						c.buf.Replace(e.Off, e.Len, e.Text)
					}
				})
			case 4:
				c.buf.Group(func() {
					many()
					many()
				})
			}
			for _, ch := range cs {
				wasF, wasH, wasL = movedByOne(wasF, wasH, wasL, ch)
			}
			var gotL []codeLens
			for _, l := range c.lenses {
				gotL = append(gotL, codeLens{off: l.off, l: l.l})
			}
			sameLens := func(a, b codeLens) bool { return a.off == b.off }
			sameHint := func(a, b codeHint) bool { return a.off == b.off && a.h == b.h }
			if len(c.moved) != 0 || !slices.Equal(c.folds, wasF) || !slices.EqualFunc(c.hints, wasH, sameHint) || !slices.EqualFunc(gotL, wasL, sameLens) {
				t.Fatalf("seed %d step %d, changes %+v\nfolds %v\nwant  %v\nhints %+v\nwant  %+v\nlenses %v\nwant   %v",
					seed, step, cs, c.folds, wasF, c.hints, wasH, gotL, wasL)
			}
		}
	}
}

// Undoing an indent of a large file with folds, hints and lenses changes
// each of its lines; moving every range for every change took seconds.
func TestCodeEditorMovesBig(t *testing.T) {
	const lines = 60_000
	c, r, _ := newTestCode(t, strings.Repeat("func f() {\n\tx := 1\n}\n\n", lines/4))
	var folds []FoldRange
	var hints []InlayHint
	var lenses []CodeLens
	for ln := 0; ln+3 < lines; ln += 4 {
		folds = append(folds, FoldRange{Start: ln, End: ln + 2})
		hints = append(hints, InlayHint{Offset: c.buf.LineStart(ln+1) + 2, Text: "int"})
		lenses = append(lenses, CodeLens{Line: ln, Title: "1 reference"})
	}
	c.SetFoldRanges(folds)
	c.SetInlayHints(hints)
	c.SetCodeLenses(lenses)
	c.SelectAll()
	press(r, window.KeyTab, 0)
	start := time.Now()
	c.Undo()
	// About 30 ms; one change at a time it is several seconds.
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("undo took %v", d)
	}
	if got := c.FoldRanges(); !slices.Equal(got, folds) || len(c.InlayHints()) != len(hints) || len(c.CodeLenses()) != len(lenses) {
		t.Errorf("%d folds, %d hints, %d lenses after", len(got), len(c.InlayHints()), len(c.CodeLenses()))
	}
}

// movedByOne is the reference: every range moved through one change.
func movedByOne(folds []codeFold, hints []codeHint, lenses []codeLens, ch buffer.Change) ([]codeFold, []codeHint, []codeLens) {
	end := ch.Off + ch.Removed
	for i := range folds {
		folds[i].start = codeAdjust(folds[i].start, ch, ch.Removed == 0 || folds[i].start > ch.Off)
		folds[i].end = codeAdjust(folds[i].end, ch, ch.Removed == 0 || folds[i].end > ch.Off)
	}
	folds = slices.DeleteFunc(folds, func(f codeFold) bool { return f.end <= f.start })
	pushed := -1
	for i := range hints {
		h := &hints[i]
		if h.off < ch.Off {
			continue
		}
		if h.off > ch.Off && h.off < end {
			h.off = -1
			continue
		}
		if !h.h.Leading {
			pushed = h.off
		}
		h.off = codeAdjust(h.off, ch, !h.h.Leading || h.off == pushed)
	}
	hints = slices.DeleteFunc(hints, func(h codeHint) bool { return h.off < 0 })
	slices.SortStableFunc(hints, codeHintOrder)
	for i := range lenses {
		l := &lenses[i]
		if ch.RemovedLines > 0 && l.off >= ch.Off && l.off < end {
			l.off = -1
			continue
		}
		l.off = codeAdjust(l.off, ch, ch.Removed == 0 || l.off > ch.Off)
	}
	lenses = slices.DeleteFunc(lenses, func(l codeLens) bool { return l.off < 0 })
	return folds, hints, lenses
}
