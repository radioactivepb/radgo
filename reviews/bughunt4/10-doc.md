# Bug hunt 4: doc/ and cad/ (worker 10, model Sonnet 5.5)

Base 99260141. Scope: doc/{docx,xlsx,odf,pdf,rtf,epub,markdown,internal} and cad/{dxf,dwg,drawing,cleanup}. Repro tests: repro-tests/doc/xlsx/zz_b4_doc_test.go, repro-tests/cad/cleanup/zz_b4_doc_test.go. JSON: findings/doc.json.

## Findings
- DOC-1 (medium, security) doc/xlsx: Cell.String / Row.Strings / Sheet.ReadAll / FormatNumber panic on a number that rounds past MaxFloat64 (numfmt.go general -> sci, exp[0] on ""). The Writer's own output of math.MaxFloat64 cannot be read back.
- DOC-2 (medium) doc/xlsx: TimeSerial uses time.Duration, which saturates at 292 years: every date after 2192-04-09 gets serial 106752 (9999-12-31 is written and read back as 2192-04-09).
- DOC-3 (low) doc/xlsx: Writer stores CR raw; reads back as LF (should be _x000D_).
- DOC-4 (low) doc/xlsx: #285 fix caps only the reader; exported FormatNumber with a long "0.000..." code is quadratic (hunt 3 TestBHHugeFormatCode still does not finish).
- DOC-5 (low) cad/cleanup: Piece.Flatten gives 4 chords for a huge-radius circle when tol/r < ~1e-16 (acos(1-x) underflow); tighter tol gives fewer points than a looser one.

## Hunt 3 fix check
Copied doc/{docx,odf,pdf,xlsx} repro tests. docx: its repro was already merged into malformed_b3_test.go (duplicate helper names); the package's tests pass. pdf: pass. xlsx: BHFormatScaling, BHCellsOutOfOrder, BHLongInvalidUTF8 pass; BHHugeFormatCode FAILS/hangs (DOC-4: the #285 fix is reader-only). odf: BHTextPositionBlank, BHNoteWithoutBody, BHNestedRepeatedTables pass; BHImageAmplification "fails" only because the test sums len(Image.Data) and the #281 fix deliberately shares one slice among references (09802047), so memory is not amplified: stale test, not a bug.

## What was probed and found clean
- cad/dxf: random-value writer fuzz (3000 drawings x 2 versions, extremes incl. 1e300/5e-324/-0, all entity kinds) all re-readable; string round trip over 6 versions (newline/CR/NUL/control/bidi/unicode in text and layer names): changes are the documented sanitising; structured group fuzz of the reader (20000 inputs incl. INSERT/POINT, huge/NaN/overflow values) no panic/slow input and Write after Read always succeeds.
- cad/dwg: 780k byte-mutations of a written file: no panic or slow read (CRC rejects most, so depth is limited).
- cad/cleanup: 30 s random Join/Merge*/Purge/Union/Fit/BezierToArc/ArcsFromSegments with NaN/Inf/huge/denormal inputs: no panic, no slow call.
- doc/docx: structured XML fuzz (40 s, document/styles/numbering/footnotes/endnotes with image and hyperlink rels), plus read->Write->read: clean; text round trip of 30 odd strings clean (only XML noncharacters dropped).
- doc/odf: structured fuzz of ReadText and ReadSpreadsheet (40 s): clean.
- doc/xlsx: format-code fuzz (200k random codes x 28 values x 2 date systems): only the DOC-1 panic. Hostile sheets (far cell, sparse wide rows, huge merge, shared string reuse, 100k rows, bad refs): bounded.
- doc/rtf: structured fuzz 30 s clean. doc/pdf: writer with odd strings and extreme/NaN numbers in every drawing call: output opens, not repaired, titles round trip; FuzzOpen 50 s clean.

## Suspected / not filed
- doc/xlsx ReadAll on a 12 KB file with 2000 cells in column XFD allocates about 800 MB before returning ErrTooLarge (documented MaxReadAllCells = 16M cells; the cap is checked after padding rows). By design but a large transient allocation.
- doc/xlsx NewSheet accepts names with control characters (U+0000/U+0001) that read back with them stripped (sheet "x\x00" becomes "x"). Excel rejects such names; low.
- cad/dxf text value "%%c" or `\U+0041` is expanded on read (AutoCAD semantics): a literal such text does not round trip. Documented-style behaviour.
