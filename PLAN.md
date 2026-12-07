# radlib-go: web-engine foundations plan

General-purpose libraries that the niton HTML, CSS, layout and JS engines
will build on. Nothing browser-specific lives here (see niton's README).
Rules: pure Go, no cgo, no external dependencies, every package passes the
official conformance suite for its standard where one exists.

Status as of 2026-12-07: **paused**. Pick up at "Next" below.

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

Unicode data is 17.0.0. Regenerate tables with
`internal/ucd/fetch.sh /tmp/ucd` and then `go run gen.go -ucd /tmp/ucd` in
each package that has a gen.go. The cloud sandbox cannot reach unicode.org
or whatwg.org; fetch.sh uses the GitHub mirrors.

### text/regex notes

- Backtracking CPS matcher (closures). Captures reset per iteration,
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
- Limits (added in review): the matcher recurses once per iteration of a
  repeated group, and Go cannot recover from stack exhaustion, so Exec
  returns ErrStackLimit past about 260,000 nested iterations of something
  like `(?:a|b)*` (V8 manages millions on its heap-allocated backtrack
  stack). Single-character repeats (`.*`, `[^"]*`) and literals loop and
  are unlimited. Patterns nested deeper than 2000 or with more than 65536
  sequential non-literal nodes are syntax errors. The bytecode VM below
  would lift the iteration limit; that is the main reason to do it.
- Possible follow-ups: compile to a continuation-free form or bytecode VM
  with an explicit backtrack stack, to lift the limit above and to cut
  closure allocations (simple literals run at 100+ MB/s, capture-
  heavy patterns around 5 MB/s); test262 property-escape data as extra
  testdata.

## Next (phase 2, not started)

1. **image/webp** (done 2026-12-07) decoder: VP8L lossless first, then VP8 lossy, then the
   extended format (VP8X, alpha ALPH chunk, animation ANMF). Return
   image.Image types from the standard library. Test against libwebp's
   test images (fetch via GitHub mirror) by comparing decoded pixels with
   reference PNGs.
2. **font/woff2** plus WOFF1: unwrap to plain sfnt bytes for font/sfnt
   (owned by the radui thread; `sfnt.Parse` returns ErrUnsupported on
   wOFF/wOF2 magic so callers unwrap first). WOFF1 uses zlib
   (compress/zlib from the stdlib); WOFF2 uses radlib-go's compress/brotli and the glyf/loca and
   hmtx transforms. Test with the W3C woff2 conformance files
   (github.com/w3c/woff2-compiler or the WPT fonts) and round trip
   through font/sfnt.
3. Then, as needed by niton: CSS-adjacent general pieces only if they are
   not browser-specific (for example a generic tokenizer helper), decided
   with Josh.

## Checks before pushing

`go vet ./...`, `GOARCH=386 go vet ./...`, `go test ./...`, gofmt.
Push straight to main; `git pull --rebase` first since several threads
push concurrently.
