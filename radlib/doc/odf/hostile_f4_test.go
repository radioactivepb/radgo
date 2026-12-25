package odf

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"
)

// Regression tests for the 0.2.0 confirming review, pass 4 (#385, #393).

// #393: number-rows-repeated and number-columns-repeated near MaxInt
// wrapped the pending counts negative, and the MaxCells budget grew to
// about MaxInt.
func TestODSRepeatBudgetNoWrap(t *testing.T) {
	const cell = `<table:table-cell office:value-type="string"><text:p>a</text:p></table:table-cell>`
	maxInt := strconv.Itoa(math.MaxInt)
	rows := func(n string) string { return `<table:table-row table:number-rows-repeated="` + n + `"/>` }
	empties := func(n string) string { return `<table:table-cell table:number-columns-repeated="` + n + `"/>` }
	for name, body := range map[string]string{
		"rows":  rows("1") + rows(maxInt) + `<table:table-row>` + cell + `</table:table-row>`,
		"cells": `<table:table-row>` + empties("1048576") + empties(maxInt) + cell + `</table:table-row>`,
	} {
		src := `<table:table xmlns:table="` + nsTable + `" xmlns:office="` + nsOffice + `" xmlns:text="` + nsText + `">` + body + `</table:table>`
		root, err := parseTree(strings.NewReader(src), maxNodes)
		if err != nil {
			t.Fatal(err)
		}
		const start = 1000 // small, so the clamped counts are refused at once
		budget := start
		copies, work := maxCopied, start
		_, err = readRows(root.kids[0], &Sheet{}, nil, &budget, &copies, &work)
		if err != nil && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: err = %v", name, err)
		}
		if budget < 0 || budget > start {
			t.Errorf("%s: cell budget went from %d to %d", name, start, budget)
		}
	}
}

// #385: isCodeFont runs for every style applied, so it examines a bounded
// prefix of the font name.
func TestCodeFontNameScanBound(t *testing.T) {
	if !isCodeFont("Courier New") || isCodeFont("Times New Roman") {
		t.Fatal("isCodeFont misclassifies ordinary names")
	}
	if isCodeFont(strings.Repeat("A", maxFontNameScan) + "Courier") {
		t.Fatal("isCodeFont examined past maxFontNameScan bytes")
	}
}
