// Package xlsx reads and writes Excel workbooks (.xlsx, Office Open XML
// SpreadsheetML).
//
// # Reading
//
// Open or OpenFile reads the sheet list, shared strings and styles; a
// sheet's cells are read when asked for, row by row with Sheet.Rows (so
// big sheets need not fit in memory) or all at once with Sheet.ReadAll:
//
//	wb, err := xlsx.OpenFile("report.xlsx", nil)
//	if err != nil { ... }
//	defer wb.Close()
//	rows, err := wb.Sheets[0].ReadAll() // [][]string, as Excel shows them
//
// A Cell holds the stored value, its type, its formula and its number
// format. Cell.String formats numbers the way Excel shows them in the
// en-US locale (FormatNumber: digit placeholders, thousands separators,
// percentages, fractions, scientific notation, conditions and sections,
// dates and times, elapsed times), and Cell.Time converts dates. Shared
// formulas are expanded with their references moved, so every formula
// cell has its own formula text. Formula results are the values Excel
// saved; nothing is recalculated.
//
// # Writing
//
// NewWriter starts a workbook; NewSheet adds sheets, and WriteRow writes
// rows of Go values: strings, numbers, bools, time.Time, Formula, Link,
// and Styled to give a value a Style (fonts, colours, fills, borders,
// alignment, number formats). Sheets can merge cells, freeze panes, add
// filter buttons and set or fit column widths:
//
//	w := xlsx.NewWriter(file, nil)
//	s, _ := w.NewSheet("Sales")
//	s.WriteStyledRow(&xlsx.Style{Bold: true}, "Item", "Qty", "Price")
//	s.WriteRow("Apple", 3, 0.5)
//	s.FreezePanes(1, 0)
//	err := w.Close()
//
// # Conditional formatting and data validation
//
// Sheet.ConditionalFormats and Sheet.Validations read a sheet's rules
// (cell comparisons, formulas, colour scales, data bars; list, number,
// date, time, text-length and custom validations, including lists from
// other sheets); SheetWriter.AddConditionalFormat and AddValidation write
// them. (Experimental: new in 0.3.) Icon sets, rules on text, the top or
// bottom values, the average, duplicates, blanks, errors and dates are
// read and written too. (Experimental: new in 0.6.)
//
// # Images and comments
//
// Sheet.Images reads a sheet's pictures with their anchors (one-cell,
// two-cell and absolute) and data; Sheet.Comments reads its cell
// comments (notes, and the plain text Excel saves with threaded
// comments). SheetWriter.AddImage places PNG and JPEG pictures and
// AddComment adds notes, written with the VML drawing Excel needs to show
// them. (Experimental: new in 0.3.)
//
// Sheet.Threads reads the threaded comments of Excel 365, with their
// replies and resolved state, and SheetWriter.AddThread writes them.
// (Experimental: new in 0.6.)
//
// A CellImage given to WriteRow is a picture that is the cell's value
// (Excel 365's "Place in Cell"), which Sheet.CellImages reads. Only Excel
// 365 shows these; other programs show #VALUE!. (Experimental: new in
// 0.6.)
//
// Not supported: charts, pivot tables, shapes, pictures inside groups,
// mentions in threaded comments, the Excel 2010 rule extensions (their icon
// sets and data bar settings), encryption and the binary .xls and .xlsb formats. CSV is the standard library's encoding/csv.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what this documentation or a
// symbol's documentation marks experimental.
package xlsx
