package lspedit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// resolveRun gives every lens the title "Run test".
func resolveRun(p json.RawMessage) (any, error) {
	var m map[string]any
	json.Unmarshal(p, &m)
	m["command"] = command("Run test", "run.it")
	return m, nil
}

// lineHints answers with a hint at the start of each line asked about.
func lineHints(asked chan lsp.Range) func(json.RawMessage) (any, error) {
	return func(p json.RawMessage) (any, error) {
		var x struct{ Range lsp.Range }
		json.Unmarshal(p, &x)
		if asked != nil {
			asked <- x.Range
		}
		var out []any
		for l := x.Range.Start.Line; l <= x.Range.End.Line; l++ {
			out = append(out, hint(int(l), 0, "H", 1))
		}
		return out, nil
	}
}

// hinted reports whether line ln has a hint.
func hinted(ed *widget.CodeEditor, ln int) bool {
	snap := ed.Buffer().Snapshot()
	return slices.ContainsFunc(ed.InlayHints(), func(h widget.InlayHint) bool { return snap.LineOf(h.Offset) == ln })
}

// pause lets the delay after a view change pass and waits for the answers.
func pause(t *testing.T, h *widgettest.Harness, b *Binding) {
	t.Helper()
	h.Frame()
	h.Advance(2 * semScrollDelay)
	idle(t, h, b)
}

func titlesAre(ed *widget.CodeEditor, lines []int, want string) bool {
	lenses := ed.CodeLenses()
	for _, ln := range lines {
		if !slices.ContainsFunc(lenses, func(l widget.CodeLens) bool { return l.Line == ln && l.Title == want }) {
			return false
		}
	}
	return true
}

// TestFoldAllAsksAboutLinesShown: Fold All brings lines into view without a
// scroll; their lenses are resolved and they get their hints (#483). Opening
// the folds again asks for the lines that were hidden.
func TestFoldAllAsksAboutLinesShown(t *testing.T) {
	var src strings.Builder
	var folds, lenses []any
	var heads []int
	for i := range 10 {
		src.WriteString("func f() {\n" + strings.Repeat("x\n", 98) + "}\n")
		folds = append(folds, fold(i*100, 10, i*100+99, 0, ""))
		lenses = append(lenses, lensAt(i*100, i))
		heads = append(heads, i*100)
	}
	h, ed, b, _ := viewSetup(t, src.String(), nil, &Options{CodeLenses: true, InlayHints: true}, func(f *fake) {
		f.answer(mFold, folds)
		f.answer(mLens, lenses)
		f.handle(mResolve, resolveRun)
		f.handle(mHint, lineHints(nil))
	})
	h.Resize(600, 500)
	until(t, h, "folds, lenses and hints", func() bool {
		return len(ed.FoldRanges()) == 10 && titlesAre(ed, heads[:1], "Run test") && hinted(ed, 0)
	})
	pause(t, h, b)
	if titlesAre(ed, heads[5:6], "Run test") || hinted(ed, 500) {
		t.Fatal("line 500 was asked about before it came into view")
	}
	ed.FoldAll()
	pause(t, h, b)
	until(t, h, "the lenses of the folded functions", func() bool { return titlesAre(ed, heads, "Run test") })
	until(t, h, "their hints", func() bool { return hinted(ed, 500) && hinted(ed, 900) })
	if hinted(ed, 501) {
		t.Error("a hidden line has a hint")
	}
	ed.UnfoldAll()
	ed.Unfold(0)
	pause(t, h, b)
	until(t, h, "hints for lines that were folded away", func() bool { return hinted(ed, 1) && hinted(ed, 5) })
}

// TestResizeAsksAboutLinesShown: a taller window shows more lines, whose
// lenses are resolved and which get hints (#483).
func TestResizeAsksAboutLinesShown(t *testing.T) {
	var lenses []any
	var lines []int
	for i := range 10 {
		lenses = append(lenses, lensAt(i*100, i))
		lines = append(lines, i*100)
	}
	h, ed, b, _ := viewSetup(t, strings.Repeat("x\n", 1000), nil, &Options{CodeLenses: true, InlayHints: true}, func(f *fake) {
		f.answer(mLens, lenses)
		f.handle(mResolve, resolveRun)
		f.handle(mHint, lineHints(nil))
	})
	until(t, h, "the first lens", func() bool { return titlesAre(ed, lines[:1], "Run test") && hinted(ed, 0) })
	pause(t, h, b)
	h.Resize(600, 30000)
	pause(t, h, b)
	until(t, h, "all lenses", func() bool { return titlesAre(ed, lines, "Run test") && hinted(ed, 900) })
}

