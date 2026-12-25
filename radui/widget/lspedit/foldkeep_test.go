package lspedit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
)

const foldKeepSrc = "package x\n\nfunc  a() {\n\tif y {\n\t\tone()\n\t}\n\ttwo()\n}\n\nfunc b() {\n\tthree()\n}\n"

// formatKeepsFolds closes two functions, applies edits as Format Document
// does, and wants the same two closed after the server's new ranges.
func formatKeepsFolds(t *testing.T, edits []lsp.TextEdit) {
	t.Helper()
	folds := []any{fold(2, 11, 7, 0, ""), fold(3, 7, 5, 1, ""), fold(9, 10, 11, 0, "")}
	h, ed, b, _ := viewSetup(t, foldKeepSrc, nil, nil, func(f *fake) {
		f.answer(mFold, folds)
	})
	until(t, h, "folds", func() bool { return len(ed.FoldRanges()) == 3 })
	ed.Select(0, 0)
	ed.Fold(2)
	ed.Fold(9)
	if err := b.doc.Apply(b.doc.Version(), edits); err != nil {
		t.Fatal(err)
	}
	if got := ed.Folded(); !slices.Equal(got, []int{2, 9}) {
		t.Errorf("closed folds right after the edit: %v, want [2 9]", got)
	}
	h.Advance(time.Second)
	idle(t, h, b)
	h.Frame()
	if got := ed.Folded(); !slices.Equal(got, []int{2, 9}) {
		t.Errorf("closed folds after the server's new ranges: %v, want [2 9]", got)
	}
}

// An edit that replaces a closed fold's first line leaves it closed, and
// closes no other: a server that formats by sending the whole text.
func TestFormatWholeTextKeepsFolds(t *testing.T) {
	formatKeepsFolds(t, []lsp.TextEdit{{Range: rng(0, 0, 12, 0), NewText: strings.Replace(foldKeepSrc, "func  a", "func a", 1)}})
}

// The same for an edit of the one line.
func TestFormatLineKeepsFolds(t *testing.T) {
	formatKeepsFolds(t, []lsp.TextEdit{{Range: rng(2, 0, 3, 0), NewText: "func a() {\n"}})
}

// The same for one edit from the first changed line to the last, of under
// half the text, as ruff sends it.
func TestFormatOneBlockKeepsFolds(t *testing.T) {
	formatKeepsFolds(t, []lsp.TextEdit{{Range: rng(6, 0, 11, 0), NewText: "\ttwo( )\n}\n\nfunc b() {\n\tthree( )\n"}})
}

// Folds closed before the server's first ranges, as an app does when it
// opens a file again.
func TestSetFoldedBeforeFirstRanges(t *testing.T) {
	gate := make(chan struct{})
	h, ed, b, _ := viewSetup(t, foldKeepSrc, nil, nil, func(f *fake) {
		f.handle(mFold, func(json.RawMessage) (any, error) {
			<-gate
			return []any{fold(2, 11, 7, 0, ""), fold(9, 10, 11, 0, "")}, nil
		})
	})
	ed.SetFolded([]int{9})
	close(gate)
	until(t, h, "folds", func() bool { return len(ed.FoldRanges()) == 2 })
	idle(t, h, b)
	if got := ed.Folded(); !slices.Equal(got, []int{9}) {
		t.Errorf("closed folds: %v, want [9]", got)
	}
}

// A server that answers with no ranges while the file does not parse, as
// gopls does, leaves the folds and their column as they are.
func TestEmptyFoldAnswerKeepsFolds(t *testing.T) {
	folds := []any{fold(2, 11, 7, 0, ""), fold(3, 7, 5, 1, ""), fold(9, 10, 11, 0, "")}
	h, ed, b, f := viewSetup(t, foldKeepSrc, nil, nil, func(f *fake) {
		f.answer(mFold, folds)
	})
	until(t, h, "folds", func() bool { return len(ed.FoldRanges()) == 3 })
	ed.Fold(9)
	f.answer(mFold, []any{})
	ed.Select(0, 0)
	h.Type("x")
	h.Advance(time.Second)
	idle(t, h, b)
	h.Frame()
	if got := ed.Folded(); !slices.Equal(got, []int{9}) {
		t.Errorf("closed folds after an empty answer: %v, want [9]", got)
	}
	if n := len(ed.FoldRanges()); n != 3 {
		t.Errorf("%d fold ranges after an empty answer, want 3", n)
	}
}
