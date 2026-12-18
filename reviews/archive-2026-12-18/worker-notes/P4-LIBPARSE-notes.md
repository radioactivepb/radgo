# P4 LIBPARSE notes (started Thu Dec 17 06:05:52 UTC 2026)
worktree: /root/work/wt-p4-libparse (detached b960936b)
READ clean: image/exif, iptc, jpegmeta, xmp, xcursor
image/meta read. Candidates:
 - C1 heif.go readHEIF: every "Exif" item whose data fails the off check is re-copied (itemData up to 64MB each) -> quadratic CPU. NEED REPRO.
 - C2 readJPEG ext XMP: make([]byte, full<=64MB) per distinct GUID, per 75-byte segment -> mem amplification. NEED REPRO.
 - C3 summary clampRating(NaN) -> MinInt64 on amd64 (xmp:Rating="NaN"). low. NEED REPRO
 - S: rewriteJPEG stops at RSTn/TEM/handles D8 differently from jpegSegments -> Strip leaves EXIF that Read still finds (suspected/low)
icc: read all (profile,curve,lut,mpe,pipeline,interp,link,transform,fast,image) clean. suspected-low: ~25 LUT tags may each copy a CLUT (2x profile size each).
svg read: dom,tree,style,convert,pathdata,transform,image,effects. Candidates:
 - C4 svg image.go: no total budget on <image> decode; c.images retains every decoded raster (64MP each, 8KB 1-bit PNG) and nested svg docs (gz 1000:1, 64MB each, Source tree kept). 1 MB svg -> GBs. gz nesting multiplies (period <32KB). NEED REPRO.
 - C5 svg deep nesting / css cascade cost on deep trees: test empirically (depth 100K g).
 - S: expandEntities fails any >16MB doc with a DOCTYPE entity (Illustrator) - documented limit.
svg all files read. CONFIRMED by scratch test (image/svg/zz_p4_scratch_test.go in worktree):
 - LIBPARSE-1 render.go:543 renderTile tw*th int overflow (pattern 2^32 x 2^32 userSpaceOnUse) -> panic "gfx: surface too large" in Rasterize.
 - LIBPARSE-2 paint.go gradient(): stops re-resolved + copied per referencing shape: n stops x n rects: 200KB -> 13s, 610MB (quadratic).
 - LIBPARSE-3 image.go: no total image budget: 20 x 8KB 1-bit PNG data URLs (211KB svg; 670 B gzipped as nested svgz image) -> 1.2GB heap.
 deep nesting (20K) and descendant selectors fine.
