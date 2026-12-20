# docx test data

- `footnotes.docx`, `ComplexNumberedLists.docx`, `delins.docx`,
  `heading123.docx`: from Apache POI's test data
  (`test-data/document`), Apache License 2.0.
- `*.md`: goldens written by `go test -run Golden -update`, checked
  against `pandoc -t gfm` (lists, numbering restarts and notes agree).
- `fuzz/`: fuzz corpus entries.

A bigger corpus (pandoc's `test/docx` files and more of POI's) runs with
`DOCX_CORPUS=dir go test -run CorpusPandoc` when pandoc is installed.
