# Bug hunt: font/ (radlib-go main @ 25ea1cab)

### WOFF2 glyf: point slice allocated before the 65535-point limit is checked (about 12x memory amplification)
- Package/file:line: font/woff/glyf.go (reconstructGlyf, `pts = make([]point, total)` around line 258; the `end >= 65536` check comes after it)
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: for a simple glyph the contour point counts are summed (bounded only by `total < 1<<27` and by the flag stream length) and `make([]point, total)` (24 bytes per point) is done before the later `end >= 65536` check rejects the glyph. A glyph can never have more than 65536 points, so the file is certainly corrupt, but a 1 MB WOFF2 (padded with a private block to pass the 100x ratio check) makes Decode allocate about 1.2 GiB and run about 1 s before returning ErrCorrupt. At the default 256 MiB limit a 2.5 MB file reaches roughly 2.4 GiB. All memory is transient but concurrent decodes of web fonts multiply it.
- Repro: `font/woff/zz_bughunt_test.go` TestHugePtsAlloc builds a one-glyph WOFF2 (763 contours x 65535 points, all-zero flag and glyph streams, brotli compressed via compress/brotli). `go test -count=1 -run TestHugePtsAlloc -v ./font/woff` printed `file 1000188 bytes, uncompressed 100008742` then `err=woff: corrupt file alloc=1243 MiB time=1.07s`. (Test source is in the worktree; copy it from there.)
- Suggested fix: return ErrCorrupt as soon as the running `total` (or the running contour end) exceeds 65536 inside the count loop, before allocating.

### sfnt.Parse of a CID-keyed CFF: Private DICT parsed once per Font DICT, aliasing makes it quadratic (minutes of CPU from a 2 MB font)
- Package/file:line: font/sfnt/cff.go parseCFF (the `for i := 0; i < fda.count; i++` loop, calling `privateSubrs(fd)` which calls `parseDict(d.slice(poff, size))`), about lines 281-298
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: for every Font DICT in the FDArray (up to 65535) Parse parses the Private DICT named by that FD's `Private` operator, with no cache and no budget. Many FDs may name the same (offset, size) and a Private DICT may be nearly the size of the table (nothing limits `size` except the table bounds), so Parse costs FDs x table size. Measured about 13 ms per FD for a 1 MiB Private DICT; an FD entry is 11 bytes, so 65535 FDs fit in about 720 KB and Parse would take roughly 14 minutes of CPU from a font under 2 MB. The same shape also hits sfnt.ReadInfo callers only if they Parse; sysfont.Scan uses ReadInfo (not affected), but any application loading an untrusted font (radui, doc/pdf, shape) is. Subset has the same flaw and it is worse: font/sfnt/subset.go privateRegion parses the Private DICT again per FD and copies `d[off:end]` per FD into the output. Measured (TestSubsetAliasedPrivate, 100 FDs, 1 MiB Private DICT): a 1,050,124-byte font gives a 104,859,148-byte subset and Subset took 74 s (so doc/pdf embedding of an untrusted CID-CFF font is affected too).
- Repro: `font/sfnt/zz_bughunt_test.go` TestCFFAliasedPrivateParse builds an OTTO with head, maxp, hhea and a CID CFF where N Font DICTs all point at one 1 MiB Private DICT of zero bytes (operator `version` with no operands). `go test -count=1 -run TestCFFAliasedPrivateParse -v ./font/sfnt`:
  `fonts 1050124 bytes, 100 FDs: err=<nil> Parse took 1.46s` and `fonts 1051424 bytes, 200 FDs: ... Parse took 2.66s` (linear in FDs).
- Suggested fix: parse each distinct (offset, size) Private DICT once (memoize by key), and/or charge total DICT bytes parsed against a budget proportional to the table size (as the varstore code does).

### sfnt Name/ReadInfo: every matching name record is decoded even when it cannot win (CPU DoS from a 130 KB font, hits sysfont.Scan)
- Package/file:line: font/sfnt/name.go Name (the `utf16BE(raw)` / `macRoman(raw)` calls inside the record loop, lines ~37-62); reached from sfnt.ReadInfo (info.go) and so from sysfont.Scan
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: Name converts the string of every record with the requested name ID (allocating a []uint16 and a string) before comparing its score with the best so far. Records may alias one long string (offset and length are independent 16-bit fields), so 5460 records (the most that fit before the 16-bit storage offset) each naming the same 65534-byte string cost 5460 x 64 KB of decoding per call; ReadInfo calls Name for up to six IDs. The font is about 130 KB. sysfont.Scan runs ReadInfo on every .ttf/.otf/.ttc in the user's font directories (~/.local/share/fonts etc.), so one hostile file stalls a scan; Parse'd fonts hit it through Font.Name too.
- Repro: `font/sfnt/zz_bughunt_test.go` TestNameAliasedRecords builds an OTTO (head, maxp, hhea, a tiny CID CFF, and a name table of 5460 Windows/English family-name records all at offset 0 with length 65534) and calls ReadInfo. `go test -count=1 -run TestNameAliasedRecords -v ./font/sfnt` gave: `font 131344 bytes, name table 131060 bytes: err=<nil> family len=32767 ReadInfo took 4.11s`.
- Suggested fix: compute the score first and decode only when `score > bestScore`; additionally cap the number of records examined or the decoded length (names over e.g. 1 KB are never useful).

