// Package odf reads OpenDocument text documents and spreadsheets (.odt,
// .ods, their templates, and the flat XML .fodt and .fods), as written
// by LibreOffice, OpenOffice, Google Docs and Microsoft Office.
//
// Text documents are read into the doc/docx document model, which gives
// plain text, Markdown and DOCX output for free:
//
//	d, err := odf.ReadTextFile("letter.odt", nil)
//	if err != nil { ... }
//	fmt.Print(d.Markdown(nil)) // or d.Text(), or d.Write(f) for .docx
//
// Spreadsheets give each sheet's cells with the text the saving
// application displayed, the typed value and the formula:
//
//	ss, err := odf.ReadSpreadsheetFile("budget.ods", nil)
//	rows := ss.Sheets[0].Strings()
//
// Not supported: presentations and drawings, writing, encrypted files,
// and recalculating formulas.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package odf
