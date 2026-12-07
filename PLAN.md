# radlib-go: web-engine foundations plan

General-purpose libraries that the niton HTML, CSS, layout and JS engines
will build on. Nothing browser-specific lives here (see niton's README).
Rules: pure Go, no cgo, no external dependencies, every package passes the
official conformance suite for its standard where one exists.

Status as of 2026-12-07: round 2 in progress (sections below).

## Done

| Package | Standard | Conformance |
|---|---|---|
| unicode/norm | UAX #15 | NormalizationTest (all) |
| unicode/segment | UAX #29 | Grapheme/Word/SentenceBreakTest |
| unicode/linebreak | UAX #14 | LineBreakTest (19,338) |
| unicode/bidi | UAX #9 | BidiTest + BidiCharacterTest |
| net/punycode | RFC 3492 | RFC vectors |
| net/idna | UTS #46 | IdnaTestV2 |
| net/url | WHATWG URL | WPT urltestdata, setters, toascii |
| net/psl | Public Suffix List | test_psl.txt |
| net/mimesniff | WHATWG MIME Sniffing | WPT MIME type tests |
| text/textenc | WHATWG Encoding (all 40) | index round trips, spec vectors |
| text/atom | string interning | unit tests |
| text/regex | ECMA-262 RegExp + Annex B | unit tests; differential tests vs V8 and JavaScriptCore |
| image/webp | WebP container, VP8, VP8L, ALPH, ANIM | bit-exact vs libwebp 1.6.0 on libwebp-test-data + generated files |
| image/anim | animation model + compositor | unit tests; WebP animations vs libwebp |
| font/woff | WOFF 1.0, WOFF 2.0 (+ collections, transforms) | 324 files from installed fonts vs fontTools |
| image/apng | APNG frames on top of stdlib image/png | canvases vs Pillow 13.0.0; fuzzed |
| image/gifanim | GIF to the anim model on top of stdlib image/gif, Firefox leniency | canvases vs Pillow on Pillow's and Go's GIF test files; fuzzed |
| image/exif | EXIF/TIFF tags, orientation transform | orientation vs Pillow exif_transpose; fuzzed |
| image/jpegmeta | JPEG markers before SOS: SOF type, ICC (multi-chunk), EXIF, XMP, JFIF, Adobe | Pillow-written files; fuzzed |

Unicode data is 17.0.0. Regenerate tables with
`internal/ucd/fetch.sh /tmp/ucd` and then `go run gen.go -ucd /tmp/ucd` in
each package that has a gen.go. The cloud sandbox cannot reach unicode.org
or whatwg.org; fetch.sh uses the GitHub mirrors.

### text/regex notes

- Backtracking bytecode VM (vm.go) with an explicit heap backtrack stack
  (choice points plus undo entries for captures and counters); it replaced
  the recursive closure matcher on 2026-12-07 and agrees with it on 1.7M
  random cases. Captures reset per iteration,
  empty-check rule, atomic lookaround, backward lookbehind, modifiers,
  duplicate named groups, v-mode set operations, \q{}, properties of
  strings (RGI_Emoji and its six parts, from emoji-sequences.txt and
  emoji-zwj-sequences.txt).
- v-mode with i applies MaybeSimpleCaseFolding at parse time (sets are
  closed under case equivalence), so \P{..}, [^..] and -- / && are exact.
- A first-character prefilter skips impossible start positions.
- Differential testing used throwaway generators (not committed): random
  patterns and inputs run through `node` (V8; no modifiers or duplicate
  names in Node 22) and `bun` (JavaScriptCore), compared on match indices
  (d flag). About 400k cases agree. Known engine bugs where we follow the
  spec instead: V8 does not case-fold v-mode \p{..} and set operations
  (`/\p{ASCII}/iv` misses U+212A; `/[a--b]/iv` misses "A"); JSC accepts
  `\😀` as an identity escape in u/v mode.
- Limits: no recursion while matching. ErrStackLimit past 2^24 backtrack
  entries (about 4 per iteration of a group repeat, so ~4M iterations).
  Programs over 2^22 instructions and nesting over 2000 are SyntaxErrors.
  Capture-heavy patterns run ~9 MB/s (closure matcher: ~5), literals and
  single-character loops 100+ MB/s.
- Possible follow-ups: test262 property-escape data as extra testdata.

## Round 2: images and fonts (started 2026-12-07)

Rule from Josh: if the Go standard library has it, use it. PNG, JPEG
(baseline and progressive) and GIF pixels come from image/png, image/jpeg
and image/gif; radlib adds only what they lack.

Done: image/webp, font/woff, regex bytecode VM, image/apng,
image/gifanim, image/exif, image/jpegmeta (see the table above), and
font/shape (every HarfBuzz OpenType shaper).

### font/shape notes

- A port of HarfBuzz main's OpenType shaper (MIT; notice in shape.go),
  checked against HarfBuzz's test/shape/data/in-house tests with their
  expected output (not against uharfbuzz, whose bundled HarfBuzz 15 differs
  from main on ranged feature masks and a few other details): 5,252 of 5,288
  match. The comparison harness was a throwaway (a Go command reading test
  cases, a Python driver parsing the .tests files); rebuild it from the
  HarfBuzz checkout when needed.
- Pipeline, buffer limits, random feature RNG, language-tag tables
  (langtags.go from hb-ot-tag-table.hh via gentags.go) and Arabic tables
  (arabic_table.go via genarabic.go) follow HarfBuzz exactly.
- Ported shapers: default, Arabic (+ Syriac, N'Ko, Mongolian joining,
  stch, fallback forms via synthesized lookups), Hebrew, Thai/Lao, Hangul,
  Indic, Khmer, Myanmar (+ Zawgyi), USE. The syllable scanners are
  HarfBuzz's Ragel tables, and the Indic and USE category tables come from
  HarfBuzz's generated headers: `go run genmachines.go -hb <harfbuzz>`
  rewrites syllabic_tables.go.
- Remaining misses: AAT (kerx, morx, trak), cross-stream and vertical
  `kern`, Arabic PUA fonts (hb-ot-shaper-arabic-pua.hh), fonts sfnt can't
  open (dfont, CFF2, bitmap-only), Unicode 18, glyph IDs over 16 bits.

Next, in order:
1. **font/shape**: Arabic PUA fonts and cross-stream kern when convenient.
   Speed (2026-12-07): HarfBuzz-style set digests per lookup and subtable,
   cmap and GDEF caches, allocation-free matching and pooled buffers took
   900 characters of Latin from 250 to 100 µs (811 allocations to 4).
   PairPos class caches are the next step if it matters.
2. **font/color** (IN PROGRESS when paused 2026-12-07 13:25 UTC): COLR v0/v1
   + CPAL, CBDT/CBLC, sbix, as a port of HarfBuzz main's OT/Color and
   hb-paint. API: `Font.Paint(g, Painter, *PaintOptions) bool` where
   Painter mirrors hb_paint_funcs_t (transforms, clip glyph/rect, color,
   fill glyph, image, linear/radial/sweep gradients, groups with
   composite mode); plus Palette/PaletteFlags/Layers/IsColorGlyph and an
   Extents port of hb-paint-extents. Variations ignored (default instance).
   A draft (color.go, data.go, paint.go; colr.go and bitmap.go not yet
   written, does not build) is saved in the project files as
   radlib-wip/font-color-draft.tar.gz, not in the repo.
   Remaining: colr.go (paint dispatch for formats 1-32, ClipList,
   BaseGlyphList/LayerList, v0 records), bitmap.go (CBLC strike choice,
   index formats 1/2/3/5, PNG formats 17/18/19, sbix strikes with dupe),
   boundedPainter + extents painter, font/sfnt accepting bitmap-only fonts
   (no glyf/loca/CFF but CBLC/sbix present; add HasOutlines), then tests.
   Oracle: HarfBuzz main's test/api/results-paint traces (test-paint.c
   prints them; fonts in test/api/fonts: test_glyphs-glyf_colr_1.ttf,
   bad_colrv1.ttf, RocherColorGX.abc.ttf, cbdt-format19-*.ttf, sbix*.ttf).
   Clone with `git clone --depth 1 --filter=blob:none --sparse
   https://github.com/harfbuzz/harfbuzz` then `git sparse-checkout set src
   test/api` (works through the sandbox proxy). Port hb_paint_bounded,
   hb_decycler (done in draft), budgets (1<<24 per glyph, 16 per colour
   stop), depth 64, edges 16384. Message the radui thread with the API
   when it lands.
