package widget

import (
	"sort"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// The folds, inlay hints and code lenses follow edits, but not one change
// at a time: indenting a file makes a change for each of its lines, and
// moving every range for every change would take seconds. The changes are
// kept in moved until the edit call is over, or a range is wanted, and
// then taken together (settle).

// settle moves the folds, hints and lenses through the changes they have
// not taken yet. Whatever reads them calls it first.
func (c *CodeEditor) settle() {
	if len(c.moved) == 0 {
		return
	}
	cs := c.moved
	c.moved = nil
	c.adjustHints(cs)
	if len(c.folds) > 0 || len(c.foldWant) > 0 || len(c.lenses) > 0 {
		runs := codeRuns(cs)
		for i := range c.foldWant {
			for k := range runs {
				c.foldWant[i], _ = runs[k].move(c.foldWant[i], false)
			}
		}
		c.adjustFolds(runs)
		c.adjustLenses(runs)
	}
	c.viewOK = false
}

// codeRun is a run of changes that follow each other through the text,
// forwards (none reaching into what one before it inserted, as indenting
// does) or backwards (each ending before the one before it starts, as its
// undo does).
type codeRun struct {
	cs   []buffer.Change // each relative to the text after the ones before
	back bool
	// add[i] is what the first i changes add to an offset after them; end,
	// of a run going forwards, is where the text each removed ended before
	// the run.
	add, end []int
}

// codeRuns cuts changes, each relative to the text after the ones before
// it, into runs.
func codeRuns(cs []buffer.Change) []codeRun {
	var runs []codeRun
	for i := 0; i < len(cs); {
		back := func(j int) bool { return cs[j].Off+cs[j].Removed <= cs[j-1].Off }
		on := func(j int) bool { return cs[j].Off >= cs[j-1].Off+cs[j-1].Inserted }
		j := i + 1
		r := codeRun{back: j < len(cs) && back(j) && !on(j)}
		next := on
		if r.back {
			next = back
		}
		for j < len(cs) && next(j) {
			j++
		}
		r.cs = cs[i:j]
		r.add = make([]int, len(r.cs)+1)
		for k, ch := range r.cs {
			r.add[k+1] = r.add[k] + ch.Inserted - ch.Removed
		}
		if !r.back {
			r.end = make([]int, len(r.cs))
			for k, ch := range r.cs {
				r.end[k] = ch.Off + ch.Removed - r.add[k]
			}
		}
		runs = append(runs, r)
		i = j
	}
	return runs
}

// move is codeAdjust, after what is inserted at off, for all the changes
// of the run in turn, but looks only at those near the offset. With
// lines, gone reports that one of them deleted the line that starts
// there.
func (r *codeRun) move(off int, lines bool) (y int, gone bool) {
	var i int
	if r.back {
		// Those that start after it leave it where it is.
		i, y = sort.Search(len(r.cs), func(k int) bool { return r.cs[k].Off <= off }), off
	} else {
		// Those that end before it only shift it.
		i = sort.SearchInts(r.end, off)
		y = off + r.add[i]
	}
	for ; i < len(r.cs); i++ {
		ch := r.cs[i]
		end := ch.Off + ch.Removed
		switch {
		case r.back && y > end: // as it is past all those that follow
			return y + r.add[len(r.cs)] - r.add[i], false
		case !r.back && y < ch.Off: // as it is before all those that follow
			return y, false
		}
		if lines && ch.RemovedLines > 0 && y >= ch.Off && y < end {
			return y, true
		}
		// What replaces the line that starts there is still that line.
		y = codeAdjust(y, ch, ch.Removed == 0 || y > ch.Off)
	}
	return y, false
}
