# odf test data

- `sample.odt`, `sample.fodt`: LibreOffice 24.2 conversions
  (`soffice --headless --convert-to odt`/`fodt`) of a DOCX that doc/docx
  wrote from Markdown (headings, formatting, nested and numbered lists,
  quote, code block, tables, image, footnote, endnote).
- `formats.ods`: LibreOffice's conversion of doc/xlsx's
  `testdata/formats.xlsx`; `formats.csv` is the same workbook as
  LibreOffice shows it.

Bigger checks: `ODT_CORPUS=dir` compares text with `pandoc -f odt` (the
doc/docx corpus converted with LibreOffice works well), and
`ODS_CORPUS=dir` compares cells with LibreOffice CSV exports in
`dir/csv` (see `TestCorpusLibreOffice`).
