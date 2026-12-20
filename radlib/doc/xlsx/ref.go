package xlsx

import (
	"fmt"
	"strconv"
	"strings"
)

// Max sheet size in Excel.
const (
	MaxRows = 1 << 20 // 1,048,576
	MaxCols = 1 << 14 // 16,384 (column XFD)
)

// ColumnName returns the letters of a column, from 0: 0 is "A", 26 is
// "AA".
func ColumnName(col int) string {
	if col < 0 {
		return ""
	}
	var b [8]byte
	i := len(b)
	for col >= 0 {
		i--
		b[i] = byte('A' + col%26)
		col = col/26 - 1
	}
	return string(b[i:])
}

// CellName returns the A1-style name of a cell, from 0-based column and
// row: CellName(0, 0) is "A1".
func CellName(col, row int) string { return ColumnName(col) + strconv.Itoa(row+1) }

// ParseCell parses an A1-style cell name (dollar signs allowed) into
// 0-based column and row.
func ParseCell(name string) (col, row int, err error) {
	s := strings.ReplaceAll(name, "$", "")
	i := 0
	col = 0
	for i < len(s) && i < 4 {
		c := s[i] | 0x20 // lower case
		if c < 'a' || c > 'z' {
			break
		}
		col = col*26 + int(c-'a'+1)
		i++
	}
	if i == 0 || i == len(s) || col > MaxCols {
		return 0, 0, fmt.Errorf("xlsx: bad cell name %q", name)
	}
	row, err = strconv.Atoi(s[i:])
	if err != nil || row < 1 || row > MaxRows || s[i] == '+' || s[i] == '-' {
		return 0, 0, fmt.Errorf("xlsx: bad cell name %q", name)
	}
	return col - 1, row - 1, nil
}

// Range is a rectangle of cells, with 0-based inclusive corners.
type Range struct {
	FromCol, FromRow, ToCol, ToRow int
}

// ParseRange parses "A1:C3" or a single cell "B2".
func ParseRange(s string) (Range, error) {
	a, b, ok := strings.Cut(s, ":")
	c0, r0, err := ParseCell(a)
	if err != nil {
		return Range{}, err
	}
	c1, r1 := c0, r0
	if ok {
		if c1, r1, err = ParseCell(b); err != nil {
			return Range{}, err
		}
	}
	return Range{min(c0, c1), min(r0, r1), max(c0, c1), max(r0, r1)}, nil
}

// String returns the range in A1:C3 form.
func (r Range) String() string {
	if r.FromCol == r.ToCol && r.FromRow == r.ToRow {
		return CellName(r.FromCol, r.FromRow)
	}
	return CellName(r.FromCol, r.FromRow) + ":" + CellName(r.ToCol, r.ToRow)
}

// Contains reports whether the range holds the cell.
func (r Range) Contains(col, row int) bool {
	return col >= r.FromCol && col <= r.ToCol && row >= r.FromRow && row <= r.ToRow
}
