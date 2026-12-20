# 2.0 confirming hunt, pass 6: P6PARSE (parsers of untrusted input that passes 3-5 left unread or probe-only)

- **Status:** Done.
- **Role and task:** engineer-reviewer with the engineer-security-auditor checklist for input handling, on Fable 5.2 (claude-fable-5-2). Read line by line the parsers listed in the task in radlib-go v2 at cf20455d; try sibling triggers for the pass-4 and pass-5 fixes.
- **Verdict:** Changes required. Overall risk: **High**. 6 confirmed findings: 2 high, 4 medium. One is a panic on 6 bytes of well-formed input (encoding/cbor); the others are unbounded CPU or memory on untrusted input. The bar for 2.0 (a pass with no confirmed high or medium) is not met.
- **Evidence:** read-only detached worktree of cf20455d (removed after the run). Each finding has a test that fails now: `repro-tests/radlib-go/<pkg>/zz_p6_p6parse_test.go` (encoding/cbor, encoding/yaml, encoding/plist, encoding/sqlite, doc/markdown, image/vectorize). Env as in BRIEF.md (go1.26.12, linux/amd64, 4 cores shared with another reviewer, so times vary by up to 2x between runs). JSON: `findings/FABLE-6-P6PARSE.json`.

## Findings

| ID | Severity | Title |
|---|---|---|
| P6PARSE-1 | high | encoding/cbor: Unmarshal panics (index out of range) on 6 well-formed bytes: a type error for time.Time, Simple, Undefined, RawTag or a non-empty interface leaves the offset on the item and decoding carries on |
| P6PARSE-2 | high | encoding/yaml: a chain of merge keys is cubic and the alias budget does not see it (16 KB = 3 s and 2.9 GiB allocated; 31 KB = 12 s and 13 GiB) |
| P6PARSE-3 | medium | encoding/plist: a binary plist array allocates room for every reference it claims before decoding one; overlapping nested arrays make a 268 KB file allocate 1 GiB |
| P6PARSE-4 | medium | encoding/sqlite: Open is quadratic in a table's column count: each part of a table PRIMARY KEY is looked up by walking all columns (168 KB database = 6.2 s) |
| P6PARSE-5 | medium | doc/markdown: every link or image walks all open brackets to deactivate them, so unmatched "[" followed by links is quadratic (224 KB = 2.7 s, default options) |
| P6PARSE-6 | medium | image/vectorize: thinning looks at every remaining ink pixel on every pass, so a filled area costs pixels^1.5 (a 2000x2000 black image = 12.6 s; the default size limit allows about 40 minutes) |

### P6PARSE-1 (high) encoding/cbor: Unmarshal panics (index out of range) on 6 well-formed bytes: a type error for time.Time, Simple, Undefined, RawTag or a non-empty interface leaves the offset on the item and decoding carries on

- **Repo, labels:** radlib-go; bug, security
- **File:** encoding/cbor/decode.go:766 (decodeTime, tag other than 0 or 1), :363 (Simple), :370 (Undefined), :333 (RawTag), :315 (non-empty interface); the callers that carry on: structMap :666-760, array :576-610, mapInto, structArray; the panic is in more() :561-565
- **What is wrong:** Every other type mismatch goes through mismatch() (decode.go:385-388), which first moves d.off past the item. These five return an UnmarshalTypeError with d.off still on the item (or just after a tag head). structMap, array, mapInto and structArray treat UnmarshalTypeError as "remember it and carry on", so the next key or element is read from the item that failed. Decoding is then out of step with the input. In an indefinite-length container it reaches the break byte 0xff as if it were an item, itemEnd() (decode.go:253-259) answers len(data) for it, and more() indexes d.data[len(data)].
- **Trigger:** `bf 61 54 c2 40 ff`, that is `{_ "T": 2(h''), break}`, into `struct{ T time.Time }`. Also `bf 61 73 01 ff` into `struct{ S cbor.Simple }`. Without a panic: `{"t": [2(h'')], "n": 7}` into `struct{ T []time.Time; N int }` leaves N at 0.
- **Impact:** Any service that decodes CBOR from outside into a struct with a time.Time field (the common case) crashes on a 6-byte message unless it recovers panics; Decoder.Decode has the same path. Where it does not panic, later fields silently get values from the wrong place, and the returned error names only the first mismatch.
- **Evidence:** `go test -count=1 -run 'TestFableP6' -v ./encoding/cbor`

