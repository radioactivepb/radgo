package odf

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// Spreadsheet is an OpenDocument spreadsheet's content.
type Spreadsheet struct {
	Sheets []*Sheet // in tab order
}

// Sheet is a table of a spreadsheet.
type Sheet struct {
	Name   string // the tab name
	Hidden bool   // hidden from the tab bar
	// Rows are the sheet's rows from the first, each as long as its last
	// cell with content or a look (Cell.Style); trailing rows with neither
	// are dropped. A coloured cell without content is a Cell with only its
	// Style set.
	//
	// Sheets are often coloured to their edge. A look of cells without
	// content that reaches column 1,024 (a whole row, say) or row 65,536
	// (a whole column) is given only as far as the rest of the sheet
	// reaches: its content and its other looks. So a coloured row under a
	// table's heading is as wide as the table, not as the sheet. Looks
	// are also left out where their cells would take the spreadsheet past
	// MaxCells; they never make reading fail.
	Rows [][]Cell
}

// Cell is a spreadsheet cell.
type Cell struct {
	// Text is the cell as displayed (formatted by the application that
	// saved the file).
	Text string
	// Type is the value type: "float", "percentage", "currency", "date",
	// "time", "boolean", "string", or "" for an empty cell.
	Type string
	// Value is the typed value as stored: a number ("0.25"), an ISO date
	// ("2024-03-01" or with a time), an ISO duration ("PT12H30M00S"),
	// "true"/"false", or the string. Currency is the currency code.
	Value, Currency string
	// Formula is the formula, such as "of:=SUM([.A1:.A3])", or "".
	Formula string
	// SpanCols and SpanRows are the size of a merged range starting at
	// this cell (0 or 1 for none). Covered marks cells hidden under one.
	SpanCols, SpanRows int
	Covered            bool // hidden under a merged range
	// Style is how the cell looks, or nil for a plain cell.
	// ReadSpreadsheet gives it on cells with and without content (see
	// Sheet.Rows). Cells that look the same may share one CellStyle:
	// don't change it in place.
	Style *CellStyle
}

// Float returns a numeric cell's value (float, percentage, currency).
func (c Cell) Float() (float64, bool) {
	switch c.Type {
	case "float", "percentage", "currency":
		f, err := strconv.ParseFloat(c.Value, 64)
		return f, err == nil
	}
	return 0, false
}

// Bool returns a boolean cell's value.
func (c Cell) Bool() (bool, bool) {
	if c.Type != "boolean" {
		return false, false
	}
	return c.Value == "true", true
}

// Time returns a date cell's value, in UTC when no zone is given.
func (c Cell) Time() (time.Time, bool) {
	if c.Type != "date" {
		return time.Time{}, false
	}
	t := parseTime(c.Value)
	return t, !t.IsZero()
}

// Duration returns a time cell's value (an ISO 8601 duration).
func (c Cell) Duration() (time.Duration, bool) {
	if c.Type != "time" {
		return 0, false
	}
	return parseDuration(c.Value)
}

func parseDuration(s string) (time.Duration, bool) {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	if !strings.HasPrefix(s, "P") {
		return 0, false
	}
	s = s[1:]
	var d float64
	inTime := false
	for s != "" {
		if s[0] == 'T' {
			inTime = true
			s = s[1:]
			continue
		}
		i := 0
		for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
			i++
		}
		if i == 0 || i == len(s) {
			return 0, false
		}
		v, err := strconv.ParseFloat(s[:i], 64)
		if err != nil {
			return 0, false
		}
		switch u := s[i]; {
		case u == 'D' && !inTime:
			d += v * 86400
		case u == 'H' && inTime:
			d += v * 3600
		case u == 'M' && inTime:
			d += v * 60
		case u == 'S' && inTime:
			d += v
		default:
			return 0, false
		}
		s = s[i+1:]
	}
	if neg {
		d = -d
	}
	return time.Duration(d * float64(time.Second)), true
}

// Strings returns the sheet as displayed text, one slice per row. Cells
// that only have a look don't count: each row ends at its last cell with
// content, and the rows end at the last one with any.
func (s *Sheet) Strings() [][]string {
	out := make([][]string, len(s.Rows))
	last := 0
	for i, r := range s.Rows {
		n := len(r)
		for n > 0 && r[n-1].onlyLook() {
			n--
		}
		if n == 0 {
			continue
		}
		last = i + 1
		out[i] = make([]string, n)
		for j, c := range r[:n] {
			out[i][j] = c.Text
		}
	}
	return out[:last]
}

// onlyLook reports whether the cell has no content, whatever its look.
func (c Cell) onlyLook() bool {
	c.Style = nil
	return c == Cell{}
}

// MaxCells is the most cells ReadSpreadsheet expands a file into (and
// ReadText expands a document's tables into), counting repeated and padding cells. Repeat counts let a tiny file
// describe millions of cells; past this (about four million, half a
// gigabyte of Cell values), reading fails with
// ErrTooLarge. Cells that only have a look don't make it fail: see
// Sheet.Rows.
const MaxCells = 1 << 22

