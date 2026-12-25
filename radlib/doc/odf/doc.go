// Package odf reads and writes OpenDocument text documents and
// spreadsheets (.odt, .ods; it reads their templates and the flat XML
// .fodt and .fods too), as written by LibreOffice, OpenOffice, Google
// Docs and Microsoft Office.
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
// # Writing
//
// WriteText writes a docx.Document as an OpenDocument text file (.odt),
// so a document read from DOCX, ODT or Markdown can be saved for users
// without Office; Spreadsheet.Write writes an .ods file:
//
//	err := odf.WriteText(f, d)
//	err = ss.Write(f)
//
// Both write the parts ReadText and ReadSpreadsheet read. A written file
// reads back to the same model, except for what WriteText says it leaves
// out and the Style of cells without content, which ReadSpreadsheet does
// not give. Text documents have their comments,
// headers and footers, and spreadsheet cells their looks (CellStyle),
// read and written. WriteFlatText and
// Spreadsheet.WriteFlat write the flat XML forms (.fodt, .fods).
// (Experimental: comments, headers, footers, cell styles and flat writing
// are new in 0.6.)
//
// Not supported: presentations and drawings, encrypted files, and
// recalculating formulas.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what this documentation or a
// symbol's documentation marks experimental.
package odf