```
zz_p6_p6parse_test.go:25: Unmarshal panicked on well-formed input: runtime error: index out of range [6] with length 6
--- FAIL: TestFableP6TypeErrorLeavesOffsetPanics (0.00s)
zz_p6_p6parse_test.go:41: Unmarshal panicked on well-formed input: runtime error: index out of range [5] with length 5
--- FAIL: TestFableP6TypeErrorLeavesOffsetSimple (0.00s)
zz_p6_p6parse_test.go:61: N = 0, want 7 (err = cbor: cannot unmarshal tag 2 into Go value of type time.Time (field t)): decoding went on from the wrong offset
--- FAIL: TestFableP6TypeErrorLeavesOffsetWrongValues (0.00s)
```

- **Suggested fix:** Make every UnmarshalTypeError path leave d.off at the end of the item: remember the item start on entry to value() and, on any UnmarshalTypeError, set d.off = itemEndAt(start) (one place, in value(), covers all five sites and any later one). Add a test that decodes each "no advance" type inside an indefinite map and a definite array followed by another field.

### P6PARSE-2 (high) encoding/yaml: a chain of merge keys is cubic and the alias budget does not see it (16 KB = 3 s and 2.9 GiB allocated; 31 KB = 12 s and 13 GiB)

- **Repo, labels:** radlib-go; bug, security
- **File:** encoding/yaml/decode.go:580-644 (pairs), :606-611 (the charge), :620 (the recursive call), :212-228 (countNodes does not follow aliases)
- **What is wrong:** pairs() expands `<<: *x` by calling itself on the source mapping. Each level makes a new `seen` map and copies the pairs of every level below it into `merged`, then into `out`. For a chain a0, a1 = {<<: *a0, ...}, a2 = {<<: *a1, ...} the call for a(i) does about i*i/2 steps. The budget is charged with treeSize(s), the source's own node count, and that count stops at the alias inside it: about 5 nodes a level, so a(i) is charged about 3.5*i visits for i*i/2 steps. Over n mappings that is about n*n visits for n*n*n/6 steps, and the floor of 1.7 million visits (aliasFloor) is reached only near n = 825.
- **Trigger:** n lines `a<i>: &a<i> {<<: *a<i-1>, y<i>: 1}` after `a0: &a0 {x: 1}`, decoded into `any` (or any map or struct type).
- **Impact:** Measured: 7.8 KB (n=250) 0.5-0.7 s and 371 MiB allocated; 16 KB (n=500) 2.9-3.7 s and 2,952 MiB allocated, no error; 30.9 KB (n=950) 12.1 s and 13,368 MiB allocated before "document expands too much through aliases". In a larger document the budget is higher (25 visits per node, cap 5 million): a 700 KB document with the same chain ran 41.8 s and allocated 68 GiB before the error. The garbage is short-lived, so this is a CPU and GC-pressure denial of service on any service that reads YAML from outside. yaml.Unmarshal has no option to turn merge keys off.
- **Evidence:** `go test -count=1 -run 'TestFableP6' -v ./encoding/yaml`

```
zz_p6_p6parse_test.go:43: n=250: 7798 bytes of YAML, 660.023512ms, 371 MiB allocated, err = <nil>
zz_p6_p6parse_test.go:43: n=500: 16048 bytes of YAML, 3.672713444s, 2952 MiB allocated, err = <nil>
zz_p6_p6parse_test.go:46: 2x the input took 5.6x the time (660.023512ms, 3.672713444s): cubic
--- FAIL: TestFableP6MergeChainCubic (4.33s)
zz_p6_p6parse_test.go:63: 30898 bytes of YAML: 12.084390409s, 13368 MiB allocated, err = yaml: line 396, column 7: a825: document expands too much through aliases
zz_p6_p6parse_test.go:65: a 30898-byte document took 12.084390409s
--- FAIL: TestFableP6MergeChainCubicLarge (12.08s)
```

- **Suggested fix:** Expand each merge source once: cache the result of pairs() per source node for the decode (the result does not depend on the caller), so a chain costs the size of its output; and charge the budget with the number of pairs a merge really adds (len(sub)) instead of treeSize(s). The output itself is n*n/2 entries, which the budget then bounds as documented.

### P6PARSE-3 (medium) encoding/plist: a binary plist array allocates room for every reference it claims before decoding one; overlapping nested arrays make a 268 KB file allocate 1 GiB

