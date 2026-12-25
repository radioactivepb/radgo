package lspedit

import (
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/widget"
)

// Folding ranges, inlay hints and code lenses.

const (
	// lensResolves is the most code lenses that are being resolved at any
	// time, however fast the view scrolls. The others follow as the
	// answers come.
	lensResolves = 100
	// lensPending stands for a lens's title until the server has given it,
	// so that its row is there from the start.
	lensPending = "…"
	// foldPeek is how far into a line the text after a fold's end is
	// looked for.
	foldPeek = 256
)

// askFolds asks for the folding ranges.
func (b *Binding) askFolds() {
	pull(b, &b.ext.fold, b.doc.FoldingRanges(), func(rs []lsp.FoldingRange) {
		out := foldRanges(b.ed.Buffer().Snapshot(), rs)
		if len(out) == 0 && (!b.foldsSet || b.ed.Buffer().Len() > 0) {
			// gopls answers with none while the file does not parse: the
			// ranges there are stay, closed ones too, and follow the edits.
			return
		}
		b.foldsSet = true
		b.ed.SetFoldRanges(out)
	})
}

// clearFolds takes off the fold ranges the binding set.
func (b *Binding) clearFolds() {
	if b.foldsSet {
		b.foldsSet = false
		b.ed.SetFoldRanges(nil)
	}
}

// foldRanges turns the server's folding ranges, about the text snap, into
// the editor's. A fold hides its last line whole, so that line is left out
// when it has text that the server did not put in the fold, such as
// "} else {", or starts with a closing bracket.
func foldRanges(snap buffer.Snapshot, rs []lsp.FoldingRange) []widget.FoldRange {
	out := make([]widget.FoldRange, 0, len(rs))
	for _, r := range rs {
		kind := widget.FoldCode
		switch r.Kind {
		case lsp.FoldComment:
			kind = widget.FoldComment
		case lsp.FoldImports:
			kind = widget.FoldImports
		case lsp.FoldRegion:
			kind = widget.FoldRegion
		}
		end := r.EndLine
		if end > r.StartLine && keepsLine(snap, r) {
			end--
		}
		if end > r.StartLine {
			out = append(out, widget.FoldRange{Start: r.StartLine, End: end, Kind: kind})
		}
	}
	return out
}

// keepsLine reports whether the last line of r must stay in view.
func keepsLine(snap buffer.Snapshot, r lsp.FoldingRange) bool {
	start, end := snap.LineStart(r.EndLine), snap.LineEnd(r.EndLine)
	blank := func(i, to int) int {
		for to = min(to, i+foldPeek); i < to; i++ {
			if c := snap.ByteAt(i); c != ' ' && c != '\t' && c != '\r' {
				break
			}
		}
		return i
	}
	// Text after the end of the range.
	if at := blank(min(max(r.Span.End, start), end), end); at < end {
		rest := strings.TrimSpace(string(snap.Slice(at, min(end, at+8))))
		// But for what ends the comment that is folded.
		return r.Kind != lsp.FoldComment || rest != "*/" && rest != "-->"
	}
	// Servers that fold whole lines name the closing line too.
	at := blank(start, end)
	return at < end && r.Kind != lsp.FoldComment && strings.IndexByte("})]", snap.ByteAt(at)) >= 0
}

// --- inlay hints ---