TODO: sfnt, woff, pdf, docx, xlsx, odf, rtf, epub, opc, markdown, colorspace; then repros for C1,C2,C3.
 - C6 sfnt kern.go parseGPOSKern: features(n)*lookupIndexCount(m) map writes; lookups*subtables*pairsets (65535^3) aliasing same bytes -> Parse hang from few-KB font; subs memory. NEED REPRO (strong). Also kernTable per-call cost up to len/8 subtables (low).
 - C7 sfnt cff.go parseCFF FDArray: INDEX offsets may alias (only a>=1,b>=a per entry) -> 32767 entries each spanning whole payload -> quadratic parseDict. NEED REPRO.
 - C8 woff.go decode2: metadata brotliExact(make metaOrig<=maxSize 256MB) with no ratio check (WOFF1 has inflatable()) -> ~60-byte file allocs 256MB (same class as #277). NEED REPRO.
sfnt read all except tail of subset; woff.go read.
woff glyf.go read clean. sfnt subset read clean.
 - CONFIRMED LIBPARSE docx read.go:760 run(): AlternateContent builds kids with nil rPr -> nil deref in elem.child (xmltree.go:118). scratch test doc/docx/zz_p4_scratch_test.go. HIGH (common Word construct).
 - S: docx parseTree 4M nodes cap ~450MB from 16KB zip; images: per-part cap 512MB, no total (documented per part).
 - C9 docx markdown.go styled(): fence loop quadratic on a code run of N backticks; C10 docx markdown.go table(): every row padded to cols (sum of spans<=64 each): rows x cols output blowup from KB input. NEED REPRO.
 - C11 xlsx numfmt.go formatNum comma loop / zeroPlaceholderAhead quadratic in format code (<=1024): measure per-cell cost. xlsx read/ref/styles/numfmt read; no panics found by reading.
--- RESUMED run 2 (Dec 17) ---
repro tests now in worktree: font/sfnt/zz_p4_libparse_test.go, font/woff/zz_p4_libparse_test.go (copy to /root/work/p4lp-out at end)
 - CONFIRMED LIBPARSE-4 (C6) GPOS cubic: 8KB font Parse 1.5s (n=1000), HIGH.
 - CONFIRMED LIBPARSE-6 (C8) woff2 meta 53 bytes -> 256MiB alloc. low.
 - CONFIRMED LIBPARSE-5 (C7) CFF FDArray alias quadratic: 192KB font 18s. medium/high.
 - CONFIRMED LIBPARSE-7 (C2) jpeg ext XMP: 1268-byte JPEG -> 1 GiB alloc (16 GUIDs x 64MiB). image/meta/zz_p4_libparse_test.go. medium/high
 - CONFIRMED LIBPARSE-8 (C1) heif Exif quadratic: 992KB -> 9.2 s. medium
 - CONFIRMED LIBPARSE-9 (C3) clampRating(NaN) = MinInt64. low
 NEXT: docx C9/C10 repro, xlsx C11, final svg/docx tests (rename scratch), then read pdf, odf, rtf, epub, markdown, webp/avif/apng/gifanim/sixel/anim/colorspace.
 - CONFIRMED LIBPARSE-10 docx AlternateContent nil rPr panic (test in doc/docx/zz_p4_libparse_test.go). HIGH
 - CONFIRMED LIBPARSE-11 (C10) docx Markdown table: 1.2KB docx -> 366MiB md, 13.6GB allocated. medium
 - CONFIRMED LIBPARSE-12 (C9) docx styled fence quadratic: 200K backticks 7.9s. low/medium
 TODO check same table padding in odf/xlsx/rtf/pdf markdown writers.
 - svg tests finalized image/svg/zz_p4_libparse_test.go; all tests backed up to /root/work/p4lp-out/tests. xlsx numfmt C11: max 3ms/cell, lazy (Cell.Text), not a finding. NEXT read: rtf, odf, epub, markdown, pdf, decoders.
 - CONFIRMED LIBPARSE-13 rtf hyperlink() ToUpper index panic (doc/rtf/zz_p4_libparse_test.go). medium. rtf.go read.
 - CONFIRMED LIBPARSE-14 isCodeFont per run x font name length: docx 6.3KB -> 103 s (HIGH); rtf 400KB -> 23 s. tests in doc/docx and doc/rtf zz_p4_libparse_test.go. rtf fully read. NEXT odf, epub, markdown, pdf, decoders
 - CONFIRMED LIBPARSE-15 odf ods.go readRowsIn/readRow int wrap -> MaxCells budget becomes MaxInt (doc/odf/zz_p4_libparse_test.go). medium. odf fully read (isCodeFont per style apply = same as -14; Span<=1000 feeds docx Markdown blowup -11). NEXT epub, markdown, pdf, decoders
 - epub read (read/text/toc) clean.
 - CONFIRMED LIBPARSE-16 markdown Smart quotes quadratic (processEmphasis): 200KB 24.6s. medium/low. markdown: 70 pathological patterns timed, rest fine; not read line by line. NEXT pdf, decoders
 - CONFIRMED LIBPARSE-17 pdf page.go loadPages: shared /Kids array pushed per node: 172KB pdf -> 2.8GB allocated (peak ~256*m*80B). HIGH. pdf read so far: reader, lexer, filter, repair, page. TODO: content, interp, font, cmap, security, textlayout, annot, object; then decoders (webp/avif/apng/gifanim/sixel/anim/colorspace/qr) at least skim; then write report.
 - CONFIRMED LIBPARSE-18 pdf cmap codespace ranges uncapped, scanned 5x per code: 440KB -> 13.9s. medium. cmap.go read, font.go first 420 lines read.
 - CONFIRMED LIBPARSE-19 pdf text output amplification (ToUnicode long dst / uniXXXX names): 60KB pdf -> 100MB text, 1.45GB alloc. HIGH. font.go read.
 - CONFIRMED LIBPARSE-20 pdf interp.font direct font dict reloaded per Tf (13ms per Tf with W array): 2.4KB -> 2.7s. high/medium. interp.go read partially (lines 1-330, 560-860 of stripped), content.go read. NOT read: security.go, textlayout.go, annot.go, object.go, canvas/writer side, rest of interp (colors/shading). NEXT: grep-level check of image decoders, then write report.
--- DONE run 2: 20 findings written to REPORT-4-LIBPARSE.md, findings/FABLE-4-LIBPARSE.json, repro-tests/radlib-go/*/zz_p4_libparse_test.go. Worktree removed. Local copies in /root/work/p4lp-out (tests/, scripts/gen.py).