- **Repo, labels:** radlib-go; bug, security
- **File:** encoding/plist/binary.go:443 (`out := make([]any, 0, n)`); compare :453, where the dictionary branch caps its first allocation at 1024
- **What is wrong:** An array object's count n is checked only against the bytes left in the file (n references of refSize bytes must fit). The decoder then allocates 16*n bytes and descends into the first element. Objects may overlap, so the first element can be another array whose reference list is nearly the same bytes, and so on down to maxDepth (512). Each level holds its allocation while the next one is made. The object budget (64 objects per input byte) and the byte budget do not count these allocations.
- **Trigger:** 500 array objects of 8 bytes each (`AF 12 <count:4> <ref to the next:2>`, refSize 2), 256 KiB of filler, a 500-entry offset table and the trailer. Unmarshal returns "malformed binary property list" when the chain ends, after the allocations.
- **Impact:** 268,184-byte file: 1,017 MiB allocated and held at once (Go heap grew to 1,022 MiB), in 0.08 s. It scales with the file: 1.7 MB gives 3.3 GiB (measured on GOARCH=386, where that is the whole address space). The slices are not written, so on Linux the resident set stays small (VmHWM 8.7 MB in the test) until the runtime reuses the spans; the heap figure still drives the GC pacer and GOMEMLIMIT, and on Windows the memory is committed. Medium for that reason, not high.
- **Evidence:** `go test -count=1 -run 'TestFableP6' -v ./encoding/plist`

```
zz_p6_p6parse_test.go:51: file 268184 bytes: 1017 MiB allocated, heap grew to 1022 MiB, err = plist: malformed binary property list
zz_p6_p6parse_test.go:55: VmPeak:	 2313292 kB
zz_p6_p6parse_test.go:55: VmHWM:	    8724 kB
zz_p6_p6parse_test.go:60: a 268184-byte plist made Unmarshal allocate 1017 MiB
--- FAIL: TestFableP6BinaryArrayPrealloc (0.08s)
```

- **Suggested fix:** Cap the first allocation as the dictionary branch does (`make([]any, 0, min(n, 1024))`) and let append grow it, or charge 16*n to the byte budget before allocating.

### P6PARSE-4 (medium) encoding/sqlite: Open is quadratic in a table's column count: each part of a table PRIMARY KEY is looked up by walking all columns (168 KB database = 6.2 s)

- **Repo, labels:** radlib-go; bug, security
- **File:** encoding/sqlite/sqlparse.go:286-299 (the loop `for ci := range td.cols` at :293, inside the loop over the key parts); reached from Open through loadSchema and buildTable (schema.go:113)
- **What is wrong:** parseCreateTable resolves each column named in a table-level `PRIMARY KEY (...)` with a linear scan of td.cols using strings.EqualFold. Neither the number of columns nor the number of key parts is limited (SQLite itself stops at 2,000 columns, SQLITE_MAX_COLUMN), and the SQL text comes from the sqlite_schema rows of the file. Open parses the SQL of every table.
- **Trigger:** A schema row whose SQL is `CREATE TABLE t(a,a,...,PRIMARY KEY(a,a,...))` with 40,000 columns and 40,000 key parts (160 KB of SQL). The test writes such a database with python3's sqlite3 (PRAGMA writable_schema).
- **Impact:** Open of a 167,936-byte database took 6.2 s; parseCreateTable alone: 40 KB of SQL 0.40 s, 160 KB 6.4 s (4x input, 16x time). A 1 MB schema row would take about 4 minutes. Open has no context, so a service that opens uploaded databases can be held for as long as the attacker likes per megabyte.
- **Evidence:** `go test -count=1 -run 'TestFableP6' -v ./encoding/sqlite`

```
zz_p6_p6parse_test.go:31: n=10000: 40028 bytes of SQL, 396.418446ms, err = <nil>
zz_p6_p6parse_test.go:31: n=40000: 160028 bytes of SQL, 6.41725347s, err = <nil>
zz_p6_p6parse_test.go:34: 4x the SQL took 16.2x the time (396.418446ms, 6.41725347s): quadratic
--- FAIL: TestFableP6CreateTablePrimaryKeyQuadratic (6.81s)
zz_p6_p6parse_test.go:70: database of 167936 bytes: Open took 6.19344135s, err = <nil>
zz_p6_p6parse_test.go:72: Open of a 167936-byte database took 6.19344135s
--- FAIL: TestFableP6OpenSchemaQuadratic (6.22s)
```