3. **image/icc**: ICC profile parsing and transforms to sRGB (matrix/TRC
   and LUT-based v2/v4 profiles), for JPEG/PNG/WebP embedded profiles.
   Verify against LittleCMS through Pillow's ImageCms.
4. **image/avif**: later.

Known gaps: image/jpeg cannot decode arithmetic-coded or 12-bit JPEGs
(jpegmeta reports them); APNG and GIF composite in 8-bit sRGB without
colour management until image/icc lands.

## Round 2: compression and archives (2026-12-07)

Same rule: stdlib's compress/flate, zlib, gzip, bzip2 (decode),
archive/zip and archive/tar are used, not rewritten.

Done: compress/deflate64, compress/lz4, compress/snappy, compress/lzma
(LZMA, LZMA2, .lzma), compress/xz, compress/bcj, compress/bzip2 (encoder),
hash/xxhash, archive/zipx, archive/sevenzip (reader), archive/extract.

Possible next steps (not started; ask Josh first):
1. LZMA optimal parsing (price tables, like xz's normal mode): about 5-10%
   smaller output; and a faster encoder (currently ~4 MB/s at level 6).
2. Zstandard encoder and dictionary support in compress/zstd (zstd is the
   modern default for packages, HTTP and databases).
3. Brotli encoder (HTTP `Content-Encoding: br` for servers, WOFF2 writing).
4. PPMd (7z's text method, ZIP method 98) decoder for archive/sevenzip.
5. A 7z writer (LZMA2, BCJ, AES) for apps that create archives.
6. XXH3 in hash/xxhash; seekable xz/zstd readers (random access by block).

## Round 2: networking, Intl and app libraries (2026-12-07)

Same rule: net/http (HTTP/1.1, HTTP/2), crypto/tls, encoding/json,
encoding/base64 and friends are used as they are; packages here plug
into them (http.RoundTripper, http.CookieJar, *net.Resolver).

Done: net/http3 Transport + AltSvcTransport, net/altsvc, net/websocket,
net/cookiejar, net/httpcache, net/doh, net/dataurl, net/bloburl,
intl/locale, intl/plural, intl/number, intl/list, intl/reltime,
intl/datetime.

Intl notes: data is CLDR 48.2 JSON (internal/cldr/fetch.sh), the version
Node 22's ICU 78.3 ships; the reference is Node's Intl, through the
generator scripts in each package's testdata. intl/datetime ports ICU's
DateTimePatternGenerator and time zone name fallbacks and V8's option
model; zone rules come from Go's time package, so tzdata differences
between Go and ICU show up as offset differences. POSIX-style zones
(EST5EDT) stay canonical with no names, as in ICU.

PAUSED 2026-12-07 13:30 UTC in the middle of intl/collate (Josh asked for a
pause point). State of intl/collate (ICU 78.3 / CLDR 48.2 port, NFD input):
- Done and tested: root table generator (gen.go, fetch.sh; FractionalUCA,
  FDD0 entries are root-elements only), CE iterator with contractions,
  prefixes, discontiguous matching and numeric CEs (iter.go), comparison
  with all ICU settings and script reordering ranks (compare.go). Root
  passes all lines of CollationTest_CLDR_NON_IGNORABLE/SHIFTED (needs
  UCA_TEST_DIR, default /tmp/uca, from fetch.sh).
- Written, lightly tested: ports of CollationWeights (weights.go),
  CollationRootElements (elements.go), CollationBuilder (builder.go),
  CollationRuleParser with [import]/[reorder]/[suppressContractions]
  (parser.go), ICU's CollationLoader bundle/type fallback (load.go), and
  the public API New/NewRules/Compare/Resolved with V8's option and
  resolvedOptions model (collate.go). quick_test.go passes for en, de
  phonebk, sv, da, es, cs, numeric, base sensitivity.
- Resume here:
  1. zh and ja fail to build: "primary tailoring gap too small" from
     makeTailoredCEs after &[last regular] <* with thousands of ideographs.
     Suspect weights.go (allocWeights with lengthening to 3/4-byte weights)
     vs ICU collationweights.cpp; ICU sources for comparison were in
     /tmp/icusrc (gone after the sandbox resets; re-fetch from
     unicode-org/icu release-78.3 icu4c/source/i18n).
  2. Node corpus generator in testdata (all available locales x options,
     compare pairs and sorted word lists; resolvedOptions), then fix diffs.
  3. Fuzz (rules parser and Compare), README intl table row, memory note.
  4. Optional: sort keys (Key) matching compareCEs.

Next, in order:
1. intl/collation: finish (see above).
2. Config formats: TOML 1.0 (toml-test suite), YAML 1.2 (yaml-test-suite),
   INI.
3. SQLite file-format reader (read-only B-tree walker, schema, records).
4. Embedded KV store (single file, crash-safe).
5. fs watching: inotify (Linux), kqueue (darwin).
6. Standard paths: XDG base dirs and user dirs, macOS equivalents.
7. Keyring over sys/dbus (Secret Service API).
8. i18n message catalog (ICU MessageFormat on intl/plural and intl/number).

Gaps: intl/datetime is Gregorian only and lacks formatRange;
intl/number lacks formatRange; no live HTTP/3 test in the sandbox (no UDP).

## Checks before pushing

`go vet ./...`, `GOARCH=386 go vet ./...`, `go test ./...`, gofmt.
Push straight to main; `git pull --rebase` first since several threads
push concurrently.

## Reviewer notes (round 2, paused 2026-12-07)

Checked on everything up to this commit: build, vet (amd64, 386, arm64,
darwin), full tests, no cgo, no external deps, short fuzz runs of every
decoder/parser with a fuzz target, input-sized allocations in the new
decoders. Still to review when work resumes:
- intl/collate once finished (currently WIP, not reviewed).
- font/shape: only mechanical checks and fuzzing so far; compare against
  hb-shape over the installed fonts as was done for font/sfnt.
- image/webp against a reference decoder (none in the sandbox).
- net/doh, net/httpcache, net/cookiejar, sys/portal: read for hostile
  input; archive/zipx and compress/bcj have no fuzz target.