// TestHiddenLinesNotAskedAbout: the lines a closed fold hides between those
// in view are not asked about: no lenses on them are resolved, and the
// hints of the lines after the fold are not lost among theirs.
func TestHiddenLinesNotAskedAbout(t *testing.T) {
	const n = 15000
	src := "top\nclass C {\n" + strings.Repeat("x\n", n) + "}\n" + strings.Repeat("after\n", 5)
	var lenses []any
	for i := 2; i < n; i += 10 {
		lenses = append(lenses, lensAt(i, i))
	}
	asked := make(chan lsp.Range, 1000)
	h, ed, b, f := viewSetup(t, src, nil, &Options{CodeLenses: true, InlayHints: true}, func(f *fake) {
		f.answer(mFold, []any{fold(1, 8, n+2, 0, "")})
		f.answer(mLens, lenses)
		f.handle(mResolve, resolveRun)
		f.handle(mHint, lineHints(asked))
	})
	until(t, h, "folds and hints", func() bool { return len(ed.FoldRanges()) == 1 && hinted(ed, 0) })
	pause(t, h, b)
	ed.Fold(1)
	pause(t, h, b)
	for len(asked) > 0 {
		<-asked
	}
	resolves := f.count(mResolve)
	at := ed.Buffer().Len()
	ed.Replace(at, at, "z")
	for range 10 {
		h.Advance(askDelay)
		idle(t, h, b)
		time.Sleep(2 * time.Millisecond)
	}
	if got := f.count(mResolve) - resolves; got != 0 {
		t.Errorf("%d lenses on hidden lines were resolved", got)
	}
	until(t, h, "hints after the fold", func() bool { return hinted(ed, n+4) })
	if len(asked) != 2 {
		t.Errorf("%d hint asks, want one for each run of shown lines", len(asked))
	}
	for len(asked) > 0 {
		// The "}" on line n+2 stays in view.
		if r := <-asked; r.Start.Line < n+2 && r.End.Line > 1 {
			t.Errorf("asked for %d to %d, with lines 2 to %d folded away", r.Start.Line, r.End.Line, n+1)
		}
	}
}

// TestHiddenLinesNoColourAsk: the same for the semantic tokens of the lines
// in view, and the lines that opening a fold shows are asked for.
func TestHiddenLinesNoColourAsk(t *testing.T) {
	const n = 3000
	src := "a\nb\n" + strings.Repeat("ab\n", n) + strings.Repeat("cd\n", 5)
	ranges := make(chan lsp.Range, 1000)
	h, ed, b, _ := semSetup(t, src, `"range": true`, nil, nil, func(f *fake) {
		f.handle(semRange, func(p json.RawMessage) (any, error) {
			var x struct{ Range lsp.Range }
			json.Unmarshal(p, &x)
			ranges <- x.Range
			return lineTokens(p)
		})
	})
	coloured := func(ln int) bool {
		return slices.ContainsFunc(ed.Tokens(), func(k widget.CodeToken) bool { return ed.Buffer().LineOf(k.Start) == ln })
	}
	quiet := func() {
		h.Frame()
		h.Advance(2 * semScrollDelay)
		until(t, h, "the answers", func() bool { return !b.sem.busy && b.sem.timer == nil })
	}
	until(t, h, "the first lines", func() bool { return coloured(0) })
	quiet()
	ed.SetFoldRanges([]widget.FoldRange{{Start: 1, End: n + 1}})
	for len(ranges) > 0 {
		<-ranges
	}
	ed.Fold(1)
	quiet()
	until(t, h, "colours after the fold", func() bool { return coloured(n + 4) })
	for len(ranges) > 0 {
		if r := <-ranges; r.Start.Line < n+2 && r.End.Line > 1 {
			t.Errorf("asked for %d to %d with lines 2 to %d folded away", r.Start.Line, r.End.Line, n+1)
		}
	}
	// Opened again, the hidden lines are in view and asked for.
	ed.SetTokens(nil, nil)
	b.sem.stale = true
	ed.UnfoldAll()
	quiet()
	until(t, h, "colours of the lines unfolded", func() bool { return coloured(5) })
}