// ErrTooLarge reports a spreadsheet with more than MaxCells cells, a text
// document whose tables expand to more than MaxCells cells, a file that
// repeats too much text, link targets or images (see ReadText and
// ReadSpreadsheet), XML with more nodes than a file of its size may have
// (see Options.MaxPartSize), a flat XML file over that limit, parts that
// together are over Options.MaxTotalSize (these three match ErrFormat
// too), or a flat file with more than 512 MiB of pictures to
// write.
var ErrTooLarge = errors.New("odf: document too large")

// ReadSpreadsheetFile reads an OpenDocument spreadsheet (.ods, .ots or
// flat .fods); see ReadSpreadsheet.
func ReadSpreadsheetFile(name string, opt *Options) (*Spreadsheet, error) {
	var s *Spreadsheet
	err := openFile(name, opt, func(r io.ReaderAt, size int64, opt *Options) error {
		var err error
		s, err = ReadSpreadsheet(r, size, opt)
		return err
	})
	return s, err
}

// ReadSpreadsheet reads the sheets of an OpenDocument spreadsheet:
// cells with their displayed text, typed value and formula, merged
// ranges, hidden sheets and the cells' looks. Repeated rows and cells are
// expanded, and trailing ones with neither content nor a look dropped
// (see Sheet.Rows). A file that expands to more than MaxCells cells fails
// with ErrTooLarge, and so, unless Options.MaxPartSize is negative, does
// one whose repeated cells would hold more than 128 MiB of text in all,
// not counting 128 bytes for each.
func ReadSpreadsheet(r io.ReaderAt, size int64, opt *Options) (*Spreadsheet, error) {
	return readSpreadsheet(r, size, opt, MaxCells)
}

// readSpreadsheet is ReadSpreadsheet with maxCells for MaxCells.
func readSpreadsheet(r io.ReaderAt, size int64, opt *Options, maxCells int) (*Spreadsheet, error) {
	p, err := openPkg(r, size, opt)
	if err != nil {
		return nil, err
	}
	if p.mimetype != "" && !strings.HasPrefix(p.mimetype, "application/vnd.oasis.opendocument.spreadsheet") {
		return nil, fmt.Errorf("%w: %s is not a spreadsheet", ErrFormat, p.mimetype)
	}
	body := p.content.path(nsOffice, "body", nsOffice, "spreadsheet")
	if body == nil {
		return nil, fmt.Errorf("%w: no spreadsheet body", ErrFormat)
	}
	hidden := map[string]bool{}
	if auto := p.content.child(nsOffice, "automatic-styles"); auto != nil {
		for _, st := range auto.kids {
			if st.is(nsStyle, "style") && st.attr(nsStyle, "family") == "table" &&
				st.child(nsStyle, "table-properties").attr(nsTable, "display") == "false" {
				hidden[st.attr(nsStyle, "name")] = true
			}
		}
	}
	ss := &Spreadsheet{}
	looks := newCellStyles(newStyles(p))
	budget, copies, work := maxCells, maxCopied, maxCells
	if p.unlimited() {
		copies = math.MaxInt
	}
	var empty [][]lookRows // each sheet's, for when the content is read
	for _, t := range body.kids {
		if !t.is(nsTable, "table") {
			continue
		}
		sh := &Sheet{Name: t.attr(nsTable, "name"), Hidden: hidden[t.attr(nsTable, "style-name")]}
		rows, err := readRows(t, sh, looks, &budget, &copies, &work)
		if err != nil {
			return nil, err
		}
		ss.Sheets = append(ss.Sheets, sh)
		empty = append(empty, rows)
	}
	// Content comes first: looks get what it leaves of MaxCells.
	for i, sh := range ss.Sheets {
		addLooks(sh, empty[i], &budget)
	}
	return ss, nil
}

// tableReader reads the rows of one table.
type tableReader struct {
	sh      *Sheet
	looks   *cellStyles
	columns columnStyles
	budget  *int
	// copies is the bytes of text that repeated cells and rows may still
	// hold besides the first, past freeCopied in each.
	copies *int
	empty  int // empty rows not yet appended
	blanks emptyLooks
}

// copied takes n repeats of size bytes off copies.
func (tr *tableReader) copied(n, size int) error {
	if size > 0 && n > *tr.copies/size {
		return ErrTooLarge
	}
	*tr.copies -= n * size
	return nil
}

// copySize is what a copy of a cell takes off tableReader.copies.
func (c *Cell) copySize() int { return max(len(c.Text)+len(c.Value)+len(c.Formula)-freeCopied, 0) }

// readRows reads a table's cells with content into sh.Rows, and returns
// the looks of those without, for addLooks.
func readRows(e *node, sh *Sheet, looks *cellStyles, budget, copies, work *int) ([]lookRows, error) {
	tr := &tableReader{sh: sh, looks: looks, budget: budget, copies: copies}
	tr.columns.add(e, looks, 0)
	tr.blanks = emptyLooks{columns: tr.columns.styled(), work: work}
	if err := tr.rows(e); err != nil {
		return nil, err
	}
	// Trailing empty rows (sheets often end with one repeated a million
	// times to fill the grid) are not appended.
	return tr.blanks.rows, nil
}