// askHints asks for the inlay hints of the lines in view and a view above
// and below, at least semMinLines lines, but not those in closed folds.
func (b *Binding) askHints() {
	x := &b.ext
	runs := b.askRuns()
	if n := len(runs); n > 1 && x.hintWhole && !x.hintSplit {
		runs = []lsp.Span{{Start: runs[0].Start, End: runs[n-1].End}}
	}
	x.hintCover, x.hintVer = runs, b.doc.Version()
	ps := make([]*lsp.Pending[[]lsp.InlayHint], len(runs))
	for i, sp := range runs {
		ps[i] = b.doc.InlayHints(sp.Start, sp.End)
	}
	pullAll(b, &x.hint, ps, func(answers [][]lsp.InlayHint) {
		out := []widget.InlayHint{}
		for k, hs := range answers {
			for i := range hs {
				// With several runs, one must not give what is another's.
				o := hs[i].Offset
				if len(runs) == 1 || o >= runs[k].Start && o <= runs[k].End {
					out = append(out, inlayHint(&hs[i]))
				} else if k > 0 && o < runs[k-1].End || k+1 < len(runs) && o > runs[k+1].Start {
					x.hintWhole = true
				}
			}
		}
		if len(out) == 0 && !b.hintsSet {
			return
		}
		b.hintsSet = true
		b.ed.SetInlayHints(out)
	}, func() bool {
		if !x.hintWhole || x.hintSplit {
			return false
		}
		x.hintSplit = true
		return true
	})
}

// inlayHint is h as the editor shows it.
func inlayHint(h *lsp.InlayHint) widget.InlayHint {
	out := widget.InlayHint{Offset: h.Offset, Text: h.Text(), PaddingLeft: h.PaddingLeft, PaddingRight: h.PaddingRight}
	// A parameter's name, "name:", or a field's, ".x=", belongs to the
	// text after it; a type or a value to the text before.
	switch h.Kind {
	case lsp.InlayParameter:
		out.Leading = true
	case lsp.InlayType:
	default:
		s := strings.TrimSpace(out.Text)
		out.Leading = !h.PaddingLeft && (h.PaddingRight || strings.HasSuffix(s, ":") || strings.HasSuffix(s, "="))
	}
	if h.Tooltip != nil {
		out.Tooltip = h.Tooltip.Value
	}
	return out
}

// viewScrolled follows a scroll, or lines that have come into view in
// another way, a moment later: hints for them, and the titles of their
// lenses. It does nothing at once, as the editor can call it while it lays
// itself out.
func (b *Binding) viewScrolled() {
	x, r := &b.ext, b.ui()
	if x.scrollTimer != nil && x.scrollOn == r || x.hint.ask == nil && x.lens.ask == nil {
		return
	}
	if x.scrollTimer != nil {
		x.scrollTimer()
	}
	x.scrollOn = r
	x.scrollTimer = r.After(semScrollDelay, func() {
		x.scrollTimer = nil
		b.hintsInView()
		b.resolveLenses()
	})
}

// hintsInView asks again when the view has left the lines that have hints.
func (b *Binding) hintsInView() {
	x := &b.ext
	if x.hint.ask == nil || b.doc == nil || x.hintVer != b.doc.Version() {
		return // off, or an edit has set the timer
	}
	switch {
	case covered(x.hintCover, b.shownRuns(0)):
	case x.hint.busy:
		x.hint.again = true
	default:
		x.hint.ask()
	}
}

// --- code lenses ---

// lensState is the code lenses of one answer.
type lensState struct {
	list       []lsp.CodeLens
	listVer    int32
	listGen    int            // counts answers, to drop resolves of an older one
	resolving  map[int]func() // the lenses being resolved, with what cancels each
	lensPosted bool           // showLenses is on its way
}

// askLenses asks for the code lenses.
func (b *Binding) askLenses() {
	p := b.doc.CodeLenses()
	pull(b, &b.ext.lens, p, func(ls []lsp.CodeLens) {
		x := &b.ext
		b.dropResolves()
		slices.SortStableFunc(ls, func(a, c lsp.CodeLens) int { return a.Span.Start - c.Span.Start })
		x.list, x.listVer = ls, p.Version()
		b.showLenses()
		b.resolveLenses()
	})
}

