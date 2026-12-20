# xlsx test data

- `formats.xlsx` and `formats.csv`: made by `gen_formats.py` (openpyxl)
  and LibreOffice 24.2 (`soffice --headless --convert-to 'csv:Text - txt -
  csv (StarCalc):44,34,76,1,,1033,false,true,true' formats.xlsx`, which
  writes cells as shown).
- `shared_formulas.xlsx`, `InlineStrings.xlsx`, `Booleans.xlsx`: from
  Apache POI's test data (`test-data/spreadsheet`), Apache License 2.0.
  More of that directory makes a good corpus for `TestCorpusLibreOffice`
  (`XLSX_CORPUS`).
