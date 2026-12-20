"""Writes formats.xlsx: values x number formats, for comparing
FormatNumber with LibreOffice's display (formats.csv, made by
`soffice --headless --convert-to csv`). Needs openpyxl."""
import datetime, openpyxl

values = [0, 1, -1, 0.5, -0.5, 1234.5678, -1234.5678, 1234567.891, 0.000123, 12.3456789,
          100, 0.999, 45678.75, 45678.0, 1.5, 0.25, 36526.5, 60, 61, 1e15, -0.004]
formats = ["0", "0.00", "#,##0", "#,##0.00", "0%", "0.00%", "0.00E+00", "##0.0E+0",
           "#,##0 ;(#,##0)", "#,##0.00;[Red](#,##0.00)", "0.0#", "#.##", "000-0000",
           "$#,##0.00", "#,##0.00 \"USD\"", "0.0,", "#,##0,,\"M\"", "[>=1000]#,##0;0.0",
           "0;-0;\"zero\"", "yyyy-mm-dd", "m/d/yy", "d-mmm-yy", "mmmm d, yyyy", "dddd",
           "h:mm AM/PM", "hh:mm:ss", "[h]:mm:ss", "mm:ss.0", "yyyy-mm-dd hh:mm", "\\$0.00",
           "0.00_);(0.00)", "@", "General", "mmm-yy", "h:mm:ss AM/PM", "?.??", "0 \"items\"", "# ?/?", "# ??/??", "?/16", "0.00\\%"]
wb = openpyxl.Workbook()
ws = wb.active
ws.title = "Formats"
for r, v in enumerate(values, start=1):
    for c, f in enumerate(formats, start=1):
        cell = ws.cell(row=r, column=c, value=v)
        cell.number_format = f
wb.save("formats.xlsx")
