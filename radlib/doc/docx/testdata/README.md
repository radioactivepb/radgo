# docx test data

- `footnotes.docx`, `ComplexNumberedLists.docx`, `delins.docx`,
  `heading123.docx`: from Apache POI's test data
  (`test-data/document`), Apache License 2.0.
- `*.md`: goldens written by `go test -run Golden -update`, checked
  against `pandoc -t gfm` (lists, numbering restarts and notes agree).
- `fuzz/`: fuzz corpus entries.

A bigger corpus (pandoc's `test/docx` files and more of POI's) runs with
`DOCX_CORPUS=dir go test -run CorpusPandoc` when pandoc is installed.
- `interop/lo-headers.docx`: LibreOffice's re-save (soffice
  --convert-to docx) of the document headerDoc in section_test.go writes;
  made from this package's own output, so under the radgo licence.

Word-shaped test documents (sections, headers, fields, comments, text
boxes) are written by hand in the tests (wordFiles in section_test.go),
following ECMA-376 and the structure Word saves; no file saved by Word is
included. Tests that run LibreOffice skip unless SOFFICE names the soffice
binary.
