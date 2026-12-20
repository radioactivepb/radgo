# Bug hunt: doc/ and cad/ (wt-10)

### docx.Read panics on a styles, numbering, footnotes or endnotes part whose root element is not the expected one
- Package/file:line: doc/docx/read.go:158 (readStyles `st.kids`), :195 (readNumbering `n.kids`), :253 (readNotes `notes.kids`)
- Severity: high (panic on untrusted input from a 200-byte part)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: `root.child("styles")` / `child("numbering")` / `child(kind+"s")` returns nil when the part's root element has another name (or the part is empty XML). The code then dereferences `.kids` on the nil *elem. elem methods are nil-safe, but direct field access is not. Read has no recover, so any DOCX whose styles.xml is `<other/>` crashes the caller.
- Repro: doc/docx/zz_bughunt_test.go, TestBHStylesWrongRoot, TestBHNumberingWrongRoot, TestBHNotesWrongRoot (package with relationship to styles.xml/numbering.xml/footnotes.xml whose content is `<other/>`). `go test -count=1 -run TestBHStylesWrongRoot ./doc/docx` -> panic: nil pointer dereference at read.go:158 (195, 253 for the others).
- Suggested fix: `if st == nil { return }` after each child lookup.

### docx.Read re-reads and retains an image once per reference (memory amplification, 39000x)
- Package/file:line: doc/docx/read.go:751 image() (rd.pkg.Read per call), called from drawing()/vml()
- Severity: high
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: every `<w:drawing>`/VML reference to the same image part calls `pkg.Read` again and stores a fresh copy in Image.Data. MaxPartSize bounds only one part, not the sum. A 5 KB file with one 4 MiB zero image referenced 50 times retains 200 MiB; with a 512 MiB part and a few thousand references (the 4M-node cap allows ~500k) memory is unbounded. Nothing is shared or cached.
- Repro: TestBHImageAmplification: 50 refs to a 4 MiB image, file 5360 bytes, retained 209715200 bytes (39126x file size). `go test -count=1 -run 'TestBHImageAmplification$' -v ./doc/docx`.
- Suggested fix: cache image bytes by target in the reader (share the slice), and add a total image-bytes budget (error or nil Data past it).

### xlsx Row.Strings / Sheet.ReadAll panic when a row's cells are not in column order
- Package/file:line: doc/xlsx/read.go Row.Strings (read.go:388 `out := make([]string, r.Cells[len(r.Cells)-1].Col+1)` then `out[c.Col]`), also the ReadAll budget (read.go:695) which sizes by the last cell
- Severity: high (panic on untrusted input)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: readCell takes each cell's column from its `r` attribute and readRow appends cells in file order, with no ordering check. Row.Strings sizes the slice by the LAST cell's column, assuming ascending order. A row `<c r="C1"/><c r="A1"/>` gives a slice of length 1 and then indexes [2]. ReadAll calls Strings, so one crafted worksheet crashes any caller. The ReadAll budget has the same assumption (a huge column first, small last, under-counts the padded width).
- Repro: doc/xlsx/zz_bughunt_test.go TestBHCellsOutOfOrder (worksheet with row 1 holding C1 then A1, both inlineStr). `go test -count=1 -run TestBHCellsOutOfOrder ./doc/xlsx` -> panic: index out of range [2] with length 1 in Row.Strings.
- Suggested fix: compute the maximum Col over all cells in Strings and the budget (or sort/reject out-of-order cells in readRow).

### odf.ReadText copies an image's bytes once per draw:image reference (same amplification as docx)
- Package/file:line: doc/odf/text.go:331 -> doc/odf/pkg.go image()/read() (no cache, no total budget)
- Severity: high
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: each `draw:image` pointing at the same package file re-reads and re-allocates it; MaxPartSize (default 256 MiB) bounds one part only. A 4.7 KB ODT with one 4 MiB zero image referenced 50 times retains 200 MiB; scaling the image to 256 MiB and the reference count to thousands exhausts memory.
- Repro: doc/odf/zz_bughunt_test.go TestBHImageAmplification: `go test -count=1 -run TestBHImage -v ./doc/odf` -> "file 4762 bytes, retained 209715400".
- Suggested fix: cache by href and share the slice; add a total image-bytes budget.

### pdf cmap.lookupCID misses a code when cidranges are nested or overlap
- Package/file:line: doc/pdf/cmap.go lookupCID (~line 99-108) and the sort in parseCMap (`sort.Slice(c.cidR, ... hi < hi)`)
- Severity: low (real CMaps rarely nest; wrong glyph/CID or lost text when they do)
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: cidR is sorted by `hi` only; lookup binary-searches the first range with hi >= code and then scans forward only while `lo <= code`. When a later range (larger hi) starts below an earlier range's lo (nested/overlapping ranges, e.g. a 1-byte range and a numerically nested 2-byte range, or a malformed map), the scan stops at the first range whose lo > code and never reaches the one that contains the code.
- Repro: doc/pdf/zz_bughunt_test.go TestBHCIDRangeNested: cmap with `<0064> <00c8> 1000` and `<0032> <012c> 2000`; lookupCID(0x3c, 2) returns (0,false) although 0x3c is in the second range. `go test -count=1 -run TestBHCIDRangeNested -v ./doc/pdf`.
- Suggested fix: continue the scan to the end (bounded) or sort by lo and keep a running max-hi; or stop only when `lo > code` for a list sorted by lo with an interval structure.