func (tr *tableReader) rows(e *node) error {
	sh, budget, empty := tr.sh, tr.budget, &tr.empty
	for _, k := range e.kids {
		switch {
		case k.is(nsTable, "table-header-rows"), k.is(nsTable, "table-rows"), k.is(nsTable, "table-row-group"):
			if err := tr.rows(k); err != nil {
				return err
			}
		case k.is(nsTable, "table-row"):
			row, err := tr.row(k)
			if err != nil {
				return err
			}
			rep := 1
			if n, err := strconv.Atoi(k.attr(nsTable, "number-rows-repeated")); err == nil && n > 1 {
				rep = n
			}
			tr.blanks.endRow(rep, len(row) > 0)
			if len(row) == 0 {
				// Empty rows count only when content follows. rep is
				// clamped first so the sum cannot wrap (#393).
				*empty = min(*empty+min(rep, 1<<21), 1<<21)
				continue
			}
			if *empty > *budget {
				return ErrTooLarge
			}
			*budget -= *empty
			for ; *empty > 0; *empty-- {
				sh.Rows = append(sh.Rows, nil)
			}
			if rep > *budget/len(row) {
				return ErrTooLarge
			}
			*budget -= rep * len(row)
			if rep > 1 {
				size := 0
				for i := range row {
					size += row[i].copySize()
				}
				if err := tr.copied(rep-1, size); err != nil {
					return err
				}
			}
			for i := 0; i < rep; i++ {
				if i == 0 {
					sh.Rows = append(sh.Rows, row)
				} else {
					sh.Rows = append(sh.Rows, append([]Cell(nil), row...))
				}
			}
		}
	}
	return nil
}

func (tr *tableReader) row(e *node) ([]Cell, error) {
	budget := tr.budget
	// The row's default is looked up once, for the first cell that
	// needs it.
	rowStyle := e.attr(nsTable, "default-cell-style-name")
	var rowLook *CellStyle
	rowFound := false
	var row []Cell
	pending := 0 // empty cells not yet appended
	// look returns the style of a cell that it or its row names.
	look := func(name string) (*CellStyle, bool) {
		if name != "" {
			return tr.looks.get(name), true
		}
		if rowStyle == "" {
			return nil, false
		}
		if !rowFound {
			rowLook, rowFound = tr.looks.get(rowStyle), true
		}
		return rowLook, true
	}
	for _, c := range e.kids {
		covered := c.is(nsTable, "covered-table-cell")
		if !c.is(nsTable, "table-cell") && !covered {
			continue
		}
		cell := readCell(c)
		cell.Covered = covered
		rep := 1
		if n, err := strconv.Atoi(c.attr(nsTable, "number-columns-repeated")); err == nil && n > 1 {
			rep = n
		}
		if cell == (Cell{}) {
			own, named := look(c.attr(nsTable, "style-name"))
			tr.blanks.blank(len(row)+pending, rep, named, own)
			pending += min(rep, 1<<20) // clamped so the sum cannot wrap (#393)
			if pending > 1<<20 {
				pending = 1 << 20 // beyond the last column; only matters if content follows
			}
			continue
		}
		if pending > *budget || rep > *budget-pending {
			return nil, ErrTooLarge
		}
		*budget -= pending + rep
		if err := tr.copied(rep-1, cell.copySize()); err != nil {
			return nil, err
		}
		for ; pending > 0; pending-- {
			row = append(row, Cell{})
		}
		// The cell's own style, else the row's, else each column's. The
		// name is looked up here, not once per repeated cell.
		own, named := look(c.attr(nsTable, "style-name"))
		for range rep {
			cell.Style = own
			if !named {
				cell.Style = tr.columns.at(len(row))
			}
			row = append(row, cell)
		}
	}
	return row, nil
}

func readCell(c *node) Cell {
	var cell Cell
	cell.Type = c.attr(nsOffice, "value-type")
	switch cell.Type {
	case "float", "percentage", "currency":
		cell.Value = c.attr(nsOffice, "value")
		cell.Currency = c.attr(nsOffice, "currency")
	case "date":
		cell.Value = c.attr(nsOffice, "date-value")
	case "time":
		cell.Value = c.attr(nsOffice, "time-value")
	case "boolean":
		cell.Value = c.attr(nsOffice, "boolean-value")
	case "string":
		cell.Value = c.attr(nsOffice, "string-value")
	}
	cell.Formula = c.attr(nsTable, "formula")
	cell.SpanCols, _ = strconv.Atoi(c.attr(nsTable, "number-columns-spanned"))
	cell.SpanRows, _ = strconv.Atoi(c.attr(nsTable, "number-rows-spanned"))
	var paras []string
	for _, k := range c.kids {
		if k.is(nsText, "p") || k.is(nsText, "h") {
			paras = append(paras, k.textContent())
		}
	}
	cell.Text = strings.Join(paras, "\n")
	if cell.Type == "string" && cell.Value == "" {
		cell.Value = cell.Text
	}
	if cell.SpanCols == 1 {
		cell.SpanCols = 0
	}
	if cell.SpanRows == 1 {
		cell.SpanRows = 0
	}
	return cell
}
