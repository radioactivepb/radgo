package odf

import (
	"slices"
	"sort"
)

// Sheets are often coloured to their edge: whole rows, whole columns or
// every cell. A look of cells without content that reaches column edgeCol
// or row edgeRow, the last ones of older sheets, is such a fill, and is
// given only as far as the rest of the sheet reaches.
const (
	edgeCol = 1024
	edgeRow = 1 << 16
)

// lookRun is a run of the columns from to end-1 of cells without content
// that look the same.
type lookRun struct {
	from, end int
	look      *CellStyle
}

// joinRun appends r, whose columns follow those of runs.
func joinRun(runs []lookRun, r lookRun) []lookRun {
	if r.look == nil {
		return runs
	}
	if n := len(runs); n > 0 && runs[n-1].end == r.from && runs[n-1].look == r.look {
		runs[n-1].end = r.end
		return runs
	}
	return append(runs, r)
}

// lookRows are the runs of the rows first to end-1: those of one row
// element, or of several without content that look the same.
type lookRows struct {
	first, end int
	content    bool // the rows have content
	runs       []lookRun
}

// emptyLooks collects the looks of a table's cells without content.
type emptyLooks struct {
	columns []lookRun // the columns' default looks
	run     []lookRun // those of the row element being read
	rows    []lookRows
	row     int // where the next row element starts
	// work is how many more runs may be recorded, in the whole
	// spreadsheet: a small file can cross thousands of column defaults
	// with thousands of row elements.
	work *int
}

// styled returns the columns whose default style shows.
func (c *columnStyles) styled() []lookRun {
	var out []lookRun
	from := 0
	for i, end := range c.end {
		if from >= maxSheetCols {
			break
		}
		out = joinRun(out, lookRun{from, min(end, maxSheetCols), c.looks[i]})
		from = end
	}
	return out
}

// blank records the looks of n cells without content from column col.
// look is their style's, when they or their row name one (named).
func (e *emptyLooks) blank(col, n int, named bool, look *CellStyle) {
	if col >= maxSheetCols {
		return
	}
	end := col + min(n, maxSheetCols-col)
	add := func(r lookRun) {
		if r.look != nil && *e.work > 0 {
			*e.work--
			e.run = joinRun(e.run, r)
		}
	}
	if named {
		add(lookRun{col, end, look})
		return
	}
	i := sort.Search(len(e.columns), func(i int) bool { return e.columns[i].end > col })
	for ; i < len(e.columns) && e.columns[i].from < end && *e.work > 0; i++ {
		c := e.columns[i]
		add(lookRun{max(c.from, col), min(c.end, end), c.look})
	}
}

// endRow ends a row element that stands for rep rows.
func (e *emptyLooks) endRow(rep int, content bool) {
	first := e.row
	e.row += min(rep, maxSheetRows-first)
	run := e.run
	e.run = e.run[:0]
	if len(run) == 0 || e.row == first {
		return
	}
	if n := len(e.rows); n > 0 && !content {
		// Rows that look the same are one fill, however it is split.
		if last := &e.rows[n-1]; !last.content && last.end == first && slices.Equal(last.runs, run) {
			last.end = e.row
			return
		}
	}
	e.rows = append(e.rows, lookRows{first, e.row, content, slices.Clone(run)})
}

// addLooks puts the looks of cells without content into sh.Rows, which
// holds the content. budget is what MaxCells has left: cells that would
// pass it are not added.
func addLooks(sh *Sheet, rows []lookRows, budget *int) {
	// The sheet reaches as far as its content and the looks that are
	// not fills to an edge.
	height, width := len(sh.Rows), 0
	for _, b := range rows {
		if b.end < edgeRow {
			height = max(height, b.end)
		}
	}
	for _, r := range sh.Rows {
		width = max(width, len(r))
	}
	for _, b := range rows {
		if b.first >= height {
			break
		}
		for _, r := range b.runs {
			if r.end < edgeCol {
				width = max(width, r.end)
			}
		}
	}
	for _, b := range rows {
		if b.first >= height {
			break
		}
		b.addTo(sh, min(b.end, height), width, budget)
	}
	// Rows that only a fill to the edge reaches, with nothing to fill.
	for len(sh.Rows) > 0 && len(sh.Rows[len(sh.Rows)-1]) == 0 {
		sh.Rows = sh.Rows[:len(sh.Rows)-1]
	}
}

// addTo puts b's looks into the rows of sh from b.first to end-1, none
// of them past column width-1.
func (b *lookRows) addTo(sh *Sheet, end, width int, budget *int) {
	length := 0 // how long the looks make a row
	for i := len(b.runs) - 1; i >= 0; i-- {
		if r := b.runs[i]; r.from < width {
			length = min(r.end, width)
			break
		}
	}
	// What the cells to add count towards MaxCells, as Write counts: a
	// row without cells is one. In int64, as rows times columns can
	// pass 32 bits.
	var cost int64
	have := max(min(end, len(sh.Rows))-b.first, 0) // rows there already
	switch {
	case b.content:
		cost = int64(have) * int64(max(length-len(sh.Rows[b.first]), 0))
	case length == 0:
		return
	default:
		cost = int64(have)*int64(length-1) + int64(end-b.first-have)*int64(length) +
			int64(max(b.first-len(sh.Rows), 0))
	}
	if cost > int64(*budget) {
		if !b.content {
			return
		}
		length = 0 // only the cells that are there
	} else {
		*budget -= int(cost)
	}
	for !b.content && len(sh.Rows) < end {
		sh.Rows = append(sh.Rows, nil)
	}
	for i := b.first; i < end; i++ {
		row := sh.Rows[i]
		if length > len(row) {
			row = append(row, make([]Cell, length-len(row))...)
			sh.Rows[i] = row
		}
		for _, r := range b.runs {
			if r.from >= len(row) {
				break
			}
			for c := r.from; c < min(r.end, len(row)); c++ {
				if row[c] == (Cell{}) {
					row[c].Style = r.look
				}
			}
		}
	}
}