- **Suggested fix:** Look columns up through a map from the lower-cased name to the first index, built once per table (Table.setup already builds the same map), and refuse a CREATE TABLE with more columns than SQLite allows (2,000 by default, 32,767 at most).

### P6PARSE-5 (medium) doc/markdown: every link or image walks all open brackets to deactivate them, so unmatched "[" followed by links is quadratic (224 KB = 2.7 s, default options)

- **Repo, labels:** radlib-go; bug, security
- **File:** doc/markdown/inlines.go:1062-1068 (parseCloseBracket: `for o := p.brackets; o != nil; o = o.prev`)
- **What is wrong:** After a link matches, every earlier "[" opener must become inactive (no links inside links). The loop walks the whole bracket stack each time and does not stop at the first opener that is already inactive, although everything below an inactive opener was deactivated by an earlier link. Unmatched "[" stay on the stack, so n of them followed by n links cost n*n steps. cmark has the same loop with the early exit.
- **Trigger:** `[` repeated n times, then `[a](b)` repeated n times; or the same with a reference link `[a]` and a definition; or `![` openers followed by links. Nil options (GFM) or CommonMark.
- **Impact:** n=8,000 (56 KB) 0.14-0.18 s; n=32,000 (224 KB) 2.5-2.7 s (4x input, 15-18x time). Reference links: 128 KB 1.5 s. MaxNodes (2^19) stops n near 130,000, about 40 s for one 900 KB document. This is the same class and size as #415 and #416, and it is on the default path of ToHTML and Parse.
- **Evidence:** `go test -count=1 -run 'TestFableP6' -v ./doc/markdown`

```
zz_p6_p6parse_test.go:28: inline links, n=8000: 56000 bytes, 182.972718ms
zz_p6_p6parse_test.go:28: inline links, n=32000: 224000 bytes, 2.73013314s
zz_p6_p6parse_test.go:31: inline links: 4x the input took 14.9x the time (182.972718ms, 2.73013314s): quadratic
zz_p6_p6parse_test.go:28: reference links, n=8000: 32009 bytes, 77.533427ms
zz_p6_p6parse_test.go:28: reference links, n=32000: 128009 bytes, 1.458318625s
zz_p6_p6parse_test.go:31: reference links: 4x the input took 18.8x the time (77.533427ms, 1.458318625s): quadratic
--- FAIL: TestFableP6OpenBracketsThenLinksQuadratic (4.45s)
```

- **Suggested fix:** Stop the loop at the first non-image opener that is already inactive (`if !o.image { if !o.active { break }; o.active = false }`), as cmark does. The HTML does not change.

### P6PARSE-6 (medium) image/vectorize: thinning looks at every remaining ink pixel on every pass, so a filled area costs pixels^1.5 (a 2000x2000 black image = 12.6 s; the default size limit allows about 40 minutes)

- **Repo, labels:** radlib-go; bug
- **File:** image/vectorize/vectorize.go:603-677 (thin: `for changed := true; changed;` at :611 over `pts`)
- **What is wrong:** thin() peels one layer of boundary pixels per pass. Each pass visits every ink pixel still set, interior ones included (they fail the neighbour-count test and stay in pts). An ink area w pixels thick needs w/2 passes, so a filled w x h area costs about w*h*min(w,h)/4 pixel visits. Nothing bounds this below Options.MaxPixels (2^27 by default); MaxShapes is checked only after thinning; Trace takes no context. The package doc says the limits are there so that noise, halftones and photos do not "take minutes", and gives 1.5 s as the cost near the limits.
- **Trigger:** `Trace(image.NewGray(image.Rect(0, 0, n, n)), nil)` (all pixels 0 = ink). Any drawing with large filled regions, an inverted scan or a dark photo does the same in proportion to the thickness of its ink.
- **Impact:** 400x400 0.12 s; 500x500 0.24-0.30 s; 1000x1000 1.65 s; 1600x1600 6.8 s; 2000x2000 12.6 s (16x the pixels, 56x the time). Extrapolated, not run: a 16-megapixel black image about 100 s, and the largest image the default MaxPixels accepts (11585x11585) about 40 minutes, with no way to cancel. The package is marked experimental; medium because it needs megapixels of ink and the caller chooses to trace the image.
- **Evidence:** `go test -count=1 -run 'TestFableP6' -v ./image/vectorize`