### xlsx SheetWriter.text truncates a string longer than 32767 bytes back to its first invalid UTF-8 byte
- Package/file:line: doc/xlsx/write.go:285 text(): `t = t[:32767]; for !utf8.ValidString(t) { t = t[:len(t)-1] }`
- Severity: low (silent data loss; up to ~2.7e8 byte checks per cell)
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: the loop is meant to drop a rune cut in half by the 32767-byte limit, but it tests the whole string, so any invalid byte earlier in the string makes it trim everything after that byte (up to 32 KB of valid text is lost). Shorter strings with the same invalid byte are kept (Escape turns the byte into U+FFFD), so behaviour depends on length. Cost is O(n*(32767-pos)) for an invalid byte at pos.
- Repro: doc/xlsx/zz_bughunt_test.go TestBHLongInvalidUTF8: cell value "a"*100 + "\xff" + "b"*40000 written then read back has length 100. `go test -count=1 -run TestBHLongInvalid -v ./doc/xlsx`.
- Suggested fix: after cutting, back up only over trailing continuation bytes (`for len(t) > 0 && !utf8.RuneStart(t[len(t)-1]) ...`) or use utf8.DecodeLastRuneInString.

### odf.ReadText panics on style:text-position containing only whitespace
- Package/file:line: doc/odf/styles.go apply() (~line 160): `f := strings.Fields(v)` after `v != ""`, then `f[0]`
- Severity: high (panic on untrusted input)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: `style:text-position=" "` is non-empty but has no fields, so `f[0]` is an index out of range. Any ODT whose automatic or named text style has a blank text-position crashes ReadText (no recover).
- Repro: doc/odf/zz_bughunt_test.go TestBHTextPositionBlank (content.xml with a text style `style:text-position=" "` used by a span). `go test -count=1 -run TestBHTextPositionBlank ./doc/odf` -> panic: index out of range [0] with length 0 in (*styles).apply.
- Suggested fix: `if len(f) > 0 { ... }`.

