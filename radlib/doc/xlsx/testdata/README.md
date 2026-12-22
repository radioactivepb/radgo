# xlsx test data

- `formats.xlsx` and `formats.csv`: made by `gen_formats.py` (openpyxl)
  and LibreOffice 24.2 (`soffice --headless --convert-to 'csv:Text - txt -
  csv (StarCalc):44,34,76,1,,1033,false,true,true' formats.xlsx`, which
  writes cells as shown).
- `shared_formulas.xlsx`, `InlineStrings.xlsx`, `Booleans.xlsx`: from
  Apache POI's test data (`test-data/spreadsheet`), Apache License 2.0.
  More of that directory makes a good corpus for `TestCorpusLibreOffice`
  (`XLSX_CORPUS`).
- `interop/lo-rules.xlsx`: LibreOffice's re-save (soffice --convert-to
  xlsx) of the workbook rulesWorkbook in rules_test.go writes; made from
  this package's own output, so under the radgo licence.
- `interop/lo-media.xlsx`: LibreOffice's re-save of the workbook
  mediaWorkbook in images_test.go writes (images and notes); made from
  this package's own output, so under the radgo licence.

Excel-shaped test workbooks (conditional formats, validations, images,
notes) are written by hand in the tests (excelFiles in rules_test.go),
following ECMA-376 and the structure Excel saves; no file saved by Excel
is included. Tests that run LibreOffice skip unless SOFFICE names the
soffice binary.
