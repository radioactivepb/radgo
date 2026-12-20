package odf

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/doc/docx"
)

func mfTable(rows, cols int, inner string) string {
	return `<table:table><table:table-row table:number-rows-repeated="` + strconv.Itoa(rows) + `"><table:table-cell table:number-columns-repeated="` + strconv.Itoa(cols) + `">` + inner + `</table:table-cell></table:table-row></table:table>`
}

func mfCountCells(bs []docx.Block) int {
	n := 0
	for _, b := range bs {
		if t, ok := b.(*docx.Table); ok {
			for _, r := range t.Rows {
				for _, c := range r.Cells {
					n += 1 + mfCountCells(c.Blocks)
				}
			}
		}
	}
	return n
}

func TestRepeatedCellsShared(t *testing.T) {
	d, err := mfRead(t, mfODT(t, "", mfTable(100, 64, `<text:p>x</text:p>`), nil))
	if err != nil {
		t.Fatal(err)
	}
	tbl := d.Blocks[0].(*docx.Table)
	if len(tbl.Rows) != 100 || len(tbl.Rows[0].Cells) != 64 {
		t.Fatalf("got %d rows of %d cells", len(tbl.Rows), len(tbl.Rows[0].Cells))
	}
	if &tbl.Rows[0].Cells[0].Blocks[0] != &tbl.Rows[99].Cells[63].Blocks[0] {
		t.Error("repeated cells do not share their content")
	}
}

func TestNestedRepeatedTablesBounded(t *testing.T) {
	inner := `<text:p>x</text:p>`
	for range 3 { // 6400^3 cells if expanded
		inner = mfTable(100, 64, inner)
	}
	_, err := mfRead(t, mfODT(t, "", inner, nil))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if !strings.Contains(err.Error(), "document too large") {
		t.Errorf("message %q is not generic", err)
	}
	// Two levels is 6400*6401 cells, also over the budget.
	inner = mfTable(100, 64, mfTable(100, 64, `<text:p>x</text:p>`))
	if _, err := mfRead(t, mfODT(t, "", inner, nil)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("two levels: err = %v, want ErrTooLarge", err)
	}
	// One level is fine.
	if _, err := mfRead(t, mfODT(t, "", mfTable(100, 64, `<text:p>x</text:p>`), nil)); err != nil {
		t.Fatal(err)
	}
}