### xlsx FormatNumber: super-linear time in the format code length, parsed again for every cell, no cap on code length
- Package/file:line: doc/xlsx/numfmt.go FormatNumber/formatNum (called from read.go Cell.String per cell); format codes come from styles.xml numFmt/@formatCode (read.go readStyles) with no length limit
- Severity: medium (CPU DoS from a tiny file: the code compresses about 1000:1)
- Labels: bug, security
- Status: CONFIRMED (test, timing)
- What is wrong: a number format such as `0.` followed by N zeros costs about O(N^1.6) per call (0.03 s at N=8000, 0.8 s at N=64000, extrapolated about a minute at N=1M), and Cell.String() / Row.Strings() / ReadAll() re-parse the code for every cell using that style. An XLSX of a few KB with one huge formatCode and a few thousand cells keeps a caller busy for hours. Excel itself limits format codes to 255 characters.
- Repro: doc/xlsx/zz_bughunt2_test.go TestBHFormatScaling: `go test -count=1 -run TestBHFormatScaling -v ./doc/xlsx` prints `0.zeros n=8000 30ms ... n=32000 264ms ... n=64000 816ms` (each a single FormatNumber(1234.5678, code, false)).
- Suggested fix: in readStyles ignore (treat as General) codes longer than a bound (Excel's 255, or a few KiB) and/or cache parsed sections per code.

### docx.Read panics on `<w:sdt>` without `<w:sdtContent>` (block level and inline)
- Package/file:line: doc/docx/read.go:332 (`rd.blocks(k.child("sdtContent"), rels)`, deref at :314 `range e.kids`) and :493 (`rd.inline(k.child("sdtContent"), ...)`, deref at :469)
- Severity: high (panic on untrusted, schema-legal input: sdtContent is optional)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: child() returns nil when the content control has no sdtContent; blocks() and inline() range over `e.kids` of that nil *elem, which is a nil pointer dereference (only the methods are nil-safe, not field access). A body containing `<w:sdt><w:sdtPr/></w:sdt>` crashes Read.
- Repro: doc/docx/zz_bughunt_test.go TestBHSdtNoContentBlock (body with `<w:sdt><w:sdtPr/></w:sdt>`) and TestBHSdtNoContentInline (same inside `<w:p>`). `go test -count=1 -run 'TestBHSdtNoContent' ./doc/docx` -> nil pointer dereference at read.go:314 / :469.
- Suggested fix: `if e == nil { return nil }` at the top of blocks() and inline().

### odf.ReadText panics on `text:note` without `text:note-body`
- Package/file:line: doc/odf/text.go:278 (`t.blocks(k.child(nsText, "note-body"), nil)`), deref at :129 `range e.kids`
- Severity: high (panic on untrusted input)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: a footnote/endnote element lacking its note-body child passes a nil *node to blocks(), which ranges over `e.kids`.
- Repro: doc/odf/zz_bughunt_test.go TestBHNoteWithoutBody. `go test -count=1 -run TestBHNoteWithoutBody ./doc/odf` -> nil pointer dereference at text.go:129.
- Suggested fix: nil check at the top of (*textReader).blocks.

### odf.ReadText: repeated rows/cells are re-parsed per repeat and nest multiplicatively (no total budget): 500-byte file -> billions of cells
- Package/file:line: doc/odf/text.go table() lines ~385-411 (rows repeated up to 100, `rep = min(n, 100)`) and row() lines ~418-440 (columns repeated up to 64, `t.blocks(c, nil)` called once per repeat, so images are re-read from the zip each time and footnotes get new IDs each time). The only cap is 10000 rows per table; ReadSpreadsheet has a cell budget (MaxCells) but ReadText does not.
- Severity: high (memory/CPU DoS from a tiny file)
- Labels: bug, security
- Status: CONFIRMED (test; multiplication shown at reduced inner size, full size extrapolated)
- What is wrong: a cell may hold a table, whose cell holds a table, and so on (XML depth cap is 512). Each level multiplies by 100 x 64 = 6400 cells, each fully re-parsed. Two levels is 41 million table cells (several GB); three levels about 2.6e11. A cell with an image inside multiplies the image bytes the same way (the bytes are re-read per copy), so 6400 copies of a 256 MiB part from one draw:image.
- Repro: doc/odf/zz_bughunt_test.go TestBHNestedRepeatedTables: depth 1 file 469 bytes -> 6400 cells; depth 2 with a 3x3 inner table, 480 bytes -> 64000 cells (6400 x (1+9)). With the allowed 100x64 inner level it would be 6400 x 6401 = 41M. `go test -count=1 -run TestBHNestedRepeatedTables -v ./doc/odf`.
- Suggested fix: parse a repeated cell/row once and share the resulting blocks (or copy shallowly), and add a total cell/node budget to ReadText like MaxCells in ReadSpreadsheet.

## Notes on things checked and found sound
- doc/internal/opc, doc/epub, doc/rtf (scaling probes of 18 constructs were linear), doc/pdf writer/num formatting/security (RC4/AES/R6 hash), page tree, textlayout (linear in char count), cad/dxf reader and writer, cad/drawing colour/lineweight: no confirmed defects beyond the above. Fuzzed 75 s each with the existing harnesses (cad/dwg FuzzRead, cad/dxf FuzzRead, doc/odf FuzzReadSpreadsheet, doc/epub FuzzOpen): no crash (machine was loaded, so few execs).
- Existing FuzzRead harnesses for docx/odf text did not catch the nil-deref family (wrong-root styles/numbering/notes, sdt without sdtContent, note without body, blank text-position) because their seeds do not contain those shapes; adding such seeds would be cheap.
- Minor, not filed as findings: cad/dxf Read keeps layers/styles that differ only in case (`entry("L", name)` is case-sensitive) though DXF names are case-insensitive; opc.Rels does not percent-decode internal Targets (OPC part names are URIs), so a relationship to "my%20image.png" will not find the zip entry "my image.png"; rtf hyperlink() uses strings.Index(strings.ToUpper(instr), "HYPERLINK") whose byte offset can differ from instr when the first field spells HYPERLINK with a Kelvin sign (wrong URL, no panic).

## Coverage
- Read closely: doc/internal/opc/opc.go, doc/docx/read.go + xmltree.go + write.go, doc/xlsx/read.go + ref.go + write.go (cells, styles hooks), doc/odf/pkg.go + ods.go + styles.go + text.go (tables/notes/frames), doc/epub/read.go + toc.go + write.go (first 200 lines), doc/rtf/rtf.go + words.go (table/list/pict/note parts), doc/pdf/cmap.go + security.go + writer.go + wimage.go + object.go Format + page.go loadPages + filter.go plan/rawData, cad/dxf/reader.go + writer.go (string/number encoding), cad/drawing/color.go + BulgeArc and table helpers.
- Skimmed: doc/xlsx/numfmt.go (timing only), doc/docx/markdown.go, cad/dwg (fuzz only), cad/cleanup (existing fuzzers only), cad/internal/arcsweep, doc/pdf textlayout (timing probe).
- Not reached: doc/markdown (three earlier audits; not re-read), doc/pdf reader.go/repair.go/lexer.go/interp.go/font.go/glyphs.go/content.go (earlier audits; only probed), doc/pdf filter decoders (LZW/CCITT/predictors), cad/dwg read.go/bits/bitread internals, cad/dxf ocs.go, doc/xlsx styles.go.
