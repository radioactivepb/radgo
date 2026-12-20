# Bug hunt 4: font/ (radlib-go main @ 99260141)

Worker: Sonnet 5.5. No CONFIRMED findings.

## Findings
None.

## Hunt 3 fix check
Copied both hunt 3 repro files (font/sfnt, font/woff) into a worktree and ran them (helper names renamed to avoid clashes with the in-tree regression tests of the same bugs). All PASS:
- #275 TestCFFAliasedPrivateParse: Parse 20 ms (was 1.46 s for 100 FDs), flat in FD count. TestSubsetAliasedPrivate: subset 1,050,124 bytes (was 104 MB / 74 s), 0.58 s.
- #276 TestNameAliasedRecords: ReadInfo 0.5 ms (was 4.11 s).
- #274 TestHugePtsAlloc: alloc 99 MiB (was 1243 MiB); ErrCorrupt. Remaining 99 MiB is the legitimate brotli output buffer, not the point slice.
- #277 TestWOFF1AllocFromTinyFile: alloc 0 MiB (was 200 MiB).
Near misses checked: WOFF1 metadata block also gets the inflatable() check; woff2 metaOrig bounded by MaxSize and brotliExact of a tiny block can still allocate up to MaxSize (documented in Options.MaxSize, not re-filed).

## Method and coverage
- Read closely: font/woff woff.go and glyf.go (decode1, decode2, TTC handling, reconstruct, hmtx, glyf transform), sfnt/gvar.go (applyGvar, packedPoints/Deltas, iup, inferDelta), color/bitmap.go (CBLC/CBDT index subtables, sbix, dupe loop).
- Mutation stress (not in repo, throwaway tests in worktree): 463,039 random table-level mutations over all sfnt testdata fonts driving the package's checkFont (Parse, ReadInfo, names, glyph loading, Instance, Subset): no panic, no call over 3 s. 123,500 whole-file mutations of the shape testdata fonts shaped in LTR/RTL/TTB over Latin/Arabic/Indic/Khmer/Myanmar/Thai/Hangul/calt text: no panic, no shape over 1 s, clusters always in range.
- Not reached: script shapers' internals, color paint.go/extents.go, WOFF2 itself under mutation (relied on existing FuzzDecode/FuzzGlyf).

## Suspected / noted (not filed)
- woff2 TTC: a non-first font that shares a transformed glyf with an earlier font but has its own transformed hmtx gets empty glyfInfo, so numHMetrics > numGlyphs gives ErrCorrupt. google/woff2 has the same limitation, so not a bug against the reference.
- woff2 glyph with numberOfContours 0x8000..0xFFFE is rebuilt as a "simple" glyph with a negative contour count (matches reference behaviour; sfnt rejects it downstream).