// showLenses gives the editor the lenses of the last answer, unless the
// text has changed since.
func (b *Binding) showLenses() {
	x := &b.ext
	if b.doc == nil || x.lens.ask == nil || x.listVer != b.doc.Version() {
		return
	}
	snap := b.ed.Buffer().Snapshot()
	resolves := b.c.Capabilities().CodeLensResolve
	// The titles shown now stand in for those still to come.
	var old map[int][]string
	out := make([]widget.CodeLens, 0, len(x.list))
	line, n := -1, 0
	for i := range x.list {
		l := &x.list[i]
		if ln := snap.LineOf(l.Span.Start); ln != line {
			line, n = ln, 0
		}
		w := widget.CodeLens{Line: line}
		switch {
		case l.Command != nil:
			w.Title, w.OnClick = l.Command.Title, b.lensClick(*l.Command)
		case resolves:
			if old == nil {
				old = map[int][]string{}
				if b.lensesSet {
					for _, o := range b.ed.CodeLenses() {
						old[o.Line] = append(old[o.Line], o.Title)
					}
				}
			}
			w.Title = lensPending
			if t := old[line]; n < len(t) {
				w.Title = t[n]
			}
		}
		if w.Title == "" {
			continue
		}
		n++
		out = append(out, w)
	}
	if len(out) == 0 && !b.lensesSet {
		return
	}
	b.lensesSet = true
	b.ed.SetCodeLenses(out)
}

// lensClick is what a click on a lens with cmd does: a command the server
// runs is sent to it (its edits come back through workspace/applyEdit),
// another goes to Options.OnCommand. Nil makes the lens plain text.
func (b *Binding) lensClick(cmd lsp.Command) func() {
	c := b.c
	switch {
	case cmd.Command == "":
		return nil
	case slices.Contains(c.Capabilities().ExecuteCommands, cmd.Command):
		return func() {
			if !b.closed && b.c == c {
				b.runCommand(cmd)
			}
		}
	case b.opt.OnCommand != nil:
		return func() {
			if !b.closed {
				b.opt.OnCommand(cmd)
			}
		}
	}
	return nil
}

// resolveLenses asks for the titles of the lenses on the shown lines in
// view and a view above and below that have none, those in view first,
// lensResolves at a time.
func (b *Binding) resolveLenses() {
	x := &b.ext
	if b.doc == nil || x.lens.ask == nil || x.listVer != b.doc.Version() || !b.c.Capabilities().CodeLensResolve {
		return
	}
	if len(x.resolving) >= lensResolves {
		return
	}
	for _, view := range [][]lsp.Span{b.shownRuns(0), b.shownRuns(1)} {
		for i := range x.list {
			l := &x.list[i]
			if l.Command != nil || x.resolving[i] != nil || !inRuns(view, l.Span.Start) {
				continue
			}
			b.resolveLens(i)
			if len(x.resolving) >= lensResolves {
				return
			}
		}
	}
}

// inRuns reports whether off is in one of runs, which are in order.
func inRuns(runs []lsp.Span, off int) bool {
	i, _ := slices.BinarySearchFunc(runs, off, func(r lsp.Span, off int) int { return r.End - off })
	return i < len(runs) && runs[i].Start <= off
}

// resolveLens asks for the title of lens i.
func (b *Binding) resolveLens(i int) {
	x := &b.ext
	gen := x.listGen
	p := b.doc.ResolveCodeLens(&x.list[i])
	if x.resolving == nil {
		x.resolving = map[int]func(){}
	}
	x.resolving[i] = p.Cancel
	wait(b, p, func(r *lsp.CodeLens, err error) {
		if gen != x.listGen {
			return
		}
		delete(x.resolving, i)
		x.list[i].Command = &lsp.Command{} // no title: not shown
		if err == nil && r != nil && r.Command != nil {
			x.list[i].Command = r.Command
		}
		// Show those that come together at once, and ask for more.
		if !x.lensPosted {
			x.lensPosted = true
			b.r.Post(func() {
				x.lensPosted = false
				if !b.closed {
					b.showLenses()
					b.resolveLenses()
				}
			})
		}
	})
}

// dropResolves cancels the lenses being resolved.
func (b *Binding) dropResolves() {
	x := &b.ext
	for _, cancel := range x.resolving {
		cancel()
	}
	x.resolving = nil
	x.listGen++
}