### WOFF 1.0 Decode allocates the full declared size (up to 256 MiB) from a 72-byte file
- Package/file:line: font/woff/woff.go decode1 (`out := make([]byte, int(sum))`, and inflate's `make([]byte, size)` per table)
- Severity: low (medium for servers decoding uploaded fonts concurrently)
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: decode1 only checks the declared totalSfntSize/table sizes against Options.MaxSize (default 256 MiB), then allocates the whole output before inflating anything. WOFF2 refuses a declared size over 100x the file size (as google/woff2); WOFF1 has no such check, although zlib cannot expand more than about 1032:1, so a table of orig bytes needs at least orig/1032 compressed bytes. A tiny, invalid file therefore costs up to 256 MiB (plus a second copy in inflate's buffer, up to 512 MiB peak) of zeroed allocation per Decode call.
- Repro: `font/woff/zz_bughunt_test.go` TestWOFF1AllocFromTinyFile builds a 72-byte WOFF1 with one table declaring origLength 200 MiB and 8 bytes of data. `go test -count=1 -run TestWOFF1Alloc -v ./font/woff`: `file 72 bytes: err=woff: corrupt file alloc=200 MiB`.
- Suggested fix: reject a table whose comp*1032+slack < orig (and a total over about 1100x the file size) before allocating, or grow the output while inflating.

### outlinetext.New silently discards Options.Bold when Options.Regular is nil and a system Arial/Helvetica exists
- Package/file:line: font/outlinetext/recognize.go New (`reg, bld := o.Regular, o.Bold; if reg == nil && !o.NoSystemFonts { reg, bld = systemArial() }`), about line 212
- Severity: low
- Labels: bug
- Status: LIKELY (code reading; needs an installed Arial or Helvetica to show)
- What is wrong: the assignment `reg, bld = systemArial()` replaces the caller's Bold bytes too. The documentation says Regular and Bold are independent ("Nil means the installed Arial ... else the bundled Liberation Sans"), so a caller who passes only Bold gets the system bold (or, when the system has no Arial bold, Regular used for both) instead of the font they supplied. With NoSystemFonts set, or when no Arial exists, Bold is honoured, so behaviour depends on the machine.
- Repro: on a machine with Arial installed: `New(&Options{Bold: myBoldTTF})` then inspect `rz.faces[1].name`/glyph outlines: they come from the installed Arial Bold, not myBoldTTF.
- Suggested fix: only overwrite `reg` (and `bld` only when o.Bold is nil): `sr, sb := systemArial(); reg = sr; if bld == nil { bld = sb }`.

## Coverage
- Read closely: font/woff (woff.go, glyf.go), font/sysfont (all), font/sfnt: sfnt.go, info.go, name.go, cmap.go, coverage.go, kern.go, subset.go, cff2.go, parts of cff.go (parseCFF, parseDict, charstring run, FDSelect), desubr.go, variation.go (Instance, avar), glyf.go (loader limits).
- Skimmed: font/shape (shape.go, font.go, layout.go, cache.go, plan.go planFor/planKey, apply.go recurse/budgets, arabic context handling), font/color (bitmap.go, colr.go lookups), font/outlinetext (font.go, prefilter.go, recognize.go New/Recognize/makeBlobs/worker pool), sfnt/gvar.go and internal/varstore only by grep for 32-bit int conversions (386 test runs of sfnt, woff, color, sysfont, varstore all pass).
- Not reached: font/shape script shapers (indic, use, khmer, myanmar, hangul, thai, hebrew), gsub/gpos lookup application bodies, normalize.go, fallback.go, variations.go, otmap.go; font/color paint.go, extents.go; font/outlinetext holes.go, raster.go, recognize.go scoring; sfnt/gvar.go and glyf.go interpolation bodies.
- Tried and found nothing: composite glyph depth/work limits, cmap 4/6/12/13 lookups and Coverage, ReadInfo/readTable allocation bounds, sbix/CBDT index checks, shape plan cache keying, Recognize worker/cancel logic.
- Resource findings share one pattern (aliasing: many records pointing at one large blob, parsed or copied per record). Similar shapes worth a look elsewhere: CFF2 FDArray (capped at 256 FDs, so about 3 s per MiB Private DICT), name table records, sbix/CBLC strikes.
