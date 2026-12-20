# 2.0 confirming hunt, pass 4: LIBPARSE (radlib-go v2 b960936b)

- **Status:** Done (with the limits listed under "Not done or not verified").
- **Role and task:** reviewer and security auditor, Fable 5.2 (claude-fable-5-2); read line by line the untrusted-input parsers that pass 3 only fuzzed or tested differentially: `doc/`, `image/` (decoders, meta, icc, svg), `font/sfnt`, `font/woff`.
- **Verdict:** Changes required. Overall risk: **High**.
- **Result:** 20 confirmed findings, each with a repro test that fails at b960936b: 8 high, 9 medium, 3 low. The bar for 2.0 (no confirmed high or medium) is not met in this area. Three are panics on input (docx, rtf, svg); the rest are CPU or memory blow-ups from small files that the fuzz targets could not find (they need structure plus size) and one limit bypass by integer wrap.
- **Evidence:** worktree `git worktree add --detach` at b960936b (removed at the end). Environment `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12`, linux/amd64 container, 4 shared cores. Repro tests: `repro-tests/radlib-go/<pkg>/zz_p4_libparse_test.go` for doc/docx, doc/odf, doc/rtf, doc/markdown, doc/pdf, font/sfnt, font/woff, image/meta, image/svg (20 findings, 21 test functions; `gofmt -l` and `go vet` clean). Every test was run and fails; the command and output are under each finding. In doc/docx, doc/rtf and image/svg one test panics, which stops the package's other tests: run those by name (the commands below do).
- **Pass-3 fixes in this area:** their tests pass at b960936b (`go test -run 'Issue|Regress|F3|Bughunt|Alias|Budget|Amplif|Limit'` in doc/docx, doc/odf, doc/rtf, doc/epub, doc/xlsx, doc/markdown, font/sfnt, font/woff, image/meta, image/svg: all ok apart from this pass's own tests). Two findings show an earlier fix was narrower than the problem: LIBPARSE-5 (#275 covered Private DICTs, not the Font DICTs that name them) and LIBPARSE-6 (#277 covered WOFF 1.0, not WOFF2 metadata).

## Findings

Most severe first. IDs follow the order of discovery, so they are not consecutive here.

| ID | Severity | Title |
|---|---|---|
| LIBPARSE-1 | high | image/svg: Rasterize panics (gfx: surface too large) on a pattern tile whose size overflows the tw*th check |
| LIBPARSE-4 | high | font/sfnt: Parse of a GPOS table is cubic: aliased lookup, subtable and pair-set offsets (8 KB font = 1.5 s) |
| LIBPARSE-7 | high | image/meta: JPEG reader allocates the declared extended-XMP length (up to 64 MiB) for every new GUID (1.2 KB file = 1 GiB) |
| LIBPARSE-10 | high | doc/docx: Read panics on a run that holds mc:AlternateContent and has no w:rPr |
| LIBPARSE-13 | high | doc/rtf: Read panics in hyperlink(): index found in strings.ToUpper(instr) is used on instr |
| LIBPARSE-14 | high | doc/docx, doc/rtf, doc/odf: isCodeFont lower-cases and searches the font name for every run (quadratic; 6 KB docx = 103 s) |
| LIBPARSE-17 | high | doc/pdf: loadPages pushes a whole /Kids array for every node before checking for repeats (172 KB PDF = 2.8 GB allocated) |
| LIBPARSE-19 | high | doc/pdf: text of a page is unbounded: one code can map to any amount of text (31 KB PDF = 25 MB of text, quadratic) |
| LIBPARSE-2 | medium | image/svg: gradient stops are resolved and copied again for every shape that uses the gradient (100 KB SVG = 3.2 s and 1.6 GB allocated) |
| LIBPARSE-3 | medium | image/svg: no budget for <image> content: each is decoded (64 megapixels allowed) and kept (85 KB SVG holds 488 MiB) |
| LIBPARSE-5 | medium | font/sfnt: Parse of a CID-keyed CFF parses every Font DICT in full; FDArray entries may alias (96 KB font = 4.5 s, quadratic) |
| LIBPARSE-8 | medium | image/meta: readHEIF copies the whole item for every Exif item it then rejects (496 KB file = 2.8 s, quadratic) |
| LIBPARSE-11 | medium | doc/docx: Markdown pads every table row to the widest row: rows x columns output (1.2 KB docx = 366 MB of Markdown) |
| LIBPARSE-15 | medium | doc/odf: ReadSpreadsheet's MaxCells budget can be wrapped to MaxInt by number-rows-repeated / number-columns-repeated |
| LIBPARSE-16 | medium | doc/markdown: with Options.Smart, closing quotes make processEmphasis quadratic (200 KB = 25 s) |
| LIBPARSE-18 | medium | doc/pdf: embedded CMap codespace ranges are uncapped and scanned five times for every code (221 KB PDF = 3.2 s, quadratic) |
| LIBPARSE-20 | medium | doc/pdf: a direct font dictionary is loaded again on every Tf (2.4 KB PDF = 3 s; 15 ms for each 9 bytes of content) |
| LIBPARSE-6 | low | font/woff: WOFF2 metadata block allocates its declared size (up to MaxSize, 256 MiB) before decompressing (53-byte file) |
| LIBPARSE-9 | low | image/meta: Summary.Rating is -9223372036854775808 for xmp:Rating="NaN" |
| LIBPARSE-12 | low | doc/docx: Markdown inline-code fence grows one backtick at a time (quadratic in a run of backticks) |

### LIBPARSE-1 (high) image/svg: Rasterize panics (gfx: surface too large) on a pattern tile whose size overflows the tw*th check

- Repo: radlib-go. Labels: bug.
- Where: image/svg/render.go:548
- What is wrong: renderTile computes `tw`, `th` as ints from the pattern rectangle and guards with `tw*th > 1<<26`. With tw = th = 2^32 the product wraps to 0 on 64-bit, the guard passes and `gfx.NewSurface` panics. (On 386, 65536 x 65536 wraps the same way.)
- Trigger: `<pattern patternUnits="userSpaceOnUse" width="4294967296" height="4294967296">` used as a fill.
- Impact: `(*Document).Rasterize` (and Draw paths that render pattern tiles) panic on a 250-byte SVG.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparsePatternTileOverflow' ./image/svg`

```
panic: gfx: surface too large
  gfx.NewSurface <- svg.(*renderer).alloc <- svg.(*renderer).renderTile <- svg.(*renderer).draw <- fillPath <- renderPath <- renderNode <- Rasterize
```

- Suggested fix: Check each side first (`tw > 1<<13 || th > 1<<13`, or compare in int64/float64) before multiplying.

### LIBPARSE-4 (high) font/sfnt: Parse of a GPOS table is cubic: aliased lookup, subtable and pair-set offsets (8 KB font = 1.5 s)

- Repo: radlib-go. Labels: bug, security.
- Where: font/sfnt/kern.go:33-69 (parseGPOSKern) and :137-152 (pairPosValid)
- What is wrong: parseGPOSKern runs pairPosValid for every subtable of every wanted lookup, and pairPosValid walks every pair-set offset. Lookup offsets, subtable offsets and pair-set offsets are 16-bit offsets that may all name the same bytes, so n lookups x n subtables x n pair sets cost n^3 from a table of 8n bytes. `subs` also grows to n^2 slices.
- Trigger: GPOS with a `kern` feature listing n lookups, n lookup offsets naming one PairPos lookup with n subtable offsets naming one format 1 subtable with n pair sets.
- Impact: `sfnt.Parse` (and everything that parses fonts: sysfont, shape, pdf font embedding, svg text) hangs: n=1000 (8,249 bytes) 1.58 s; n=4000 (32 KB) about 100 s; n=65535 (524 KB) about 2.8e14 steps.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseGPOSKernCubic' ./font/sfnt`

```
  n=250 font=2249 bytes: Parse 31.860417ms err=<nil>
  n=500 font=4249 bytes: Parse 257.972684ms err=<nil>
  n=1000 font=8249 bytes: Parse 1.582744932s err=<nil>
```

- Suggested fix: Validate each distinct subtable offset once (a set keyed by the subtable's position in the table), and bound the total work by a multiple of the table length, as #275 did for Private DICTs.

### LIBPARSE-7 (high) image/meta: JPEG reader allocates the declared extended-XMP length (up to 64 MiB) for every new GUID (1.2 KB file = 1 GiB)

- Repo: radlib-go. Labels: bug, security.
- Where: image/meta/meta.go:223-229
- What is wrong: For each APP1 extended-XMP segment with a GUID not seen before, readJPEG does `make([]byte, full)` with `full` read from the segment (capped at 64 MiB) and keeps it in `ext` until it returns. A segment needs 79 bytes; nothing bounds the number of GUIDs or the total, and the main packet that names the one GUID that matters is only looked at afterwards.
- Trigger: A JPEG with 16 APP1 segments `http://ns.adobe.com/xmp/extension/\0` + 32-byte GUID + full length 0x04000000 + offset 0.
- Impact: `meta.Read` / `ReadBytes` allocate 64 MiB per 79 bytes of file: 1,268 bytes gave 1,024 MiB; 100 KB asks for 80 GiB. Same class as #306 and #266.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseJPEGExtXMPAlloc' ./image/meta`

```
  file=1268 bytes err=<nil> allocated=1024 MiB
```

- Suggested fix: Collect the chunks (slices of the segments) per GUID and assemble only the GUID that the main packet's xmpNote:HasExtendedXMP names; bound the total by the bytes actually present.

### LIBPARSE-10 (high) doc/docx: Read panics on a run that holds mc:AlternateContent and has no w:rPr

- Repo: radlib-go. Labels: bug.
- Where: doc/docx/read.go:760 and :762 (xmltree.go:118 is where it faults)
- What is wrong: The AlternateContent case builds a synthetic run with `kids: append([]*elem{e.child("rPr")}, fb.kids...)`. When the run has no `w:rPr`, `e.child` returns nil, so the first kid is a nil `*elem`. The recursive `rd.run` then calls `e.child("rPr")`, which ranges over the kids and reads `k.name` on the nil kid.
- Trigger: Any `<w:r>` with `<mc:AlternateContent>` and no `<w:rPr>`. Word writes AlternateContent for text boxes, shapes and some symbols; such runs often carry an rPr (`w:noProof`) but not always, and other producers omit it.
- Impact: `docx.Read` / `ReadFile` panic (nil pointer dereference) on a valid document. Same class as #286 and #278.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseAlternateContentNoRPr' ./doc/docx`

```
panic: runtime error: invalid memory address or nil pointer dereference
  docx.(*elem).child(...)
  docx.(*reader).run -> docx.(*reader).run -> docx.(*reader).inline -> docx.(*reader).paragraph -> docx.(*reader).blocks -> docx.Read
```

- Suggested fix: Build the kids without a nil entry: start from `fb.kids` and prepend the rPr only when it is not nil (both branches).

### LIBPARSE-13 (high) doc/rtf: Read panics in hyperlink(): index found in strings.ToUpper(instr) is used on instr

- Repo: radlib-go. Labels: bug.
- Where: doc/rtf/rtf.go:664
- What is wrong: `instr[strings.Index(strings.ToUpper(instr), "HYPERLINK")+9:]` assumes upper-casing keeps byte offsets. It does not: U+0250 (2 bytes) upper-cases to U+2C6F (3 bytes). The first-word test uses EqualFold, which accepts KELVIN SIGN for K, so the first word passes without containing ASCII `HYPERLINK`; Index then finds a later `hyperlink` at an offset that is past the end of `instr`.
- Trigger: `{\rtf1{\field{\*\fldinst HYPERLIN\u8490? \u592?\u592?\u592?\u592? hyperlink}{\fldrslt x}}}`
- Impact: `rtf.Read` / `ReadFile` panic (slice bounds out of range) on an 85-byte file.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseHyperlinkToUpperIndex' ./doc/rtf`

```
panic: runtime error: slice bounds out of range [34:30]
  rtf.hyperlink <- rtf.(*parser).closeDest <- rtf.(*parser).endGroup <- rtf.(*parser).run <- rtf.Read
```

- Suggested fix: Do not search the upper-cased copy: cut the first field from `instr` itself (`strings.TrimSpace`, then drop `len(f[0])` bytes), as doc/docx hyperlinkField does.

### LIBPARSE-14 (high) doc/docx, doc/rtf, doc/odf: isCodeFont lower-cases and searches the font name for every run (quadratic; 6 KB docx = 103 s)

- Repo: radlib-go. Labels: bug, security.
- Where: doc/docx/read.go:651 (isCodeFont at :634); doc/rtf/rtf.go:609 (:618); doc/odf/styles.go:197 and :200 (:210)
- What is wrong: `isCodeFont` does `strings.ToLower(name)` and ten `strings.Contains` on the font name. It is called once for every run (docx `run`, rtf `runFor`) or every style application (odf `apply`), with the name taken from a style, the document defaults or the font table, so one long name is paid for by every run: runs x name length.
- Trigger: docx: `w:docDefaults/w:rPrDefault/w:rPr/w:rFonts w:ascii="AAAA..."` (800 KB) and 80,000 runs `<w:r><w:t>a</w:t></w:r>`; the XML deflates to 6 KB. rtf: `{\fonttbl{\f0 AAAA...;}}` and `a\b ` repeated. odf: the same through `style:font-name` / `fo:font-family` (read, not run).
- Impact: CPU denial of service in `docx.Read`, `rtf.Read`, `odf.ReadText` from a few KB: 6,352-byte docx took 1 min 43 s; a 400 KB rtf took 23 s; both grow with the square of the size.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseFontNameQuadratic' ./doc/docx`

```
docx:
  runs=5000 docx=1804 bytes: Read 482.483051ms
  runs=10000 docx=2112 bytes: Read 1.885320202s
  runs=20000 docx=2717 bytes: Read 6.795107602s
  (larger sizes: runs=40000 docx=3929 bytes: Read 26.098666519s; runs=80000 docx=6352 bytes: Read 1m43.322411902s)
rtf (doc/rtf TestP4LibparseFontNameQuadratic):
  n=20000 rtf=100028 bytes: Read 1.42633039s
  n=40000 rtf=200028 bytes: Read 5.717285365s
  n=80000 rtf=400028 bytes: Read 22.927061546s
```

- Suggested fix: Decide once per font: cache the answer by name (a `map[string]bool` on the reader, or a field on the rtf `font` / the resolved style), and cap the length of name that is examined (say 256 bytes).

### LIBPARSE-17 (high) doc/pdf: loadPages pushes a whole /Kids array for every node before checking for repeats (172 KB PDF = 2.8 GB allocated)

- Repo: radlib-go. Labels: bug, security.
- Where: doc/pdf/page.go:246 (loop from :216)
- What is wrong: The page tree walk marks a node seen when it is popped, but pushes every entry of its /Kids array first. Nodes that share one /Kids array (an indirect array, read from the object cache) each push all of it again, and the copies of already-seen nodes sit on the stack until they are popped. The depth limit (256) stops the growth at about 256 x len(Kids) items of 80 bytes.
- Trigger: 300 `<</Type/Pages/Kids 2 0 R>>` objects and object 2 = an array of m references to them. Any m; in an object stream the array deflates about 1000:1.
- Impact: `NumPages`, `Page`, `Pages`, `Text` allocate about 256 x m x 80 bytes live (more with slice growth): 172 KB file (m=20,000) allocated 2,787 MiB; 1.7 MB gives ten times that; a compressed file of a few KB can do the same. MaxStreamSize and MaxDecodeTotal do not apply.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparsePageTreeKidsStack' ./doc/pdf`

```
  pdf=172327 bytes: NumPages=0, allocated 2787 MiB   (m=20000)
  pdf=57526 bytes: NumPages=0, allocated 605 MiB     (m=5000, the committed test)
```

- Suggested fix: Skip a kid that is a Ref already in `seen` before pushing it, and bound the stack (for example by maxPages plus the nodes seen).

### LIBPARSE-19 (high) doc/pdf: text of a page is unbounded: one code can map to any amount of text (31 KB PDF = 25 MB of text, quadratic)

- Repo: radlib-go. Labels: bug, security.
- Where: doc/pdf/cmap.go:273 (bfchar destination of any length), doc/pdf/glyphs.go:72 (`uniXXXXXXXX...` of any length), used at doc/pdf/interp.go:714; output built in doc/pdf/textlayout.go (Page.Text :179, Reader.Text :207)
- What is wrong: A ToUnicode `bfchar` (or bfrange array) destination and a `/Differences` glyph name `uni0041 0041 ...` may each decode to a string of any length, and every use of the code adds that string to the page text. Nothing bounds the text of a page: MaxDecodeTotal counts decoded stream bytes only. The `uni` form also re-parses the name for every glyph (CPU n x k as well).
- Trigger: Font with `/ToUnicode` holding `<02> <00410041...>` (k units), or `/Encoding<</Differences[2/uni00410041...]>>`, a /Widths entry so glyphs do not overlap, and a content stream `<0202...> Tj` (n codes). Both streams deflate about 1000:1.
- Impact: `Page.Text`, `Reader.Text`, `Page.Chars` return n x k bytes: 60 KB uncompressed PDF returned 100 MB and allocated 1.45 GB; ten times the file gives a hundred times the text. Memory exhaustion from a small file through the main text API.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseTextOutputAmplification' ./doc/pdf`

```
  tounicode: pdf=30726 bytes: Text 25000001 bytes in 480.247004ms (err <nil>), allocated 341 MiB
  differences: pdf=50742 bytes: Text 25000001 bytes in 1.308096794s (err <nil>), allocated 708 MiB
(k=n=10000: pdf=60726 bytes, len 100000001, alloc 1453 MiB)
```

- Suggested fix: Cap the text of one code (Acrobat and poppler effectively allow a few UTF-16 units; 32 or 64 is generous), in parseCMap and in glyphComponent, and charge page text to a budget (MaxStreamSize is a natural bound for the text of one page).

### LIBPARSE-2 (medium) image/svg: gradient stops are resolved and copied again for every shape that uses the gradient (100 KB SVG = 3.2 s and 1.6 GB allocated)

- Repo: radlib-go. Labels: bug, security.
- Where: image/svg/paint.go:427 (gradient)
- What is wrong: `conv.gradient` is called for every element whose fill or stroke references a gradient and rebuilds the gradient each time: it walks the href chain, resolves the style of every `<stop>` and copies the stops. Nothing caches the result per gradient element, so n shapes x n stops.
- Trigger: One `<linearGradient>` with n `<stop/>` and n `<rect fill="url(#g)"/>`.
- Impact: `svg.Parse` time and memory grow with the square: n=2000 (100 KB; a few hundred bytes as .svgz) 3.2 s and 1,607 MiB allocated (the stop copies are retained in the tree); n=4000 took 13 s and 610 MB live.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseGradientStopsQuadratic' ./image/svg`

```
  n=500 svg=25109 bytes: Parse 232.38889ms, allocated 98 MiB
  n=1000 svg=50109 bytes: Parse 837.733075ms, allocated 398 MiB
  n=2000 svg=100109 bytes: Parse 3.225245318s, allocated 1607 MiB
```

- Suggested fix: Cache the resolved stops per gradient element (a `map[*Element][]Stop` on conv) and share the slice between paints.

### LIBPARSE-3 (medium) image/svg: no budget for <image> content: each is decoded (64 megapixels allowed) and kept (85 KB SVG holds 488 MiB)

- Repo: radlib-go. Labels: bug, security.
- Where: image/svg/image.go:146-154 (c.images keeps every decoded image and nested document)
- What is wrong: Each distinct `<image>` href is decoded and stored in `c.images` and in the tree. The per-image pixel limit is 64 megapixels, but nothing bounds the sum, and a 1-bit 8000x8000 PNG is 8 KB. Nested SVG documents (also gzip) are parsed and kept the same way, so a .svgz whose image is another .svgz multiplies.
- Trigger: Eight `<image href="data:image/png;n=I;base64,...">` of one 7,873-byte 8000x8000 paletted PNG (the `n=` parameter makes the URLs distinct).
- Impact: `svg.Parse` of an 85 KB document holds 488 MiB afterwards; 20 images (211 KB, 670 bytes as svgz) held 1.2 GiB. Linear in the file, with a factor of about 6000 (far more through gzip).
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseImageBudget' ./image/svg`

```
  svg=84573 bytes (png 7873 bytes each): 488 MiB held after Parse
```

- Suggested fix: Give the document a total decoded-pixel budget (for example 64 megapixels or an Options field) shared by nested documents, and refuse images past it.

### LIBPARSE-5 (medium) font/sfnt: Parse of a CID-keyed CFF parses every Font DICT in full; FDArray entries may alias (96 KB font = 4.5 s, quadratic)

- Repo: radlib-go. Labels: bug, security.
- Where: font/sfnt/cff.go:317-327 (parseDict at :318); INDEX entries only checked `a >= 1, b >= a` at :94-98
- What is wrong: #275 made each distinct Private DICT parse once, but the Font DICTs themselves come from an INDEX whose offsets need not increase: offsets alternating 1, size+1, 1, ... make every other entry span the whole payload. parseDict then reads count/2 x payload bytes, with a map write for each operator.
- Trigger: FDArray INDEX with 16,001 entries over a 32 KB payload of `139 0` pairs.
- Impact: `sfnt.Parse` CPU: 96 KB 4.5 s, 192 KB 18 s; with the 65,535-entry maximum and a 4 MB payload about ten minutes. The same loop is in Subset and CFF2 (read, not run).
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseCFFFDArrayAlias' ./font/sfnt`

```
  fds=4001 font=24239 bytes: Parse 308.076195ms err=sfnt: unsupported font format: FDSelect format 1
  fds=8001 font=48239 bytes: Parse 1.127253182s err=...
  fds=16001 font=96239 bytes: Parse 4.469456822s err=...
  (fds=32001 font=192239 bytes: Parse 18.001482523s)
```

- Suggested fix: Require INDEX offsets to be non-decreasing in readIndex (the spec does; FreeType rejects otherwise), which makes entries disjoint; or charge Font DICT bytes to the same budget as Private DICTs.

### LIBPARSE-8 (medium) image/meta: readHEIF copies the whole item for every Exif item it then rejects (496 KB file = 2.8 s, quadratic)

- Repo: radlib-go. Labels: bug, security.
- Where: image/meta/heif.go:131-140 (itemData at :104-130)
- What is wrong: The loop over items calls `itemData(id)` for every item of type Exif while `m.EXIF == nil`. An item whose first four bytes (the TIFF header offset) point past its end is rejected, but only after itemData has copied it; a single zero-length extent means "to the end of the file". n such items cost n x file size.
- Trigger: n `infe` Exif entries and n `iloc` entries (31 bytes for both), each one extent at an offset whose four bytes are FF FF FF FF.
- Impact: `meta.Read`/`ReadBytes`: 496 KB 2.8 s, 992 KB 9.2 s (and as many bytes of garbage). With version-2 iloc (32-bit item count) the file can be any size.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseHEIFExifQuadratic' ./image/meta`

```
  items=4000 file=124066 bytes: ReadBytes 245.265258ms err=<nil> exif=false
  items=8000 file=248066 bytes: ReadBytes 780.982321ms err=<nil> exif=false
  items=16000 file=496066 bytes: ReadBytes 2.761612007s err=<nil> exif=false
```

- Suggested fix: Read the four-byte offset from the item's first extent before copying, or stop after the first Exif (and first XMP) item whether or not it was usable; bound the bytes copied by a multiple of the file size.

### LIBPARSE-11 (medium) doc/docx: Markdown pads every table row to the widest row: rows x columns output (1.2 KB docx = 366 MB of Markdown)

- Repo: radlib-go. Labels: bug, security.
- Where: doc/docx/markdown.go:285-325 (padding at :319, header rule at :324)
- What is wrong: `table` computes `cols` as the largest sum of spans in any row and pads every row to it, building each row by string concatenation. One wide row (gridSpan is capped at 64 per cell, but cells per row are not capped) and many one-cell rows give rows x cols cells of output. Tables from `rtf.Read` (span up to 1000) and `odf.ReadText` (span up to 1000 per cell) reach the same code.
- Trigger: A table with one row of 1000 cells with `w:gridSpan w:val="64"` and 2000 rows of one empty cell: 94 KB of XML, 1,209 bytes zipped.
- Impact: `(*Document).Markdown` returned 366 MiB and allocated 13.6 GiB for a 1,209-byte file; both grow with the product. The reader's own limits do not bound it.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseMarkdownTableBlowup' ./doc/docx`

```
  docx=1075 bytes (xml 47028): Markdown=91 MiB, allocated 3199 MiB      (the committed test: k=500, rows=1000)
  docx=1209 bytes (xml 94028): Markdown=366 MiB, allocated 13601 MiB    (k=1000, rows=2000)
```

- Suggested fix: Bound padded cells for a document as doc/markdown does (MaxPaddedCells): past the bound write short rows unpadded, or cap `cols`; write cells straight into the builder.

### LIBPARSE-15 (medium) doc/odf: ReadSpreadsheet's MaxCells budget can be wrapped to MaxInt by number-rows-repeated / number-columns-repeated

- Repo: radlib-go. Labels: bug, security.
- Where: doc/odf/ods.go:233 (`*empty = min(*empty+rep, 1<<21)`), :239-240, and :274 (`pending += rep`)
- What is wrong: `rep` comes straight from `strconv.Atoi`. `*empty+rep` overflows to a negative number, `min` keeps it, and the next non-empty row does `*budget -= *empty`, which adds about 2^63 to the budget. `pending += rep` in readRow wraps the same way (the clamp `if pending > 1<<20` does not catch a negative). On 32-bit the same happens with 2147483647.
- Trigger: Empty rows repeated 2097152, one row of two cells, empty rows repeated 2097152, an empty row repeated 9223372036854775807, one row with a cell.
- Impact: After the wrap the documented limit ("past this ... reading fails with ErrTooLarge") is off for the rest of the file: a few more bytes can ask for any number of cells (`number-columns-repeated` on a non-empty cell), so memory is bounded only by the machine.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseODSBudgetWrap' ./doc/odf`

```
  err=<nil> budget after=9223372036854775803 (MaxCells=4194304)
```

- Suggested fix: Clamp `rep` before adding (`rep = min(rep, 1<<21)` for rows, `min(rep, 1<<20)` for cells).

### LIBPARSE-16 (medium) doc/markdown: with Options.Smart, closing quotes make processEmphasis quadratic (200 KB = 25 s)

- Repo: radlib-go. Labels: bug, security.
- Where: doc/markdown/inlines.go:661-672 (opener search) and :727-739 (quote cases keep opener and closer on the stack)
- What is wrong: When a quote closer finds its opener, neither delimiter is removed and no `openersBottom` is set (that happens only when no opener is found). In `"a"a"a"...` every quote after the first can only close, and each one walks back over all earlier closers to the first quote. The package documentation promises linear parsing "in every pathological case tested".
- Trigger: `"` followed by `a"` repeated n times, with `Options{Smart: true}`.
- Impact: `ToHTML`/`Parse` CPU: 80 KB 3.4 s, 200 KB 24.7 s. Smart is off by default, so only callers that turn it on for untrusted text are exposed.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseSmartQuotesQuadratic' ./doc/markdown`

```
  n=10000 src=20001 bytes: 179.442528ms
  n=20000 src=40001 bytes: 632.452492ms
  n=40000 src=80001 bytes: 3.398011216s
  (n=100000 src=200001 bytes: 24.656092318s)
```

- Suggested fix: After a quote closer is processed, remove it from the delimiter stack when it cannot open (and remove a matched opener), or set `openersBottom` for quotes after a successful match as well.

### LIBPARSE-18 (medium) doc/pdf: embedded CMap codespace ranges are uncapped and scanned five times for every code (221 KB PDF = 3.2 s, quadratic)

- Repo: radlib-go. Labels: bug, security.
- Where: doc/pdf/cmap.go:260 (append with no cap), :72-104 (`next`)
- What is wrong: parseCMap caps bfranges at maxCMapRanges (2048) because they are scanned for each code, but appends every `codespacerange` pair to `c.space`. `cmap.next` walks `m.space` four times (n = 1..4) and once more for the fallback for every code of every shown string.
- Trigger: Type0 font whose /Encoding is a CMap stream with n ranges `<01><01>` and a string of n bytes 0x02 (no range matches).
- Impact: CPU denial of service in `Page.Text`/`Chars`/rendering: n=20,000 (221 KB uncompressed, both streams deflate about 1000:1) 3.2 s; n=40,000 13.9 s; 1,000,000 ranges and codes fit in a file of a few KB compressed and take hours.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseCMapCodespaceQuadratic' ./doc/pdf`

```
  n=5000 pdf=55831 bytes: Text 201.095996ms (len 0, err <nil>)
  n=10000 pdf=110832 bytes: Text 751.343142ms (len 0, err <nil>)
  n=20000 pdf=220833 bytes: Text 3.224447747s (len 0, err <nil>)
```

- Suggested fix: Cap codespace ranges (real CMaps have at most a few dozen; 256 is ample) and drop duplicates.

### LIBPARSE-20 (medium) doc/pdf: a direct font dictionary is loaded again on every Tf (2.4 KB PDF = 3 s; 15 ms for each 9 bytes of content)

- Repo: radlib-go. Labels: bug, security.
- Where: doc/pdf/interp.go:650-662 (the `loadFont` at :659)
- What is wrong: interp.font says "direct font dictionaries: cache per name and resources" and sets `key = n`, but then returns `in.r.loadFont(d, in.ps)` for a Dict without storing it, so the cache is never used for direct dictionaries. Each `Tf` pays the whole font load: the /W loop up to maxWidthWork (524,288 map writes), a ToUnicode decode and parse, an embedded font program.
- Trigger: A page whose /Font resource is a direct Type0 dictionary with `/W[0 65535 500 ...]` (8 ranges) and a content stream of `/F1 1 Tf` repeated.
- Impact: CPU denial of service in `Page.Text`/`Chars`/rendering: 200 Tf = 3.0 s; a 1 MB content stream (about 1 KB deflated) is 110,000 Tf = about 28 minutes; the per-page operator limit (50,000,000) is far away. Decode budgets do not apply (no stream is decoded).
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseDirectFontReloaded' ./doc/pdf`

```
  Tf x 50, pdf=1099 bytes: Text 624.725731ms (err <nil>)
  Tf x 100, pdf=1550 bytes: Text 1.378584995s (err <nil>)
  Tf x 200, pdf=2451 bytes: Text 3.044244635s (err <nil>)
```

- Suggested fix: Cache direct font dictionaries as the comment says: key `in.fonts` on the resource dictionary's identity plus the font name (a small struct key), and store the loaded font before returning it.

### LIBPARSE-6 (low) font/woff: WOFF2 metadata block allocates its declared size (up to MaxSize, 256 MiB) before decompressing (53-byte file)

- Repo: radlib-go. Labels: bug, security.
- Where: font/woff/woff.go:527-530 (brotliExact at :585)
- What is wrong: decode2 checks `metaOrig <= maxSize` and then `brotliExact` does `make([]byte, size)`. WOFF 1.0 has `inflatable()` for this (#277) and the WOFF2 font data has the /100 ratio check, but WOFF2 metadata has neither, and it is decoded before the font data is looked at. The Options documentation mentions this allocation only for a negative MaxSize.
- Trigger: A 53-byte wOF2 header with one table, metaOffset 52, metaLength 1, metaOrigLength 256 MiB.
- Impact: `woff.Decode` with default options allocates 256 MiB (zeroed, not touched) for a 53-byte file, then fails with ErrCorrupt.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseWOFF2MetadataAlloc' ./font/woff`

```
  len=53 err=woff: corrupt file allocated=256 MiB
```

- Suggested fix: Apply a ratio check to metadata (Brotli cannot expand one byte to more than a few thousand at realistic settings; reuse the /100-style check used for the font data, or decode with a growing buffer limited to metaOrig).

### LIBPARSE-9 (low) image/meta: Summary.Rating is -9223372036854775808 for xmp:Rating="NaN"

- Repo: radlib-go. Labels: bug.
- Where: image/meta/summary.go:109-110 and :212-220
- What is wrong: `strconv.ParseFloat` accepts "NaN"; `clampRating` compares it (both comparisons false) and returns `int(math.Round(NaN))`, which is implementation-defined: MinInt64 on amd64, 0 on arm64. The field is documented as 1 to 5, -1 or 0.
- Trigger: XMP `xmp:Rating="NaN"`.
- Impact: A value outside the documented range, different per architecture.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseRatingNaN' ./image/meta`

```
  clampRating(NaN) = -9223372036854775808
```

- Suggested fix: Treat a NaN rating as absent (`if r != r { return 0 }`).

### LIBPARSE-12 (low) doc/docx: Markdown inline-code fence grows one backtick at a time (quadratic in a run of backticks)

- Repo: radlib-go. Labels: bug, security.
- Where: doc/docx/markdown.go:251-254
- What is wrong: `for strings.Contains(core, fence) { fence += "`" }` searches and reallocates once for each length up to the longest backtick run.
- Trigger: A code-font run whose text is n backticks.
- Impact: `(*Document).Markdown`: 100 KB of backticks 1.9 s, 200 KB 7.9 s.
- Evidence: `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -v -run 'TestP4LibparseMarkdownFenceQuadratic' ./doc/docx`

```
  n=50000: 510.928958ms
  n=100000: 1.893317797s
  n=200000: 7.939913614s
```

- Suggested fix: Find the longest run of backticks in one pass and use that length plus one.

## Suspected (not confirmed, not in the JSON)

- image/meta `rewriteJPEG` and `jpegSegments` walk markers differently (RSTn, TEM, a second SOI), so `Strip` may leave an EXIF segment that `Read` still finds. Low. Settle with a JPEG that has a stray RST marker before APP1.
- image/icc: each of about 25 LUT tags may copy its CLUT (up to twice the profile size each); memory about 50x a hostile profile. Low.
- doc/docx `parseTree` allows 4 million nodes (about 450 MB from a 16 KB zip) and doc/odf 8 million; per-part image cap 512 MB with no total. These look like documented per-part limits rather than bugs; worth one line in DECISIONS.md if deliberate.
- doc/xlsx `FormatNumber`: a 1,024-byte format code costs up to 3 ms a cell (comma and `#` scans are quadratic in the code). Formatting is lazy (`Cell.Text`) and the code length is capped, so not filed.
- doc/pdf: MaxDecodeTotal defaults to 16 GiB, so any re-decoding loop that is charged to it still allows minutes of CPU. Not a bug by itself; LIBPARSE-20 is the case that is not charged at all.
- image/svg `expandEntities` refuses any document over 16 MB that has a DOCTYPE entity (Illustrator files). Documented limit.
- doc/odf `isCodeFont` (LIBPARSE-14) and the 1000-column spans feeding docx Markdown (LIBPARSE-11) were confirmed by reading only; the repro tests cover docx and rtf.

## Coverage

Read line by line (non-test sources):

- image/exif, image/iptc, image/jpegmeta, image/xmp, image/xcursor: clean.
- image/meta (meta.go, heif.go, summary.go, rewrite.go): LIBPARSE-7, -8, -9.
- image/icc (profile, curve, lut, mpe, pipeline, interp, link, transform, fast, image): clean.
- image/svg (dom, tree, style, convert, pathdata, transform, image, effects, paint, render): LIBPARSE-1, -2, -3. Deep nesting (20,000 levels) and descendant selectors on deep trees were timed and are fine.
- font/sfnt (all files, subset included) and font/woff (woff.go, glyf.go): LIBPARSE-4, -5, -6.
- doc/docx: read.go, markdown.go, xmltree.go parts used by them: LIBPARSE-10, -11, -12, -14.
- doc/xlsx: read.go, ref.go, styles.go, numfmt.go: no findings.
- doc/rtf: all (rtf.go, words.go): LIBPARSE-13, -14.
- doc/odf: all reader files (pkg, tree, styles, text, ods): LIBPARSE-15.
- doc/epub: read.go, text.go, toc.go: clean.
- doc/pdf: reader.go, lexer.go, filter.go, repair.go, page.go, cmap.go, font.go, content.go, and interp.go in part (state, run loop, text showing, fonts, forms, Type 3, ExtGState): LIBPARSE-17, -18, -19, -20.

Tested but not read line by line:

- doc/markdown: 70 pathological inputs (cmark's list and more) timed at two sizes with every extension on; only the Smart-quote case (LIBPARSE-16) is not linear. The sources (blocks, inlines, table, autolink, html) were read only around that finding.
- image/sixel: the decode loop was read (paint budget and growth look right); the rest was not.

## Not done or not verified

- **Not read:** doc/pdf security.go (encryption), textlayout.go, annot.go, object.go, bidi.go, the rest of interp.go (colour, shading, images, paths) and all writer files; doc/docx model.go, text.go, write.go; doc/xlsx write side; doc/epub write.go; doc/internal/opc; image/webp, image/avif, image/apng, image/gifanim, image/anim, image/colorspace, image/qr, image/docscan, image/vectorize, image/gfx. Pass 3 covered webp, avif, apng and gif differentially and by fuzzing; the others remain fuzz-only. A later pass should start with pdf security.go and textlayout.go, doc/internal/opc and image/colorspace.
- No new fuzzing was run (pass 3 did), no -race (no goroutines in these parsers), no 386, darwin or windows run. LIBPARSE-1 and -15 have 32-bit variants traced by reading only.
- Extrapolations marked "about" (for example 524 KB font = 2.8e14 steps) are computed from the measured growth, not run.
- Dependencies, licences, secrets in history and release checks were outside this task and were not looked at.

## Risks and open questions

- The quadratic and amplification findings share one cause: limits are per item (a stream, a part, a cell, an image) and nothing bounds work or output per document. Fixing the listed sites is necessary but the pattern probably exists in the files not read; a per-document work budget in pdf, svg and docx would close the class.
- Severity is my call: panics on input and "a few KB gives gigabytes or minutes" are high; quadratic costs that need hundreds of KB, an opt-in option, or a second API call are medium.

## Next

engineer-lead: assign fixes (LIBPARSE-10, -13 and -1 are one-line fixes; -14, -17, -19, -4 and -7 need small design choices). A reviewer other than the fixer re-runs the repro tests after each fix.
