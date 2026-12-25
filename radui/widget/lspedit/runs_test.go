package lspedit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
)

// TestHintsWholeFileServer: a server that answers a range with the whole
// file's hints, as gopls does, is not asked once for each run of shown lines
// after the first time, unless the whole is too much.
func TestHintsWholeFileServer(t *testing.T) {
	const blocks, lines = 60, 5
	var folds []widget.FoldRange
	for i := range blocks {
		folds = append(folds, widget.FoldRange{Start: i * lines, End: i*lines + lines - 1})
	}
	for _, large := range []bool{false, true} {
		var copt *lsp.Options
		if large {
			copt = &lsp.Options{MaxItems: 100} // fewer than the lines between the first and last shown
		}
		whole := lineHints(nil)
		h, ed, b, f := viewSetup(t, strings.Repeat("x\n", blocks*lines), copt, &Options{InlayHints: true, NoFolding: true}, func(f *fake) {
			f.handle(mHint, func(json.RawMessage) (any, error) {
				return whole(json.RawMessage(`{"range":{"start":{"line":0},"end":{"line":299}}}`))
			})
		})
		pause(t, h, b)
		ed.SetFoldRanges(folds)
		ed.FoldAll()
		b.ext.hintWhole = large // as learnt while the file had fewer hints
		edit := func(want int) {
			t.Helper()
			n := f.count(mHint)
			ed.Replace(0, 0, "y")
			h.Advance(askDelay)
			pause(t, h, b)
			pause(t, h, b)
			if got := f.count(mHint) - n; got != want {
				t.Errorf("large %v: %d requests after an edit, want %d", large, got, want)
			}
			if !hinted(ed, 0) || !hinted(ed, 100) {
				t.Errorf("large %v: shown lines have no hints", large)
			}
			seen := map[int]bool{}
			for _, x := range ed.InlayHints() {
				if seen[x.Offset] {
					t.Fatalf("large %v: two hints at %d", large, x.Offset)
				}
				seen[x.Offset] = true
			}
		}
		runs := len(b.askRuns())
		if runs < 10 {
			t.Fatalf("%d runs", runs)
		}
		if large {
			edit(1 + runs) // the joined one fails
			edit(runs)
		} else {
			edit(runs)
			edit(1)
		}
		b.Detach()
	}
}

// TestRunsKeepColoursAtTokenLimit: when the editor has as many tokens as it
// keeps, the answer for one run of shown lines does not take the colours of
// the other runs away.
func TestRunsKeepColoursAtTokenLimit(t *testing.T) {
	const n = semMaxTokens + 50
	h, ed, b, _ := semSetup(t, strings.Repeat("ab\n", n), `"range": true`, nil, nil, func(f *fake) {
		f.handle(semRange, lineTokens)
	})
	until(t, h, "the first lines", func() bool { return len(ed.Tokens()) > 0 && !b.sem.busy })
	// As after a scroll through the whole file.
	toks := make([]widget.CodeToken, semMaxTokens)
	for i := range toks {
		toks[i] = widget.CodeToken{Start: i * 3, End: i*3 + 2}
	}
	ed.SetTokens(toks, b.semLook)
	ed.SetFoldRanges([]widget.FoldRange{{Start: 1, End: n - 10}})
	ed.Fold(1)
	b.sem.stale = true
	h.Frame()
	h.Advance(2 * semScrollDelay)
	until(t, h, "the answers", func() bool { return !b.sem.busy && b.sem.timer == nil })
	for _, ln := range []int{0, 1, n - 9, n - 1} {
		if !slices.ContainsFunc(ed.Tokens(), func(k widget.CodeToken) bool { return k.Start == ln*3 }) {
			t.Errorf("line %d is shown and has no colour", ln)
		}
	}
}