```
zz_p6_p6parse_test.go:26: 400x400 filled: 121.501241ms, 1 shapes, err = <nil>
zz_p6_p6parse_test.go:26: 1600x1600 filled: 6.803956892s, 1 shapes, err = <nil>
zz_p6_p6parse_test.go:30: 16x the pixels took 56.0x the time (121.501241ms, 6.803956892s)
--- FAIL: TestFableP6ThinFilledAreaSuperlinear (6.93s)
```

- **Suggested fix:** Thin with a worklist: after the first pass, only pixels within one step of a pixel deleted in the previous pass can change, so keep those instead of all of pts (linear in the ink area). Or refuse or pre-shrink ink thicker than a bound by the distance transform that Trace already computes (`dt`), and document the bound.

## Suspected, not confirmed

- **compress/snappy frame.go:96-98:** a chunk header's 24-bit length is allocated (up to 16 MiB) before the chunk is read and before the type-specific size check, so 8 bytes of stream make one 16 MiB allocation. Once per Reader (the buffer is reused); not measured, low at most.
- **archive/sevenzip header.go:566-575:** `sum += v` over a folder's substream sizes can wrap uint64, so a folder can pass `sum > f.unpackSize()` with sizes that do not add up. Not followed into the reader; the extraction limits probably catch it.
- **encoding/cbor decode.go:253-259:** itemEnd() answers len(data) when the item is not well-formed. After P6PARSE-1 is fixed this cannot happen on validated input, but returning an error there would turn any future slip into an error instead of a panic.
- **image/avif color.go:113-129:** matrix coefficients 15 (IPT-C2) and other unlisted values below 18 fall through to the BT.601 coefficients instead of "unsupported". Wrong colours for a rare file, no crash; not checked against libavif.

## Sibling triggers for the pass-4 and pass-5 fixes

All held; none could be triggered.

- **#394, #415, #416, #417 (doc/markdown delimiters, autolinks):** about 50 further shapes at two sizes with GFM + Smart (bracket and link shapes, link titles and destinations, footnote definitions nested on one line with blank and lazy lines, deep lists and block quotes with blank lines, setext lines over reference paragraphs, tables in block quotes, escaped pipes in cells, HTML block type 7, e-mail autolink tails, entities). Only the bracket shape of P6PARSE-5 is superlinear, and it is a different mechanism from the four fixes.
- **#384 (rtf index from an upper-cased copy), #401:** searched doc/, image/, encoding/, archive/, font/, text/ for an index or prefix test taken on strings.ToUpper/ToLower of a string and then used on the string itself: no site left (the remaining uses compare or test a prefix only).
- **#392, #399 (docx Markdown amplification):** the other strings.Repeat sites of the Markdown writer take a list level or heading level; docx (read.go:455), odf (text.go:244, :256) and the writer clamp both (0..8, 1..9, 1..6). odf `text:s` repeat counts are capped at 1000 a node (tree.go:152-166).
- **#393 (odf repeat counts):** the same two attributes in text.go:420 and :467 go through the cell cache and the MaxCells budget; no other repeat attribute is read.
- **#397, #382 (declared size allocated first):** font/woff inflate, table sizes and brotliExact are all behind inflatable()/MaxSize checks (woff.go:185-193, :255-269, :593-604). The same pattern in compress/ readers was checked site by site (see Coverage). The one unguarded site of this kind found in the area is P6PARSE-3 (plist).
- **#412 (avif copies per tile):** decodeLayer copies each tile once into planes sized from the grid (avif.go:818-868); alpha uses the same path.
- **#380, #381, #383, #385-#391, #395, #396, #398, #404-#411, #413, #414:** not retried here. REVIEW-f4-radlib.md and REVIEW-f5.md already ran sibling shapes for each (37 for doc/pdf alone), and building new PDF, DOCX, SFNT and SVG shapes did not fit this pass. Their regression tests are in the tree; I did not re-run them.

## Coverage

Read line by line (non-test sources):