// TestManyRunsFewRequests: a view cut into many runs by small folds makes at
// most maxRuns requests, which between them cover every shown line.
func TestManyRunsFewRequests(t *testing.T) {
	const blocks = 200
	var folds []widget.FoldRange
	for i := range blocks {
		folds = append(folds, widget.FoldRange{Start: i * 5, End: i*5 + 3})
	}
	asked := make(chan lsp.Range, 1000)
	h, ed, b, _ := viewSetup(t, strings.Repeat("x\n", blocks*5), nil, &Options{InlayHints: true, NoFolding: true}, func(f *fake) {
		f.handle(mHint, lineHints(asked))
	})
	until(t, h, "hints", func() bool { return hinted(ed, 0) })
	pause(t, h, b)
	ed.SetFoldRanges(folds)
	ed.FoldAll()
	for len(asked) > 0 {
		<-asked
	}
	h.Resize(600, 12000) // all 400 shown lines are in view
	pause(t, h, b)
	until(t, h, "hints of the last block", func() bool { return hinted(ed, (blocks-1)*5) })
	// Each ask made at most maxRuns requests, and there were few asks.
	if n := len(asked); n > 2*maxRuns {
		t.Errorf("%d requests", n)
	}
	for i := range blocks {
		for _, ln := range []int{i * 5, i*5 + 4} {
			if !hinted(ed, ln) {
				t.Fatalf("line %d is shown and has no hint", ln)
			}
		}
	}
}

func TestFewerRuns(t *testing.T) {
	var runs [][2]int
	for i := range 100 {
		runs = append(runs, [2]int{i * 10, i*10 + 1})
	}
	// The view is small: the runs outside it that are farthest go first.
	got := fewerRuns(slices.Clone(runs), 500, 551)
	if len(got) != maxRuns || got[0][0] > 500 || got[len(got)-1][1] < 551 {
		t.Errorf("%d runs, from %d to %d", len(got), got[0][0], got[len(got)-1][1])
	}
	// All in view: those with the least hidden between them are joined.
	runs[50] = [2]int{505, 508} // 3 hidden lines before it
	got = fewerRuns(slices.Clone(runs), 0, 1000)
	if len(got) != maxRuns || got[0][0] != 0 || got[len(got)-1][1] != 991 {
		t.Errorf("%d runs: %v", len(got), got)
	}
	for _, r := range runs {
		if !slices.ContainsFunc(got, func(g [2]int) bool { return g[0] <= r[0] && r[1] <= g[1] }) {
			t.Errorf("run %v is in none", r)
		}
	}
}

// TestUnfoldInShortFile: in a file that fits the view, opening a fold leaves
// the first and last line in view as they were, and still asks about the
// lines it shows (#483).
func TestUnfoldInShortFile(t *testing.T) {
	h, ed, b, f := viewSetup(t, "a\nfunc f() {\nx\ny\n}\nend\n", nil, &Options{CodeLenses: true, InlayHints: true, NoFolding: true}, func(f *fake) {
		f.answer(mLens, []any{lensAt(2, 0)})
		f.handle(mResolve, resolveRun)
		f.handle(mHint, lineHints(nil))
	})
	until(t, h, "the lens and hints", func() bool { return titlesAre(ed, []int{2}, "Run test") && hinted(ed, 2) })
	pause(t, h, b)
	ed.SetFoldRanges([]widget.FoldRange{{Start: 1, End: 4}})
	ed.FoldAll()
	ed.Replace(0, 0, "b") // the lenses and hints are asked for again
	h.Advance(askDelay)
	pause(t, h, b)
	until(t, h, "the new lenses", func() bool { return !b.ext.lens.busy && hinted(ed, 0) })
	if n := f.count(mResolve); n != 1 {
		t.Fatalf("%d resolves with the lens folded away, want only the first", n)
	}
	ed.UnfoldAll()
	pause(t, h, b)
	until(t, h, "the lens and hint of the unfolded line", func() bool { return titlesAre(ed, []int{2}, "Run test") && hinted(ed, 3) })
}