- image/webp vp8.go, all of it: bool decoder, headers, intra modes, residuals (getCoeffs, parseResiduals), WHT and IDCT, prediction, loop filter and its lookup-table index ranges. Clean.
- image/avif color.go and transform.go, with the plane assembly and clapRect in avif.go they depend on. Clean (one suspected item above).
- image/docscan, all (docscan.go, gray.go, warp.go, flatten.go, page.go). Clean: sizes are bounded by MaxPixels, NaN and degenerate corners are refused, loops are linear or bounded by constants.
- image/vectorize, all (vectorize.go, trace.go, cleanup.go): P6PARSE-6. The joins, the touch index and the shape budget are bounded as documented.
- doc/markdown blocks.go and inlines.go, all: P6PARSE-5.
- encoding/cbor decode.go and stream.go (P6PARSE-1); Diagnose entry only.
- encoding/plist binary.go (P6PARSE-3) and the decoder half of xml.go (clean).
- encoding/sqlite btree.go, record.go, db.go, wal.go, sqlparse.go to parseColumn's REFERENCES branch, schema.go loadSchema/buildTable/buildIndex: P6PARSE-4. Page, cell, overflow-chain and WAL bounds are sound.
- encoding/yaml decode.go merge and alias paths (pairs, charge, countNodes, mapping): P6PARSE-2.
- encoding/terminfo Parse and parseExt (clean).
- archive/sevenzip header.go, all (clean; one suspected item).
- archive/squashfs: it is a writer only; it reads a caller's fs.FS, not an archive. Read, nothing to report.

Tested but not read line by line:

- encoding/yaml scanner.go, parser.go, resolve.go and the rest of decode.go; encoding/toml; encoding/ini; encoding/vcard; encoding/ics; encoding/desktopentry: about 100 pathological shapes timed at two sizes (nesting, anchors and aliases, merge lists, block and quoted scalars, dotted keys, arrays of tables, inline tables, folded lines, parameter floods, nested components, repeated groups and keys). Only the merge chain (P6PARSE-2) is superlinear; the nesting, alias, property and parameter limits all answer with errors.
- compress/ readers (bsdiff, snappy, lz4, bzip2, xz, zstd, lzma, brotli, ppmd, deflate64): only the allocation sites that take a size from a header were read (grep for make and Grow, then each site and its guard). All are guarded except the snappy note above.

## Not done or not verified

- **Not read:** encoding/urilist; encoding/yaml scanner.go, parser.go, encode.go; encoding/toml, ini, vcard, ics, desktopentry sources (probe only); the rest of sqlparse.go (literal, the tail of parseColumn) and the sqlite row and index readers above the B-tree; cbor encode.go, diag.go and fields.go; plist plist.go (assign) and the encoders; the bodies of the compress/ decoders (Huffman, FSE, range coders, match copy); archive/sevenzip reader.go and coders.go beyond what pass 3 read; archive/zipx and archive/extract (pass 3 read them); every doc/ and image/ writer (doc/pdf w*.go, canvas.go, writer.go, doc/docx write.go, doc/xlsx write.go, doc/epub write.go, image encoders): none was read for input they re-read; doc/markdown html.go, node.go, textmap.go; image/qr detect.go after decodeAt, image/gfx; the AV1 decoder that avif calls.
- No fuzzing (pass 3 did), no -race (no goroutines in these parsers except docscan's row workers, which write disjoint rows). GOARCH=386 was run for the plist test only; other 32-bit paths were checked by reading (cbor, sqlite, sevenzip size conversions: none found).
- The 40-minute figure of P6PARSE-6 and the 4-minute figure of P6PARSE-4 are extrapolated from the measured growth, not run.
- Dependencies, licences, secrets in history, govulncheck and release checks were outside this task.
- No issue was filed and nothing was pushed.

## Risks and open questions

- P6PARSE-1 is the first panic on input since pass 4 and sits in a package earlier passes covered by differential tests and fuzzing: the fuzz target decodes into `any`, which never takes the typed paths. Typed decode targets (structs with time.Time, pointers, interfaces, arrays) are under-tested in cbor, and probably in yaml, toml and plist assign() too. A fuzz target that decodes into a struct with one field of every supported kind would close that.
- P6PARSE-2 shows the yaml alias budget counts nodes, not work. Any other place that does more than constant work per charged visit would slip through the same way; I checked pairs() only.
- Severity is my call, on the scale of passes 4 and 5: a panic on input, or a few KB giving seconds and GiB, is high; quadratic costs that need hundreds of KB, megapixels, or that reserve memory without touching it are medium.

## Next

engineer-lead: assign fixes to engineer-senior. P6PARSE-1, -3, -4 and -5 are a few lines each; P6PARSE-2 needs a per-decode cache in pairs(); P6PARSE-6 needs a worklist in thin(). A reviewer other than the fixer re-runs the repro tests. Model: Fable 5.2.
