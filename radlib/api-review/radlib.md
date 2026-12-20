# radlib-go API stability inventory

Branch au/api-review, started 2026-12-09 6:10 AM CST, against main. Document only; no code changes.

Each non-internal package is checked for names and layout, constructors and the Options pattern, errors and sentinels, context use, concurrency contracts, zero values, limits, and consistency with API.md. Verdicts:

- **keep**: stable as is (doc gaps noted, not blocking).
- **fix before stable**: needs a deliberate change before v1, with the proposed exact signature and a one-line release note. Most are add-only (new name, old one deprecated); the few true breaks are marked.
- **stays experimental**: already marked Experimental, or not ready to promise.

Order: (a) Print2CAD packages, (b) MentorSoft packages, (c) the rest by area. Each group was audited by an independent read-only reviewer against API.md.

## (a) Print2CAD packages

### Print2CAD: CAD, PDF and text encoding

Audited 2026-12-09 (US Central) against API.md on main, read-only. No non-internal subpackages exist under these five dirs (only testdata/ and data/).

| Package | Verdict | Notes |
|---|---|---|
| cad/dxf | fix before stable | API is otherwise model-clean (pointer opts, nil = defaults, DefaultMax* consts, ErrTooLarge wrapped, *SyntaxError, concurrency stated, tables charged to the vertex budget at reader.go:129-142). One naming fix: write options are `Options` while read options are `ReadOptions`, the reverse of doc/pdf (`Options` = read, `WriterOptions` = write). Add-only fix, see below. Package doc still says Experimental (doc.go); that label is about AutoCAD verification and unhandled POLYLINE/binary DXF, not API. |
| cad/drawing | stays experimental | Already Experimental: model lacks blocks/inserts/MTEXT/dimensions. API itself would pass as keep: useful zero values (Drawing = empty mm drawing, Style = layer 0/ByLayer), Hairline flag instead of a zero sentinel, concurrency stated. Future Insert/Block support is add-only (new entity types + a Blocks field). Sentinels ACIByBlock=-1, LineweightByLayer=-1/-2 mirror DXF and are documented; fine. |
| cad/cleanup | stays experimental | Already Experimental (tolerances tuned on one plotter PDF, no reference). Gaps before the label comes off: `MergeCollinear` doc was fixed on main by d208fe1 after this audit; tolerance units ("drawing units") stated only on ArcOptions.Tolerance, not on Join/MergeArcs/MergeCollinear/PurgeCollinear tol; `BezierToArc(p, devPct, absTol)` takes loose floats while `ArcsFromSegments` takes *ArcOptions; `UnionRings` reports failure (including over DefaultMaxUnionEdges) as ok=false rather than an error wrapping a too-large sentinel; `Kind` has no String. All fixable add-only. |
| doc/pdf | fix before stable | Strong overall (Open(ra, size, *Options), nil = defaults, ErrDecodeBudget wraps ErrTooLarge, Reader concurrency stated, depth/xy-cut limits at textlayout.go:309). One API.md break worth paying: `UnsupportedFilterError` is a value type (filter.go:28-31). Plus add-only/doc items below. |
| text/textenc | fix before stable | Streaming fatal decoding is unusable: `Decoder.Fatal` stops decoding but `Decode` returns only `[]byte` and the failure flag is unexported (textenc.go:183-231), so a caller cannot tell an error from end of input. Fix is add-only. Also doc-gate gaps: package doc has no quick start or concurrency statement. |

**cad/dxf (fix before stable)**
- Options naming is inverted relative to sibling doc/pdf (pdf: `Options` for Open, `WriterOptions` for NewWriter; dxf: `Options` for Write, `ReadOptions` for Read). Proposed:
  ```go
  // WriteOptions are options for Write. The zero value and nil are the defaults.
  type WriteOptions struct {
      // Version is the file version. Empty means DefaultVersion.
      Version Version
  }

  // Options is the old name of WriteOptions.
  //
  // Deprecated: use WriteOptions instead.
  type Options = WriteOptions

  func Write(out io.Writer, d *drawing.Drawing, opt *WriteOptions) error
  func WriteFile(path string, d *drawing.Drawing, opt *WriteOptions) error
  ```
  Release note: "dxf: Options is renamed WriteOptions, to pair with ReadOptions; Options remains as a deprecated alias." Route: add-only (type alias makes the signatures identical, nothing breaks). Recommended, even though the package is Experimental and could break freely. Keep `ReadOptions` as is (renaming it to `Options` to match pdf would be a real break for no gain).
- Not blocking: `SyntaxError` has no `Col`/cause (fine for line-oriented DXF); `ErrInvalid`/`ErrUnsupported` grouped and documented as a set; Read takes no ctx, which is right for bounded in-memory parsing (API.md "Context").

**doc/pdf (fix before stable)**
- `type UnsupportedFilterError struct{ Filter Name }` with value receiver `Error()` (filter.go:28-31), returned by value at ccitt.go:4, filter.go:290, filter.go:351. API.md "Errors": typed errors are returned as pointers; sibling typed errors (`*dxf.SyntaxError`, `*textenc.UnencodableError`) are pointers. Proposed:
  ```go
  // UnsupportedFilterError is returned, as a pointer, for a filter this package cannot decode.
  type UnsupportedFilterError struct{ Filter Name }

  func (e *UnsupportedFilterError) Error() string
  // returned as &UnsupportedFilterError{Filter: name}
  ```
  Release note: "pdf: UnsupportedFilterError is now returned as *UnsupportedFilterError; use errors.As with a *UnsupportedFilterError target." Route: breaking change listed in api-breaks.txt for v0.5.0 (recommended). A softer route exists: return a pointer but keep the value receiver and add `func (e UnsupportedFilterError) As(target any) bool` that also fills a value target, so existing `errors.As(err, &v)` with `var v UnsupportedFilterError` keeps working; only `err.(UnsupportedFilterError)` type switches break. Use that shim if apicompat must stay green before v0.5.0.
- Add-only, before calling it stable:
  - Export the defaults: `const DefaultMaxStreamSize = 512 << 20` and `const DefaultMaxDecodeTotal = 16 << 30` (now literals at reader.go:133-136). The negative MaxDecodeTotal = "no limit" sentinel stays as is (zero/nil meanings are kept forever); a negative MaxStreamSize silently means the default (`<= 0`, reader.go:133). Document that.
  - `Reader.Pages()` (page.go:138-141) drops the page-tree error that `Page(i)` returns (`r.pagesErr`) and returns the Reader's internal slice. Document both (aliasing per API.md "I/O"), or add `func (r *Reader) PagesErr() error`.
  - Doc inaccuracy: ErrImageFilter's doc (filter.go:23) says "Page.Images and Reader.Image decode those", but neither method exists.
  - Concurrency is stated for Reader and Writer only. Canvas, Font, Image, OutlineItem and Page need a line each (Canvas/OutlineItem: Writer's goroutine; Page: safe as its Reader, exported fields not to be changed).
  - Writer errors are sticky (writer.go:63, 99-113) and surface only at Close; NewWriter/Canvas docs do not say so. Add that sentence.
  - `Matrix.Invert` silently returns Identity for a singular matrix; documented, acceptable.
  - Minor inconsistency, not worth breaking: `Page.Size() (w, h float64)` vs `Canvas.Size() Size`; `Char.Dir` is a bare int with magic values (a typed `Dir` would be a break; leave it, document the constants).

**text/textenc (fix before stable)**
- Add an error accessor so the streaming fatal mode works:
  ```go
  // Err returns ErrDecode once a Decoder with Fatal set has met malformed
  // input, and nil otherwise. After an error, Decode returns dst unchanged.
  func (d *Decoder) Err() error
  ```
  Release note: "textenc: Decoder.Err reports a fatal decoding error in streaming use." Route: add-only (recommended). The breaking alternative, `func (d *Decoder) Decode(dst, src []byte, final bool) ([]byte, error)`, is cleaner but breaks every caller (web/html, net/sse, doc/rtf, doc/pdf and others import the package); not worth it.
- Doc gaps (doc-gate, add-only): the package comment (textenc.go:1-4) has no quick start, no list of main types and no concurrency rule (Encoding values are immutable and safe for concurrent use; a Decoder is for one goroutine). The exported `UTF8`, `UTF16LE`, `UTF16BE`, `Windows1252`, `Replacement` vars (textenc.go:30-36) should say "do not reassign" per API.md "Concurrency". The zero `Decoder{}` panics (nil handler, textenc.go:184); the doc says "Create one with Encoding.NewDecoder", which satisfies API.md, but name the panic. `ErrorMode` consts lack a group doc comment.
- `Lookup` returning nil (not an error) for unknown labels mirrors the WHATWG algorithm; keep.

### Print2CAD: fonts

Audited main as it stood on 2026-12-09 (before rv/fonts, merged 234515d, and PR #9 were considered). No non-internal package lives at font/ itself; font/shape/gen*.go are `//go:build ignore` generators, not API. All six packages have a package comment and at least one Example.

| Package | Verdict | Notes |
|---|---|---|
| font/sfnt | keep | Clean sentinel set, `%w` wrapping throughout. Gaps can be fixed add-only: the size-limit errors (glyf.go:68,71,128, the CFF operator cap) wrap only `ErrMalformed`, not an `ErrTooLarge`; "collection has no font %d" (sfnt.go:137, info.go:57,68) wraps no sentinel; `SubsetRenumbered` reports a caller's out-of-range glyph as `ErrMalformed` (subset.go:53), while `Subset` silently drops it (subset.go:27); the docs don't say whether `Collection` and `Outline` are concurrency-safe, or what `LoadGlyph` returns. |
| font/shape | keep | `NewFont(*sfnt.Font)`, `Shape(f, text, *Options)`, `Options{}` = defaults, safe for concurrent use. HarfBuzz budgets cut the output short without an error, by design (shape.go:195-199, 275-276), but only the README says so. Doc gaps: nil `opt` (handled at shape.go:250) and the truncation should be in the `Shape` godoc. `ClusterLevel int` with untyped consts is OK, but adding a typed version later would be breaking, so leave it. |
| font/sysfont | keep | Pure functions over plain values. `Scan` (sysfont.go:92) walks the filesystem with no ctx and returns no error, but it has hard bounds (64 levels, 100k entries per root, sysfont.go:115-120), like `filepath.WalkDir`. An add-only `ScanContext(ctx, dirs...)` is optional. The package doc should say the functions are safe for concurrent use. |
| font/woff | fix before stable | The limit is a positional `maxSize int`, not an Options struct, and the sentinel is `ErrTooBig`, where API.md and 15 sibling packages use `ErrTooLarge` (only image/gifanim also uses `ErrTooBig`). Both have add-only fixes. |
| font/color | keep | Limits are HarfBuzz's and documented, `*PaintOptions` nil = defaults, `Font` is safe for concurrent use, and the `color`/`image/color` name clash is documented with an alias. Note for the future: `Painter` (paint.go:18) is a big interface, so new paint ops must come as optional interfaces. Doc gap: the zero `Font` isn't usable and the doc doesn't say "use New". |
| font/outlinetext | stays experimental | Marked Experimental (doc.go:51-55); accuracy is checked on only one drawing. Otherwise it follows API.md (`New(*Options)` nil = defaults, `ErrTooLarge`, `RecognizeContext`). Before promoting it: `New(nil)` runs `sysfont.Scan()` with no ctx (recognize.go:216); `Glyph.Rune` is a `string`, so the name misleads; `Options.MaxCapH`/`MinCapH`/`TouchEps` lack `Default…` constants. |

**font/woff (fix before stable)**
- Sentinel naming: `ErrTooBig` (woff.go:28) → add `ErrTooLarge = ErrTooBig` in the same var block, holding the same value so `errors.Is` matches both names, and mark `ErrTooBig` `// Deprecated: use ErrTooLarge.` Release note: "woff: ErrTooLarge added (same value as ErrTooBig, now deprecated), matching the rest of radlib." Route: add-only. A rename isn't needed.
- Options pattern: `Decode(b []byte, maxSize int) ([]byte, error)` and `DecodeMetadata(b []byte, maxSize int) ([]byte, *Metadata, error)` (woff.go:49,55) put an optional limit in a positional parameter, and the second limit (declared data at most 100× the file size) can't be changed. Add:
  ```go
  // Options limit decoding. Nil or the zero value means the defaults.
  type Options struct {
      // MaxSize is the largest decoded font, in bytes. Zero means DefaultMaxSize.
      MaxSize int
  }
  func DecodeOptions(b []byte, opt *Options) ([]byte, *Metadata, error)
  ```
  Keep `Decode` as the short form (`maxSize <= 0` keeps meaning the default) and mark `DecodeMetadata` `// Deprecated: use DecodeOptions.` Release note: "woff: DecodeOptions(b, *Options) added; DecodeMetadata deprecated." Route: add-only (recommended). Changing `Decode`'s signature would break callers and gains too little to justify it.
- Doc gaps to fix in the same pass: `Metadata.Private` aliases the input `b` (woff.go:204,435), and `Metadata.XML` is bounded by `maxSize` separately from the font, so the total can reach about twice the limit (woff.go:191,421). Document both. The sentinels can be returned unwrapped, so state which ones `Decode` returns.

### Print2CAD and MentorSoft: images

Audited against API.md on main, 2026-12-09 (US Central). Read-only; no repo files changed.

The main thing that cuts across the area is limit errors. Of the decoders, only jpegmeta (`ErrTooLarge`) and gifanim (`ErrTooBig`) export the error they return when a limit is hit. apng, webp and avif return an unexported `errTooBig` (apng.go:33, webp.go:28, avif.go:42), so a caller cannot tell "over the limit" from "corrupt file". API.md "Limits and budgets" wants an error wrapping `ErrTooLarge`. Every fix below is add-only, and none needs a breaking change.

| Package | Verdict | Notes |
|---|---|---|
| image/exif | keep | Small and consistent with API.md. Doc gaps: `Tag.Raw` aliases the input (exif.go:222, 268). `Parse` returns partial tags and drops the error when some tags parsed (exif.go:133). Tags over the hidden limits (exif.go:95-100) are skipped without notice. |
| image/jpegmeta | fix before stable | The positional limit `DecodeMax(r, maxPixels)` does not match the sibling `Decoder{MaxPixels}` structs. Truncation returns a bare `io.ErrUnexpectedEOF` that does not match `ErrFormat`. All fixable add-only. |
| image/gfx | keep | Canvas and Surface are sound and documented (Surface concurrency is stated). Doc gaps: the zero `Surface` is unusable (zero transform, empty clip, surface.go:17) but its doc does not say "use NewSurface". The panics in `NewSurface`/`NewSurfaceFrom` (surface.go:52, 62) are not documented. `Surface.Tolerance` does not say that zero means `DefaultTolerance` (surface.go:23 vs 242). `Identity`/`Transparent` (geom.go:76, color.go:17) are mutable vars not marked "do not modify". `Canvas` (canvas.go:6) must not gain methods after v1, so new abilities (e.g. `SetAntialias`, Surface only) go in optional interfaces. |
| image/colorspace | keep | Value types and pure functions; follows the API.md error rules (`ErrSyntax` wrapped with `%w`, css.go:43). Minor gaps: no concurrency sentence (trivially safe). Error text quotes the whole input unbounded (css.go:43). The name differs from `gfx.ErrColorSyntax`, which is acceptable because they are different parsers. |
| image/apng | fix before stable | The limit error is unexported (apng.go:33, 310, 325). Add-only fix below. |
| image/webp | fix before stable | The limit error is unexported (webp.go:28, 136, 285; vp8.go:230; vp8l.go:346, 490). Add-only fix below. |
| image/avif | fix before stable | The limit error is unexported (avif.go:42). Add-only fix below. |
| image/gifanim | fix before stable | The sentinel is named `ErrTooBig` (gifanim.go:40), against `ErrTooLarge` elsewhere. `Decoder.MaxPixels` is `int64` while its siblings use `int`, and the field has no doc (gifanim.go:57). |
| image/anim | keep | Small shared model. Documents canvas ownership in `Compositor.Next`. Gap: no concurrency sentence on `Compositor` (one goroutine). |
| image/icc | keep | Concurrency is documented (`Profile`, `Transform`), with `ErrNotICC`/`ErrUnsupported` wrapped. Nit: the `Class*`/`Space*` signatures are mutable `var`s (from `sig()`) where constants would do. A const switch is source-compatible except for `&icc.SpaceRGB`, so leave it. |
| image/iptc | keep | Parse/Encode/Set API is consistent with exif and xmp. Gap: no aliasing or concurrency sentences. |
| image/xmp | keep | `Packet.Get(ns, name)` is a lookup in the `url.Values.Get` style, not a field getter, so acceptable. Has a depth limit (xmp.go:240). Gap: does not say whether a zero `Packet` (nil `Prefixes`) works with `Set`/`Marshal`. |
| image/meta | keep | Clean Read/Rewrite/Strip API with sentinels. Gaps: the 1 GiB input cap is hidden (meta.go:56, 68). Over the cap the input is silently truncated with no `ErrTooLarge`, which should be documented or made an error. `ErrTooLarge` means "block too large for the format", not an input limit, so its doc should say so. |
| image/qr | keep | Encode/Encoder/Decode and `ErrTooLong`/`ErrNotFound`/`ErrFormat` follow API.md. Decode is in-memory and needs no ctx. |
| image/sixel | keep | Lenient terminal decoder with no error return, which is acceptable. `maxSide <= 0` means the default. Nit: the default allows 10000×10000 RGBA (about 400 MB). Tightening it to an area limit is not a break. A `Decoder{MaxSide}` struct would match its siblings if ever wanted. |
| image/svg | stays experimental | Already marked (doc.go:24-30: 1,025 of 1,815 resvg tests). Before promotion, `Options.Load func(url string) ([]byte, error)` needs a context, because it fetches from the network: add `LoadContext func(ctx context.Context, url string) ([]byte, error)`. |

**image/jpegmeta (fix before stable)**
- `func DecodeMax(r io.Reader, maxPixels int) (image.Image, *Info, error)` (jpegmeta.go:198) → add the sibling shape:
  ```go
  // Decoder holds decoding options. The zero value is ready to use.
  type Decoder struct {
      // MaxPixels bounds width*height of the frame header. Zero means DefaultMaxPixels.
      MaxPixels int
  }
  func (d *Decoder) Decode(r io.Reader) (image.Image, *Info, error)
  func (d *Decoder) Parse(r io.Reader) (*Info, error)
  ```
  Release note: "jpegmeta: Decoder{MaxPixels} added, matching apng/webp/avif/gifanim; DecodeMax deprecated." Route: add-only (recommended). Mark `DecodeMax` `// Deprecated: use Decoder.Decode.`
- Errors on truncation (jpegmeta.go:79-115) are a bare `io.ErrUnexpectedEOF`. Return `fmt.Errorf("%w: %w", ErrFormat, io.ErrUnexpectedEOF)` so `errors.Is` matches both. This is a behaviour fix with no signature change; note it in PLAN.md.
- Document that `Decode` passes through image/jpeg's `jpeg.FormatError`/`UnsupportedError` and returns a non-nil `*Info` with them (jpegmeta.go:213-215). Today only the `ErrTooLarge` case documents this.
- Doc gap: extended XMP (packets over 64 KB, which `meta` handles) is not supported. Say so on `Info.XMP`.

**image/apng, image/webp, image/avif (fix before stable)**
- Export the limit sentinel in each package:
  ```go
  // ErrTooLarge reports an image or animation over Decoder.MaxPixels (or MaxTotalPixels).
  var ErrTooLarge = errors.New("webp: image too large") // likewise apng:, avif:
  ```
  Keep `errTooBig = ErrTooLarge` internally so existing return sites do not change. Release note: "apng, webp, avif: ErrTooLarge exported for limit failures." Route: add-only (recommended); no break.

**image/gifanim (fix before stable)**
- `var ErrTooBig` (gifanim.go:40) → add `var ErrTooLarge = errors.New("gifanim: image too large")` and set `ErrTooBig = ErrTooLarge // Deprecated: use ErrTooLarge.` Both are the same value, so existing `errors.Is(err, ErrTooBig)` checks keep working. Release note: "gifanim: ErrTooLarge added; ErrTooBig deprecated alias." Route: add-only (recommended).
- `Decoder.MaxPixels int64` (gifanim.go:57) differs from the `int` its siblings use. Changing it would break callers, and it is not worth doing. Keep `int64` and document the field ("Zero means DefaultMaxPixels; the canvas plus all frames together").
- Shape gap (add-only): siblings have `Decoder.Parse` and `Decoder.DecodeImage`, but gifanim has only `Decoder.DecodeAll` beside the package funcs. Add `func (d *Decoder) Decode(b []byte) (*image.NRGBA, *Info, error)` so the still path also honours `MaxPixels`.


## (b) MentorSoft packages

MentorSoft imports from PLAN.md "Package usage" (MentorSoft repo not read). doc/markdown, encoding/desktopentry, intl/*, unicode/* and sys/*; font/* and image/{gfx,colorspace} are in (a). The remaining intl/*, unicode/* and sys/* packages are included for area consistency.

### MentorSoft: markdown, desktop entries, intl and unicode

Audited 2026-12-09 (US Central) against API.md on main, using `go doc -all`, the source, and small probes run from a scratch module (repo untouched). Also run: 200k-rune pathological inputs (RLE/RLI runs, bracket pairs, QU SP* OP, mark runs, ATerm/Close/Sp, RI and ZWJ runs) through bidi, linebreak, segment, width and norm, and deep quotes, brackets, emphasis and links through markdown. All finished in under 0.3 s and scaled linearly.

**Area notes (no verdict change):**
- Every intl formatter takes `New(tag string, o Options)` with a **value** Options, not API.md's `opt *Options` with nil meaning defaults. Zero Options already means the ECMA-402 defaults, so nil would add nothing, and changing 8 signatures would not pay for itself. Recommendation: record this in API.md as an area-wide exception ("an ECMA-402 options bag is passed by value; the zero value is the JS defaults"). The `*int`/`*bool` "unset" fields (number, datetime, collate, duration) also mirror JS `undefined`. They are consistent across the area and acceptable under the same exception.
- `locale.ErrSyntax` comes back unwrapped from every intl `New`, so `errors.Is` works. The message does not name the bad tag (locale.go:165-307).
- Concurrency is documented only for number.Formatter (format.go:58), duration.Formatter (duration.go:108), collate.Collator (collate.go:55) and message.Formatter/Message. It is missing on datetime, list, reltime and displaynames Formatters (datetime uses internal mutexes and is likely safe, so say so), plural.Rules, locale.Tag, bidi.Result, linebreak.Breaker (one goroutine), markdown.Node and desktopentry.File/Group.
- Doc gate item 3 (runnable Examples) fails for intl/number, intl/plural, intl/list, intl/reltime, intl/collate and all five unicode/* packages. intl/datetime has only range examples.
- Unused exported enum types: `number.RoundingMode` + consts (decimal.go:146-159) and `collate.Strength`/`collate.CaseFirst`. No exported API accepts them, because Options takes strings. Document them as informational or give them `String()`; do not remove them.

| Package | Verdict | Notes |
|---|---|---|
| doc/markdown | keep | Parse never fails, and the tree walk is iterative (node.go:199), so deep nesting is safe. nil = GFM while `Options{}` = CommonMark is a documented divergence from "nil = zero". The `CommonMark`/`GFM` vars need "do not modify". Node has no concurrency note. No size limit on input, but parsing is linear (measured). |
| encoding/desktopentry | keep | Lines are capped at 1 MiB, but `bufio.ErrTooLong` comes back bare, without the "desktopentry:" prefix or a sentinel (desktopentry.go:96-97). Wrap it, add-only. `Group.Get` is a map-style lookup (like url.Values) and is fine. File/Group need a concurrency note. |
| intl/datetime | keep | ErrOption/ErrRange/ErrTimeZone are wrapped with %w (format.go:92, zone.go:63). Needs a concurrency note on Formatter and an Example for Format. |
| intl/locale | keep | API is fine. **Bug (fix in place, not an API change):** `SetKeyword` writes into a backing array that copies share (locale.go:398, 404). After `b := a; b.SetKeyword("ca","buddhist")`, `a` also changes (verified). It should copy on write. The removal sentinel `"-"` (locale.go:392) could get an add-only `DeleteKeyword`. The zero `Tag{}` prints "und", which is undocumented. |
| intl/number | keep | Decimal strings are bounded (exponent ±1e8, 1e6 digits, decimal.go:84-109). `FormatString` errors wrap the unexported `errDecimal` (decimal.go:61, format.go:385), so callers cannot match them. Export it, add-only, e.g. `ErrDecimal`. `RoundingMode` is an unused export (see area notes). No Example. |
| intl/plural | fix before stable | `Cardinal`/`Ordinal` return a shared, package-cached `*Rules` whose exported `Samples` map is mutable global state. A caller's write changes the result for every later caller (verified) and races. |
| unicode/bidi | keep | Unicode 18 conformance passes and the pathological probes are linear. Result needs a concurrency or immutability note. `Level(i)` out of range behaviour is undocumented. No Example. |
| unicode/linebreak | keep | `Class(r) string` vs bidi's `LookupClass(r) Class` is a naming inconsistency, but both are acceptable. Breaker needs "use from one goroutine". No Example. |
| unicode/norm | keep | Mark-run sorting is guarded against quadratic time (norm.go:274-288, TestLongMarkRuns). Byte/string method pairs mirror x/text rather than the siblings' generic `Text`; acceptable. No Example. |
| unicode/segment | keep | The SB8 lookahead linearity is tested (segment_test.go:165). No Example. |
| unicode/width | keep | Thoroughly documented. No Example. |
| intl/collate | fix before stable | `var DefaultLocale = "en-US"` (collate.go:64) is mutable package-level state that changes every later `New` (collate.go:161), against API.md "Concurrency". The rule parser has depth and size limits (parser.go:15, builder.go:118, 555). |
| intl/displaynames | keep | ErrCode/ErrOption are wrapped (displaynames.go:71, 92). Needs a concurrency note and Examples, which exist. |
| intl/duration | keep | Errors and concurrency are documented. Its internal panic on invalid built options (duration.go:307) is a programmer-error panic and is fine. |
| intl/list | keep | No `ErrOption`, unlike every sibling: errors are plain `fmt.Errorf` (list.go:67, 74). Add `var ErrOption` and wrap, add-only. Needs a concurrency note and an Example. |
| intl/reltime | keep | Same as list: unwrapped option and unit errors (reltime.go:58, 65, 98, 101). Add `ErrOption` (and fold the unit and value errors into it or an `ErrValue`), add-only. Needs a concurrency note and an Example. |
| intl/message | fix before stable | Uses functional options (`New(tag, opts ...Option)`), which API.md forbids and which differs from its intl siblings. Several errors lack the package prefix and a sentinel. The doc wrongly claims the parsed form is cached. Its caches grow without bound. |

**intl/plural (fix before stable)**
- `Rules.Samples map[Category]string` (plural.go:287) lives on rules shared through the package cache (plural.go:333-363, 435-450). Route: add-only, which I recommend. Document `Samples` as "shared; must not be modified" and add the accessor below, then mark the field `// Deprecated: use Rules.Sample`. At v1, unexport the field.
  ```go
  // Sample returns the CLDR sample string of category c ("@integer 1, ..."), or "".
  func (r *Rules) Sample(c Category) string
  ```
  Release note: "plural.Rules.Samples is shared and read-only; use Rules.Sample."
- Document what `Cardinal`/`Ordinal` return for an unknown or malformed locale: an other-only rule set (plural.go:440). Siblings return an error, so the silent fallback must at least be stated. Doc only.

**intl/collate (fix before stable)**
- `var DefaultLocale = "en-US"` → `const DefaultLocale = "en-US"`. Release note: "collate.DefaultLocale is now a constant; the fallback locale can no longer be changed globally." This is a breaking change only for code that assigns to it. Add-only route, which I recommend for now: add "must not be modified" to its doc, and if a per-collator fallback is wanted, add `Options.DefaultLocale string` ("empty means en-US"). Make it a const at v1.
- `CaseFirst` and `Strength` are exported types that no API accepts (see area notes). Doc only.

**intl/message (fix before stable)**
- `func New(tag string, opts ...Option) (*Formatter, error)` (format.go:62) with `type Option func(*Formatter)` and `Lenient()` (format.go:55-59). Route: add-only, which I recommend, because `New("en")` keeps compiling and stays the common call:
  ```go
  // Options configure a Formatter. The zero value formats strictly.
  type Options struct {
      // Lenient makes a missing or mistyped argument appear in the output
      // as {name} instead of an error, as ICU does.
      Lenient bool
  }
  func NewWith(tag string, o Options) (*Formatter, error)
  ```
  Mark `Option` and `Lenient` with `// Deprecated: use NewWith(tag, Options{Lenient: true})`. At v1, `New(tag string)` drops the variadic. Release note: "message.NewWith takes an Options struct; the Option/Lenient functional options are deprecated."
- Errors: the style and skeleton errors have no "message:" prefix and no sentinel (style.go:28, 39, 222-229, 260, 315, 338), and catalog errors start with the locale tag instead of the package (catalog.go:56, 79, 93). Add `var ErrUnsupported = errors.New("message: unsupported style")`, wrap these errors with it, and prefix them with "message:". Add-only; the message text changes.
- Docs: doc.go:15 says a Formatter "caches the parsed form", but `Format` re-parses on every call (format.go:83-88). Fix the doc, or cache with a bound.
- Limits: the per-Formatter caches of number and date formatters are keyed by style, skeleton and zone strings, with no bound (format.go:109-148). A long-lived Formatter fed translator-supplied or untrusted patterns grows without limit. Cap the caches, for example at 256 entries, falling back to an uncached formatter after that. This is not an API change.
- Concurrency: `Catalog` (which holds an RWMutex, catalog.go:25) and `Printer` have no concurrency statement.

### MentorSoft: system

Audited main at 8873d16, 2026-12-09 5:32 AM CST. I ran `go doc -all` under GOOS=linux, darwin and windows for every sys/* package, and file:line references point into sys/. In-flight branches (fix/win32-call-escape, merged 6bc168f; au/sys-ffi-objc, merged as au/sys-ffi-objc-3, 82477e4; rv/mentorsoft-sys, merged e328c6d) were not looked at.

**Exported API by GOOS:**
- These packages expose the same names on every OS, with stubs where a backend is missing: assoc, autostart, dbus, dirs, fswatch, hotkey, idle, keyring, netmon, notify, power, serial and tray.
  - The stubs return ErrUnsupported or ErrUnavailable. The one exception is `power.Read`, which returns `Status{Percent: -1}, nil` on Windows (power/other.go:8).
  - Two types differ only in how they are declared: hotkey `Binding` and `Manager`, and `tray.Tray`.
- These packages change their exported API by GOOS:
  - **sys/ffi** and **sys/objc** are darwin-only. Elsewhere they are empty, and ffi even has no package doc, because ffi/doc.go only points to ffi_darwin.go.
  - **sys/portal** is empty on non-unix (portal/portal_other.go). This is unlike its siblings assoc, notify and tray, which stub.
  - **sys/memfd** has *no buildable files* off Linux (`go doc` fails), so a cross-platform import does not build.
  - **sys/win32** defines types and constants everywhere but functions only on Windows (793 vs 1287 doc lines).

**Area-wide notes (no breaking change recommended):**
- *Options style.* hotkey, tray, notify and portal take Options by value. keyring, fswatch and serial take `*Options` with nil meaning defaults. A zero value already means the defaults, so switching to pointers is not worth the break; new APIs should use `*Options`.
- *Context on constructors.* keyring.Open, netmon.New and hotkey.Register take ctx. dbus.Dial/SessionClient, portal.Open, notify.New and tray.New do not, and use internal timeouts or `context.Background()` (notify/freedesktop.go:74, tray/sni.go:68, portal/portal.go:96).
- *"Not supported" sentinels.* Only serial wraps `errors.ErrUnsupported` (serial/serial.go:100). The ErrUnsupported in assoc, autostart, idle and power should wrap it too (add-only). The names are also split between ErrUnsupported and ErrUnavailable across the packages.
- *D-Bus error types.* There are three of them, `dbus.CallError`, `portal.Error` and `keyring.Error`. Neither `portal.Error` nor `keyring.Error` unwraps to `*dbus.CallError`, so `dbus.NoService` and `errors.As` do not work across packages. Fix by adding `Unwrap` (add-only).
- *Concurrency docs.* There is no concurrency statement for dirs.Dirs/App, hotkey.Manager, netmon.Monitor, fswatch.Watcher, memfd.File, or the function-only packages assoc, autostart, idle and power.
- *Status sections.* Only win32 and serial carry `# Status`. The README (line 999) says portal, notify, tray, hotkey, power, netmon and idle have run only against fake services, and their macOS backends have never run on a Mac. Under API.md these are experimental and need a Status section.

| Package | Verdict | Notes |
|---|---|---|
| sys/assoc | fix before stable | Register/Unregister run external tools (up to 20 s each) without ctx, unlike sibling autostart.Enable(ctx) and its own Open(ctx) |
| sys/dbus | fix before stable | `Conn.Close()` returns no error (not io.Closer); dialling takes no ctx; limits and ErrTooLarge are unexported |
| sys/dirs | keep | Good. Gaps: `New` has 5 positional args and can't grow (add-only `Env` struct later); exported `var Folders` (dirs/user.go:24) is read internally at user.go:53, so changing it changes behaviour (document "do not modify"); zero `App` panics; no concurrency doc |
| sys/ffi | stays experimental | Low-level darwin-only binding. Process-global stub state (stub_darwin.go:90). `Call` panics on error (ffi_darwin.go:164) without saying so. RTLD_* names mirror C (fine). No package doc off darwin |
| sys/memfd | keep | Small and correct. Add a tag-free doc.go so it builds and documents itself off Linux. `Open` returns a raw fd despite the os.Open-like name. Flags are untyped. File fields and concurrency are undocumented |
| sys/objc | stays experimental | darwin-only. `Send`/`AddArgs` panic on unsupported args and before `Load` (objc_darwin.go:96,191,205); fine for a binding, but it needs a Status section and a doc of the panics. Only live smoke tests |
| sys/portal | fix before stable | `Open` takes no ctx and drops the dbus error (`%v`, portal.go:81); `Error` doesn't unwrap; untyped Inhibit flags; empty package off unix; tested only against a fake portal |
| sys/serial | stays experimental | Marked Experimental: macOS backend never run, Linux only against ptys. API is exemplary (`Open(name, *Options)`, nil = defaults, sentinels wrap stdlib) |
| sys/win32 | stays experimental | Marked Experimental: run only under Wine. Mirrors Win32 names (allowed protocol-binding exception). Typed errors `DLLError` (Unwrap), `DialogError`, `ShellError`, `HRESULT` |
| sys/autostart | keep | Enable/Disable take ctx; `Enabled(id)` only reads files. ErrUnsupported should wrap errors.ErrUnsupported (add-only) |
| sys/fswatch | keep | `New(*Options)` with nil = defaults; tested with inotify, polling and macOS kqueue. Exported `Events`/`Errors` channel fields mirror fsnotify. Watcher concurrency is undocumented |
| sys/hotkey | stays experimental | Fake portal only; Carbon path never run on a Mac. `HandleEvent(uintptr)` is a darwin-only escape hatch; Manager concurrency is undocumented |
| sys/idle | stays experimental | Fake services only; macOS never run. API is fine (ctx everywhere, Watch closes on ctx) |
| sys/keyring | keep | `Open(ctx, *Options)`; live against gnome-keyring 46 and the macOS login keychain; documented concurrency. `Error` should get `Unwrap` (add-only) |
| sys/netmon | stays experimental | Fake NetworkManager/portal only. `New(ctx)`: "ctx bounds only the setup" is OK, and it has Close. Monitor concurrency is undocumented |
| sys/notify | stays experimental | Fake server only; macOS never run. `New(Options)` takes no ctx (internal 5 s, notify/freedesktop.go:74) |
| sys/power | stays experimental | Fake logind only; macOS never run. Windows `Read` returns an empty status with nil error rather than ErrUnsupported (power/other.go:8), unlike idle. Percent -1 means "no battery" (a sentinel) |
| sys/tray | stays experimental | Fake watcher/host only; macOS never run. `New(Options)` takes no ctx (internal 5 s, tray/sni.go:68). Thread rule differs by OS (documented) |

**sys/assoc (fix before stable)**
- The problem: `Register(app App, t Types) error` (assoc/xdg.go:30) and `Unregister(app App) error` (xdg.go:66) take no ctx. They call `refresh` (xdg.go:216), which runs update-desktop-database and update-mime-database with a hard-coded 20 s timeout each from `context.Background()` (xdg.go:219). That breaks API.md "Context", and is inconsistent with `assoc.Open(ctx, ...)` and `autostart.Enable(ctx, ...)`.
- Proposed signatures:
  ```go
  func RegisterContext(ctx context.Context, app App, t Types) error
  func UnregisterContext(ctx context.Context, app App) error
  ```
  The old `Register`/`Unregister` become `// Deprecated: use RegisterContext` wrappers over `context.Background()`.
- Release note: "assoc: RegisterContext and UnregisterContext take a context that bounds the desktop-cache refresh; Register and Unregister are deprecated."
- Route: add-only (recommended, as the policy requires). A breaking `Register(ctx, app, t)` is the cleaner v1 shape, but only if v1 is allowed to break.
- Also (add-only): wrap `errors.ErrUnsupported` in `ErrUnsupported` (assoc.go:79). Document that `Default` returns `""` with a nil error when there is no handler, on every OS (the darwin doc omits it). Add a concurrency statement for `Receiver` (main thread on macOS?).

**sys/dbus (fix before stable)**
- `Conn.Close()` (dbus/dbus.go:177) returns nothing, so `*Conn` is not an `io.Closer`. That goes against API.md "Types holding resources implement io.Closer", and against sibling `Client.Close() error`.
  - Proposed signature: `func (c *Conn) Close() error`.
  - Release note: "dbus: Conn.Close now returns an error, so *Conn implements io.Closer."
  - Route: breaking, but cheap. Plain `c.Close()` and `defer c.Close()` still compile. Only method values used as a `func()`, and interfaces declaring `Close()`, break. No add-only route exists for a method signature. Recommended before v1.
- Connecting takes no ctx: `Dial`, `DialAddr`, `DialSystem`, `SessionClient` and `SystemClient`. They are bounded by a fixed 2 s (dbus.go:119-122), which callers cannot shorten or cancel.
  - Proposed signatures:
    ```go
    func DialContext(ctx context.Context, network, addr string) (*Conn, error)
    func SessionClientContext(ctx context.Context) (*Client, error)
    func SystemClientContext(ctx context.Context) (*Client, error)
    ```
  - Route: add-only (recommended). Keep the old functions as the 2 s defaults; they need not be deprecated.
- The limits are unexported and have no sentinel: `maxMessage` is 1 MB (dbus.go:398, "message too big" at :416), `maxDepth` is 64 (value.go:45), and `maxQueued` is 64 MB (client.go:315, a mutable package var).
  - Proposed: `const MaxMessageSize = 1 << 20`, `const MaxDepth = 64`, and `var ErrTooLarge = errors.New("dbus: message too large")`, wrapped by the read-path errors.
  - Route: add-only.
- Doc fixes:
  - The `Conn` doc says "a connection to the session bus" (dbus.go:41), but it is also used for the system bus.
  - The `ErrName*` constants are strings, not errors. Document that they are compared with `CallError.Name`.
  - The message-type constant `Error = 3` reads like an error identifier; document it next to `MethodCall`/`Signal`.

**sys/portal (fix before stable)**
- `Open() (*Portal, error)` (portal/portal.go:78) has two problems:
  - It takes no ctx, and subscribes with `context.Background()` (portal.go:96).
  - It wraps the dbus error with `%v` (portal.go:81), so callers cannot `errors.As` the cause.
  - Proposed signature: `func OpenContext(ctx context.Context) (*Portal, error)`. Change `Open` to wrap both errors (`fmt.Errorf("%w: %w", ErrUnavailable, err)`, a bug fix).
  - Release note: "portal: OpenContext takes a context for connecting; Open's error now unwraps to the D-Bus error."
  - Route: add-only (recommended).
- `portal.Error` (portal.go:48) copies `dbus.CallError`'s fields and drops the original, so `dbus.NoService(err)` fails on portal errors.
  - Proposed: add `func (e *Error) Unwrap() error` (returning the `*dbus.CallError`).
  - Route: add-only.
  - Related: `OpenURI`'s file-URI refusal is returned as a made-up D-Bus name, `"radlib.portal.FileURI"` (openuri.go:20). Return a plain package error instead (a bug fix).
- `Inhibit(ctx, parent string, flags uint32, reason string)` (inhibit.go:22) uses untyped constants (inhibit.go:13). Its sibling `power.Inhibit` takes a typed `power.Inhibition`.
  - Proposed: `type InhibitFlags uint32`, with the constants typed `InhibitFlags`, and `func (p *Portal) Inhibit(ctx context.Context, parent string, flags InhibitFlags, reason string) (release func(), err error)`.
  - Release note: "portal: Inhibit flags have type InhibitFlags."
  - Route: breaking only for callers passing a `uint32` variable (constants still compile). Recommend doing it before v1, or else leaving it as is. There is no add-only route short of a new method name.
- Non-unix: the package is empty (portal_other.go), so every importer must use build tags. Siblings assoc, notify and tray stub instead.
  - Proposed: add portal_other.go stubs (`Open` returning `ErrUnavailable` and the same types).
  - Route: add-only (recommended, for MentorSoft's cross-platform builds).
- Not breaking, notes only:
  - `FileOptions.Filter` (filechooser.go:71) uses -1 as a sentinel for "portal's choice", because zero means the first filter. API.md says to use a flag, but zero's meaning must stay. Document it, and if needed later add `PortalFilter bool`.
  - `Watch` returns only `stop`, while `WatchNetwork` and `WatchPowerSaver` (inhibit.go:91) return `(stop, err)`. Document why.
  - `NetworkStatus.Connectivity` is a raw uint32, where netmon has a typed `Connectivity`.
  - Add a `# Status` section: the package has been tested only against a fake portal (README:1114).

## (c) Everything else

Grouped by area. Networking (net/*) is last.

Audited 2026-12-09 5:36 AM US Central against API.md, read-only, on a checkout of main at 6bc168f (plus the api-review notes only). compress/zstd was audited on main. The add-only branch be/fix-zstd-window (8f06caf, fd66732, b6365e2), merged since as 4c912e3, is described under zstd below. Line numbers refer to main.

### Apps, archives and storage

| Package | Verdict | Notes |
|---|---|---|
| app/build | stays experimental | Already marked Experimental (doc.go:140-145): new in Dec 2026, Publish tested only against a fake Gitea/Forgejo server, watch mode not built. Pointer options and sentinels (ErrUsage, ErrUnknownStep, ErrCycle, *StepError) already follow API.md, and the package states its concurrency rule. |
| app/instance | keep | `Lock(id, *Options)` with nil meaning defaults; ErrRunning/ErrNotRunning work with errors.Is; `Call`/`Send` take ctx first. Gaps that don't block: `Start` (instance.go:325) has no ctx and a fixed 30 s timeout, which is fine for a launch-time helper (Lock+Send is the ctx route). `Call`/`Send` put `o *Options` before `m Message` (instance.go:278, 317), but API.md puts options last; not worth a break. The Instance doc doesn't say how it may be used across goroutines or mention the listener goroutine that Close stops. |
| app/pack | keep | Uses a config-struct value (`App`), and `*AppImageOptions`/`*FlatpakOptions` where nil means defaults. No network, so no ctx needed. Doc gaps: the `App` doc still says "describes a macOS application bundle" (bundle.go:17) although App also covers Linux. `FlatpakPermissions` (linux.go:411) is an exported slice, and API.md wants such values documented as "do not modify; copy". |
| app/update | keep | `Updater` is a zero-config struct like http.Client. Check, Download and Install take ctx. Sentinels are grouped. Downloads are bounded by the signed Size (install.go:118, 255) and the manifest by MaxManifest. Doc gaps: no concurrency statement for Updater or Release. Patch formats are untyped string constants, which is acceptable. |
| archive/extract | fix before stable | When Options is zero, nothing limits size or file count (extract.go:42-43), so the default is not bounded for untrusted input, which is what this package is for. API.md "Limits and budgets" requires a bounded default. |
| archive/sevenzip | fix before stable | No way to bound decoder memory. A PPMd folder's props can ask for about 4 GiB, which ppmd allocates up front (ppmd/model.go:128) inside File.Open (reader.go:458), or inside NewReader for a PPMd-packed header. `NewReader(ra, size, password string)` (reader.go:118) leaves no room for limits. Otherwise sound: ErrFormat/ErrChecksum/ErrPassword/ErrNeedPass, header counts bounded (header.go:117), AES rounds capped (coders.go:85). |
| archive/squashfs | keep | Writes only. `Write(w, fsys, *Options)` with nil meaning defaults, and the zero Compression means Zstd. Nothing reads untrusted input. No exported errors, which is fine for a writer. Doc gap: no concurrency statement. |
| archive/zipx | keep | Extends archive/zip through its own registration hooks, as API.md asks. `Open(f, password)` checks the CRC and the AES MAC. PPMd memory is capped by ZIP's MiB field. Minor: method constants are spelled `BZIP2`, `XZ`, `PPMd` (zipx.go:35), while siblings use `sevenzip.BZip2` and `extract.Bzip2`. That is three spellings for one thing; add aliases only if they are wanted. |
| storage/kv | keep | `Open(path, *Options)` where nil means defaults (db.go:124). Sentinels are documented with "test with errors.Is", and corruption has a `*CorruptError` type. Concurrency is stated for DB and Tx. Not blocking, and fixable add-only: there is no `ErrCorrupt` sentinel for CorruptError to match through `Is`; errors from os.OpenFile/flock in Open are returned without the "kv:" prefix; the zero `DB` doesn't say "use Open". |

**archive/extract (fix before stable)**
- Make the default bounded, with a flag (not a -1 sentinel) for "no limit":
  ```go
  const (
      DefaultMaxBytes = 16 << 30  // 16 GiB written in total (value to be decided)
      DefaultMaxFiles = 1_000_000 // entries (value to be decided)
  )
  type Options struct {
      Password  string
      MaxBytes  int64 // total bytes written; 0 means DefaultMaxBytes
      MaxFiles  int   // entries; 0 means DefaultMaxFiles
      NoLimits  bool  // ignore MaxBytes and MaxFiles (trusted archives only)
      Overwrite bool
      Symlinks  bool
      OnEntry   func(name string, mode fs.FileMode) bool
  }
  ```
  Release note: "extract: zero MaxBytes/MaxFiles now mean DefaultMaxBytes/DefaultMaxFiles instead of no limit; set NoLimits for the old behaviour." Route: no signature change; the zero value changes meaning. API.md permits this ("tightening a default limit for safety is not a breaking change"), but it collides with "zero values keep their meaning forever". Recommendation: do it now, in v0.5.0, before strict semver starts. Adding only NoLimits would not fix the unsafe default.
- Not blocking: the function named `Reader` (extract.go:162) reads like a type name. Leave it.

**archive/sevenzip (fix before stable)**
- Add reader options with a memory limit. Keep NewReader/OpenReader as the password convenience:
  ```go
  // DefaultMaxMemory is the most decoder memory one folder may ask for by default.
  const DefaultMaxMemory = 1 << 30

  var ErrTooLarge = errors.New("sevenzip: archive exceeds a decoder limit")

  type ReaderOptions struct {
      Password string
      // MaxMemory caps the memory a coder allocates up front (PPMd model
      // memory; LZMA/LZMA2 dictionaries grow with output and are charged
      // as they grow). 0 means DefaultMaxMemory.
      MaxMemory int64
  }

  func NewReaderOptions(ra io.ReaderAt, size int64, opt *ReaderOptions) (*Reader, error)
  func OpenReaderOptions(path string, opt *ReaderOptions) (*Reader, error)
  ```
  NewReader applies DefaultMaxMemory too, which tightens a limit and is allowed. Release note: "sevenzip: PPMd folders over 1 GiB of model memory are refused with ErrTooLarge by default; NewReaderOptions sets the limit." Route: add-only (recommended).
- Doc gaps: no concurrency statement for Reader (can File.Open run concurrently?) or Writer.

### Compression and hashing

The compress/* readers and writers don't share one shape. Writers mostly agree: `NewWriter(w, *WriterOptions) (*Writer, error)` in brotli, lz4, lzma, xz and zstd. bzip2 takes `level int`, ppmd takes `WriterOptions` by value, and snappy has no options and returns no error (its format has nothing to set). Readers come in four shapes:

- returns an interface, no error: `brotli.NewReader(r) io.ReadCloser`, `zstd.NewReader(r) io.ReadCloser`;
- returns a concrete type, no error: `deflate64` (has Close, Reset(r, dict) and WriteTo), `lz4` and `snappy` (Reset, but no Close);
- reads the header eagerly and returns an error: `lzma`, `xz`;
- takes positional format parameters: `ppmd`, `bcj`.

Errors: ErrCorrupt is the common name everywhere except bcj (`ErrKind`). xz has `ErrFormat` and `ErrChecksum`, and zstd has `ErrChecksum`, but the checksum errors in lz4 and snappy are unexported (lz4/frame.go:23, snappy/frame.go:21). Several "not this format" or "too large" errors are bare `errors.New` values that callers can't branch on. No decoder except snappy (`DecodeLimit`) bounds output size: `Decode([]byte)` returns everything. README.md:935-940 records this as a known gap, but it is still short of API.md "Limits and budgets". The fix for that is add-only and can be shared: one `ReaderOptions` shape per package, plus `DecodeOptions(src, *ReaderOptions)` with a `MaxSize` field, a `DefaultMaxSize` constant and an `ErrTooLarge` sentinel. The zstd branch already does this for the window, so it is the model to follow; add `MaxSize` to it before it merges. Most packages don't state a concurrency rule (only bzip2 mentions goroutines).

| Package | Verdict | Notes |
|---|---|---|
| compress/bcj | keep | A filter primitive: `NewReader(r, kind, start)` and `NewWriter(...)` return io interfaces. Those are required format parameters, not options, so this is fine. ErrKind is a sentinel. Minor: `New(kind, start, encode bool)` uses a bool for direction, and the zero `Converter`/`Delta` doesn't say "use New". |
| compress/brotli | fix before stable | `NewReader` returns `io.ReadCloser` (brotli.go:30) backed by an io.Pipe and a goroutine (brotli.go:31-36). The goroutine is undocumented and leaks if the caller neither drains nor closes. Returning an interface also means Reset can never be added without a break. Encoder side is fine. |
| compress/bsdiff | keep | `Diff`, `Patch` and `NewSize` work on []byte as documented. ErrCorrupt wraps its cause (bsdiff.go:152). Patch output grows only as data arrives, and NewSize lets a caller check the size up front. Minor: the parameter name `new` shadows the builtin. |
| compress/bzip2 | fix before stable | `NewWriter(w, level int)` (bzip2.go:106) and `Encode(src) []byte` (bzip2.go:117) take no options struct and Encode returns no error, unlike every sibling writer. |
| compress/deflate64 | fix before stable | Errors don't work with errors.Is. Six corruption errors (inflate.go:22-27, such as `errDistanceTooFar` and `errBadBlockType`) are separate `errors.New` values, so `errors.Is(err, ErrCorrupt)` is false for most corrupt streams. `ErrUnexpectedEOF` (inflate.go:21) is a parallel sentinel; siblings return `io.ErrUnexpectedEOF`. |
| compress/lz4 | keep | Pointer WriterOptions, zero means lz4 defaults, concrete Reader with Reset and WriteTo. Add-only fixes: export `ErrChecksum` (frame.go:23, as xz and zstd do), and wrap the unknown-magic error (frame.go:256) in ErrCorrupt or a new ErrFormat. The zero `Reader`/`Writer` doesn't say "use New". |
| compress/lzma | keep | Pointer WriterOptions with a documented zero value. The dictionary grows with output, so a hostile header costs nothing up front. The `SetLCLPPB` flag follows API.md's zero-is-a-choice rule. Naming warts not worth breaking: `NewReader2`, `NewWriter2`, `DictSize2` and `DictSize2Byte` use "2" to mean LZMA2, and `NewRawWriter(w, opt, eos bool)` takes a positional bool that could have been an option field. |
| compress/ppmd | fix before stable | Writers take `WriterOptions`/`WriterIOptions` by value (encode.go:212, 262; codec8.go:507, 550), against API.md and every sibling. `WriterI` exposes mutable `Order`, `MemSize` and `Restore` fields (codec8.go:501-503), where Writer has a `Props()` method. Readers allocate memSize up front, up to about 4 GiB (model.go:128, model8.go:100). That is documented, but callers must bound it (see sevenzip). |
| compress/snappy | keep | `Decode(dst, src)` and `Encode(dst, src)` mirror golang/snappy (the well-known-API exception). `DecodeLimit` and `ErrTooLarge` exist. Add-only: export `ErrChecksum` (frame.go:21, the same as the lz4 fix). |
| compress/xz | fix before stable | `SeekableReader` embeds `*seekable.Reader` from an internal package (seek.go:17). Its Read, ReadAt, Seek, Close, Size and Segments methods are promoted but undocumented in godoc, and the embedded exported field `Reader` is permanent API with an internal type. Everything else is good: ErrFormat/ErrCorrupt/ErrChecksum, and the `NoCheck` flag beside `Check` (API.md's zero-as-choice pattern). |
| compress/zstd | fix before stable | Three problems. NewReader returns an interface, as in brotli (zstd.go:34, 41). SeekableReader embeds an internal type, as in xz (seekable.go:138). Some errors can't be branched on: window too large (zstd.go:330), frame too large (zstd.go:362) and invalid magic (zstd.go:305) are bare errors. The branch be/fix-zstd-window (merged, 4c912e3) is add-only and fixes the window errors and adds limits. |
| hash/xxhash | keep | Implements hash.Hash32/Hash64/Hash and has one-shot Sum*. Nothing to bound. Gap to fix without a break: a zero `Digest32/64/3/128` silently hashes wrong (New64 seeds v1-v4 in Reset, xxhash.go:232-236). Either make the zero value lazily equal to seed 0, or document "use New64". No concurrency statement. |

**compress/brotli (fix before stable)**
- `func NewReader(r io.Reader) io.ReadCloser` becomes:
  ```go
  // Reader decompresses a Brotli stream. Use NewReader; use from one goroutine.
  type Reader struct{ /* unexported */ }
  func NewReader(r io.Reader) *Reader
  func (z *Reader) Read(p []byte) (int, error)
  func (z *Reader) Close() error
  ```
  Release note: "brotli.NewReader returns *Reader (still an io.ReadCloser)." Route: change the signature in v0.5.0 (recommended). Every in-repo caller compiles unchanged (font/woff/woff.go:480), because *Reader satisfies io.ReadCloser. An add-only alternative (`NewDecoder` returning *Reader, deprecating NewReader) would leave a permanent second name, which this break doesn't pay for. Also document the goroutine, or better, decode without one.

**compress/bzip2 (fix before stable)**
- New signatures:
  ```go
  type WriterOptions struct {
      // Level is 1 to 9, the block size in units of 100,000 bytes; 0 means 9.
      Level int
  }
  func NewWriter(w io.Writer, opt *WriterOptions) (*Writer, error)
  func Encode(src []byte, opt *WriterOptions) ([]byte, error)
  ```
  Release note: "bzip2: NewWriter and Encode take *WriterOptions (nil = level 9); Encode returns an error." Route: break in v0.5.0 (recommended). There is one in-repo caller (archive/sevenzip/writer.go:419), and an add-only `NewWriterOptions`/`EncodeOptions` pair would make bzip2 the only package with those names. If the break is refused, use the add-only pair and deprecate the old functions.

**compress/deflate64 (fix before stable)**
- No signature change; this is a bug fix in the error contract. Make the six `err*` corruption values wrap ErrCorrupt (for example `fmt.Errorf("%w: distance too far back", ErrCorrupt)`, giving the message "deflate64: corrupt stream: distance too far back"). Make `ErrUnexpectedEOF` match `io.ErrUnexpectedEOF` as well, through a small error type with `Is`, so it lines up with every sibling. Release note: "deflate64: all corrupt-stream errors match ErrCorrupt; ErrUnexpectedEOF also matches io.ErrUnexpectedEOF." Route: non-breaking (recommended).

**compress/ppmd (fix before stable)**
- New signatures:
  ```go
  func NewWriter(w io.Writer, opt *WriterOptions) (*Writer, error)          // nil = level 5
  func Encode(src []byte, opt *WriterOptions) (out, props []byte, err error)
  func NewWriterI(w io.Writer, opt *WriterIOptions) (*WriterI, error)       // nil = level 5
  func EncodeI(src []byte, opt *WriterIOptions) ([]byte, error)

  // WriterI: the Order, MemSize and Restore fields become a method.
  func (z *WriterI) Params() (order int, memSize uint32, restore int)
  ```
  Release note: "ppmd: writer options are passed by pointer (nil = defaults); WriterI's Order/MemSize/Restore fields are replaced by Params()." Route: break in v0.5.0 (recommended). The changes are mechanical (`&`), and there are two in-repo callers (archive/sevenzip/writer.go:408, archive/zipx/zipx.go:131). The positional reader parameters (order, memSize, restore, size) are format parameters and stay. Readers allocate memSize up front, so the doc should name the bound callers are expected to apply.

**compress/xz (fix before stable)**
- `type SeekableReader struct{ *seekable.Reader }` (seek.go:17) becomes an unexported field with documented methods:
  ```go
  type SeekableReader struct{ r *seekable.Reader }
  func (z *SeekableReader) Read(p []byte) (int, error)
  func (z *SeekableReader) ReadAt(p []byte, off int64) (int, error) // calls are serialized
  func (z *SeekableReader) Seek(offset int64, whence int) (int64, error)
  func (z *SeekableReader) Close() error
  func (z *SeekableReader) Size() int64      // uncompressed bytes
  func (z *SeekableReader) Segments() int    // blocks
  ```
  Release note: "xz/zstd: SeekableReader no longer exposes its embedded internal field; its methods are unchanged and now documented." Route: break; an exported field can't be hidden add-only. Only code that names `.Reader` breaks, and that field has an internal type.

**compress/zstd (fix before stable)**
- Return a concrete reader, as for brotli:
  ```go
  type Reader struct{ /* unexported */ }
  func NewReader(r io.Reader) *Reader
  func NewReaderDict(r io.Reader, dicts ...*Dict) *Reader
  func (z *Reader) Read(p []byte) (int, error)
  func (z *Reader) Close() error
  ```
  **Settled otherwise (DECISIONS.md, 2026-12-09 ~10:40 AM CT):** compress/zstd keeps its return types, so the concrete `*Reader` above is not done. `NewReader`, `NewReaderDict` and the new `NewReaderOptions(r, *ReaderOptions) (io.ReadCloser, error)` all return `io.ReadCloser` (zstd.go:170 on main); there is no exported Reader type. The branch be/fix-zstd-window is merged (4c912e3).
- SeekableReader: the same change as xz (seekable.go:138). The branch's `NewSeekableReaderOptions` doc already states the ReadAt and concurrency rules that the explicit methods should carry.
- Errors: the branch adds `ErrWindowTooLarge` and makes "frame too large" match it, which settles the window cases. Also wrap invalid magic (zstd.go:305) and "frame needs dictionary" (zstd.go:347) in ErrCorrupt or a new ErrFormat (as xz has), so callers can tell "not zstd" from I/O errors. This is non-breaking.
- Not blocking: `EncodeDCZ(src, dict, level int)` (dcz.go:41) takes a positional level, while everything else uses WriterOptions. The variadic `dicts ...*Dict` on NewReaderDict, DecodeDict and NewSeekableReader overlap with the branch's `ReaderOptions.Dicts`. Keep them as conveniences and document them as equivalent rather than deprecating them. The branch's `ReaderOptions` (MaxWindow, zero means DefaultMaxWindow, constructor fails above the default) is the shape the other compress/* decoders should copy, with `MaxSize` added for `DecodeOptions`.

### Auth and crypto

Audited 2026-12-09 against API.md and PLAN.md "Package policy" (add-only). Read-only.

Points that apply to the whole area, so they are not repeated in each row:
- **Concurrency contracts are missing.** The only package that states one is auth/oauth2, and only on `RefreshingSource` (oauth2.go:447). `jose.Key`, `jose.KeySet`, `jwt.Parser`, `webauthn.RelyingParty`, `oidc.RemoteKeySet`/`Verifier`, `cose.Key` and `minisign.PublicKey` need "safe for concurrent use" (or not) before stable. This is a doc fix only.
- **Few branchable sentinels outside jose, jwt, cose and minisign.** Most failures are plain `errors.New` strings: in webauthn, ocsp, pkcs8 and pkcs12, a caller cannot tell "unsupported", "too large" and "bad signature" apart. Adding sentinels is add-only.

| Package | Verdict | Notes |
|---|---|---|
| auth/jose | fix before stable | `Encrypt` takes options by value, while `Sign`, `Decrypt` and `DecryptCompact` take pointers. `KeyFunc` has no ctx. Decrypt has no work budget across recipients. There is no `ErrTooLarge`. |
| auth/jwt | fix before stable | `Parser.Parse` can block on a remote `KeyFunc` with no ctx. Add `ParseContext` (add-only). |
| auth/oauth2 | stays experimental | Marked Experimental (oauth2.go:17-20). Ctx is taken on every network call. Functional `AuthCodeOption` mirrors x/oauth2, which API.md allows. Before promotion, decide whether to keep the ctx-value `HTTPClientKey` or an explicit client, because `FetchMetadata(ctx, client, ...)` (metadata.go:53) takes the client as an argument. |
| auth/oidc | stays experimental | Marked Experimental (oidc.go:16-20). Ctx is taken on Discover, KeySet, Verify and UserInfo, and reads are capped at 1 MiB (oidc.go:230, 527). Before promotion: zero `Verifier.Leeway` means one minute (oidc.go:269) but zero `jwt.Parser.Leeway` means no skew. Align them, and consider a `Verifier.Nonce` so the nonce check cannot be forgotten. |
| auth/webauthn | fix before stable | A zero `Session.Expires` never expires (fails open). `VerifyAssertion` skips the allow-list and user checks that `FinishLogin` does. The lookup callback has no ctx. |
| crypto/blake2b | fix before stable | `New256()`/`New512()` do not match the x/crypto shape `New256(key []byte) (hash.Hash, error)`. `New384`/`Sum384` are missing. |
| crypto/chacha20poly1305 | keep | `New`, `KeySize`, `NonceSize` and `Overhead` match x/crypto. `NewX`/`NonceSizeX` are missing (add-only). The extra `Poly1305`/`XORKeyStream` serve net/ssh and net/quic. |
| crypto/cose | keep | Verify fails closed: key type and curve bind the algorithm, and RS1 is gated (cose.go:530). Minor issue: `Sign1.Verify` falls back to an unauthenticated unprotected "alg" (cose.go:499-513) when `Key.Algorithm` is 0. That is not exploitable, because the key type fixes the family, but it should be protected-only (behaviour fix). Some errors do not wrap a sentinel (cose.go:341, 356). |
| crypto/md4 | keep | `New`, `Size` and `BlockSize` match x/crypto/md4. `Sum` is an extra. The doc says MD4 is broken. |
| crypto/minisign | keep | Verify fails closed (minisign.go:385-408). Doc gaps: a zero/hand-made `PublicKey` with a short `Key` panics in `ed25519.Verify` (minisign.go:401); it should return `ErrFormat`. `VerifyReader` reads a legacy signature's whole message with no cap (minisign.go:398). |
| crypto/ocsp | keep | `ParseResponseForCert`, `ResponseError` (value type) and `Good=0` mirror x/crypto/ocsp. The package makes no network calls, so it needs no ctx. Responder delegation is checked (ocsp.go:181-234). Doc gap: ThisUpdate/NextUpdate freshness is not checked and the doc does not say so. Add `(*Response).CheckTime(now time.Time, leeway time.Duration) error` (add-only) or document it. |
| crypto/pkcs12 | fix before stable | `Decode` returns 4 values, which is the x/crypto `DecodeChain` shape under the `Decode` name. Files with no MAC are accepted without integrity. There is no total work budget across bags. |
| crypto/pkcs8 | keep | Mirrors `x509.DecryptPEMBlock`/`IsEncryptedPEMBlock` closely enough, and net/ssh uses it. Doc gaps: `DecryptPKCS8` stutters (an add-only `Decrypt` alias is possible); the 10M PBKDF2 cap (pkcs8.go:118) is undocumented and not a `DefaultMax…` constant; there is no `ErrUnsupported`. |
| crypto/scrypt | keep | `Key(password, salt, N, r, p, keyLen)` matches x/crypto/scrypt exactly. It has no ctx, which is acceptable because it mirrors x/crypto, and the doc names the memory and time cost. |

**auth/jose (fix before stable)**
- `func Encrypt(plaintext []byte, opts EncryptOptions, recipients ...Recipient) (*JWE, error)` (jwe.go:356) → `func Encrypt(plaintext []byte, opts *EncryptOptions, recipients ...Recipient) (*JWE, error)`. A nil `opts` is an error, because `Encryption` is required (it is currently undocumented as required, jwe.go:331). Release note: "jose.Encrypt takes *EncryptOptions, like Sign and Decrypt." Route: break it now. Nothing outside the package calls `Encrypt`, and the fix at a call site is one `&`. The add-only alternative is an `EncryptWith` alias and deprecating `Encrypt`, which is worse for a package nobody depends on yet.
- `type KeyFunc func(h *Header) (any, error)` (jws.go:438) cannot honour cancellation when it fetches keys. Add these (add-only):
  ```go
  type KeyFuncContext func(ctx context.Context, h *Header) (any, error)
  func (j *JWS) VerifyContext(ctx context.Context, key any, opts *VerifyOptions) ([]byte, *Signature, error)
  func (j *JWE) DecryptContext(ctx context.Context, key any, opts *DecryptOptions) ([]byte, *Header, error)
  ```
  The `key any` parameter also accepts a `KeyFuncContext`. The existing methods call these with `context.Background()`.
- Limits: `(*JWE).Decrypt` tries every recipient × every candidate key (jwe.go:973-1034). Each PBES2 recipient may cost up to `DefaultMaxPBES2Count` (1.2M) iterations (jwe.go:1102), so a token with many recipients multiplies that cost. Add `DecryptOptions.MaxRecipients` with a default of `DefaultMaxRecipients = 16`, or a total PBES2 budget. Adding it is not a breaking change (API.md: tightening a limit is not one).
- Errors: add `var ErrTooLarge = errors.New("jose: too large")` and wrap it at jwe.go:1027 and at the p2c cap. jwe.go:1024 uses `%v` and should use `%w`.

**auth/jwt (fix before stable)**
- `func (p *Parser) Parse(token string, dst any) (*Token, error)` (jwt.go:244) passes `Parser.Key` to jose. When `Key` is a fetching `jose.KeyFunc`, the only way to give it a ctx is to store one in the closure, which API.md "Context" forbids. Add `func (p *Parser) ParseContext(ctx context.Context, token string, dst any) (*Token, error)` (add-only, built on jose's `VerifyContext`/`DecryptContext`). `Parse` stays as `ParseContext(context.Background(), …)`. Route: add-only; deprecate nothing.
- Docs to fix: `Parse` does not list `jose.ErrVerification` among the errors it returns. `Leeway`'s zero value (no skew) is not stated (jwt.go:205). `SignAndEncrypt(..., e EncryptOptions)` (jwt.go:174) takes a value, but every field is required, so it is a parameter bundle and not options; keep it and document that.

**auth/webauthn (fix before stable)**
- Unsafe zero value: `checkClientData` skips the timeout when `Session.Expires` is zero (webauthn.go:313). A stored or deserialized session without "expires" therefore never times out. Change: a zero `Expires` is rejected as "ceremony timed out" (`Begin…` always sets it, webauthn.go:260, 501). Release note: "webauthn: a Session with no Expires is now rejected." This is a behaviour fix with no signature change, and it should go in before stable so the meaning of zero is fixed for good.
- `VerifyAssertion(s, cred, ...)` (webauthn.go:595) does not check `cred.ID` against `s.AllowCredentials` or `cred.UserID` against `s.UserID`, which `FinishLogin` does (webauthn.go:560-590). The low-level path therefore fails open for callers who use it directly. Move those checks into `VerifyAssertion`. This is a behaviour fix; note it in PLAN.
- Ctx: `type CredentialLookup func(credentialID, userHandle []byte) (*Credential, error)` (webauthn.go:532) is a database call with no ctx. Add these (add-only):
  ```go
  type CredentialLookupContext func(ctx context.Context, credentialID, userHandle []byte) (*Credential, error)
  func (rp *RelyingParty) FinishLoginContext(ctx context.Context, s *Session, body []byte, lookup CredentialLookupContext) (*Credential, error)
  ```
- Errors: only `ErrPossibleClone` can be branched on. Add `ErrSessionExpired`, `ErrChallenge`, `ErrOrigin` and `ErrUnknownCredential` (add-only, wrapped at webauthn.go:314, 325, 328 and 579) so servers can tell "retry" apart from "reject".

**crypto/blake2b (fix before stable)**
- `func New256() hash.Hash` and `func New512() hash.Hash` (blake2b.go:74, 80) → `func New256(key []byte) (hash.Hash, error)` and `func New512(key []byte) (hash.Hash, error)`, the golang.org/x/crypto/blake2b signatures. Code ported from x/crypto (`blake2b.New256(nil)`) does not compile today. Release note: "blake2b.New256/New512 take a key and return an error, matching x/crypto." Route: break now. The only callers are three lines in crypto/minisign (minisign.go:229, 359, 393). The add-only route cannot reuse these names, so it would leave the mismatch in place permanently.
- Add `New384(key []byte) (hash.Hash, error)` and `Sum384(data []byte) [Size384]byte` (add-only; `Size384` already exists). Document that `New` rejects a size outside 1..64 or a key over 64 bytes, and with which error.

**crypto/pkcs12 (fix before stable)**
- `func Decode(data []byte, password string) (key crypto.PrivateKey, leaf *x509.Certificate, chain []*x509.Certificate, err error)` (pkcs12.go:122) does not match x/crypto/pkcs12 and go-pkcs12. Change to:
  ```go
  func Decode(pfxData []byte, password string) (privateKey any, certificate *x509.Certificate, err error)
  func DecodeChain(pfxData []byte, password string) (privateKey any, certificate *x509.Certificate, caCerts []*x509.Certificate, err error)
  ```
  Release note: "pkcs12.Decode returns (key, cert, err) like x/crypto; use DecodeChain for the CA certificates." Route: break now. Nothing in the repo imports pkcs12. The add-only alternative (add `DecodeChain`, keep the 4-value `Decode`) would leave a permanent trap for code ported from x/crypto.
- Fail closed: when there is no MacData the MAC check is skipped (pkcs12.go:144) and the file is decoded with no integrity check. x/crypto returns "no MAC in data" in that case. Change: reject such files by default, and add `func DecodeChainWith(pfxData []byte, password string, opt *DecodeOptions) (...)` with `DecodeOptions{AllowNoMAC bool; MaxIterations int /* zero: DefaultMaxIterations = 10_000_000 */; MaxBags int /* zero: DefaultMaxBags */}`.
- Limits: iterations are capped per bag (pkcs12.go:337, 410), but nothing caps the number of shrouded or encrypted bags, so a small file can request bags × 10M KDF rounds. Budget the total, as API.md "Limits" requires.
- Every shrouded-bag failure is reported as `ErrIncorrectPassword` (pkcs12.go:223), including an unsupported algorithm or a bad iteration count. Wrap the real cause instead, and add an `ErrUnsupported` (add-only).

# API stability inventory: documents, encodings, text and script (c3)

Audited main on 2026-12-09 (US Central). This is a read-only audit. au/text (merged, bb21fa7) and au/encoding-app (merged, c84aff7) were in flight elsewhere and were not looked at.
Yardstick: API.md, plus PLAN.md "Package policy" (add-only) and the "Documentation gate". radlib has no encoding/json package, so the encoding/* packages were compared against the standard library's encoding/json.

Totals: keep 19, fix before stable 2, stays experimental 1.

### Documents

| Package | Verdict | Notes |
|---|---|---|
| doc/docx | keep | `Read(r io.ReaderAt, size, *Options)`/`ReadFile` with nil = defaults, `ErrFormat`. Add-only fixes: an oversized part is reported as `ErrFormat` with `%v` (read.go:54, :139, :144), so callers can't detect "too large". Add `ErrTooLarge` and wrap opc's error with `%w`. Also add `DefaultMaxPartSize` and a concurrency sentence. |
| doc/epub | keep | `Open`/`OpenFile(name, *Options)`, `Book.Close`, and the grouped sentinels `ErrFormat`/`ErrEncrypted`/`ErrTooLarge` (read.go:21-27) are the model the siblings should follow. `NewWriter(w, *Metadata)` takes nil. Gaps: no exported `DefaultMaxItemSize` (256 MiB, read.go:152) and no concurrency doc. |
| doc/odf | keep | Has `ErrTooLarge` and `MaxCells`, but a part over MaxPartSize returns `ErrFormat: file too large` (pkg.go:67). It should wrap `ErrTooLarge` (add-only). The `ErrTooLarge` message "spreadsheet too large" (ods.go:150) should become general. Missing `DefaultMaxPartSize` and a concurrency doc. |
| doc/rtf | keep | `Read(io.Reader, *Options)` into the docx model, with `MaxSize` and `ErrTooLarge` (rtf.go:21-27, :64), as API.md asks. Only gaps: no `DefaultMaxSize` constant and no concurrency sentence. |
| doc/xlsx | keep | Solid: `Open`/`Workbook.Close`, streaming `Rows`, `NewWriter(w, *WriterOptions)`, `ErrClosed`. Add-only fixes: part-size overruns are reported as `ErrFormat` with `%v` (read.go:88-115). Widen `ErrTooLarge` (read.go:652, which today names only ReadAll) to cover them. The default is 512 MiB here and in docx (internal/opc/opc.go:74) but 256 MiB in epub, odf and rtf; pick one and export it. |

Area-wide (all add-only): none of the five doc packages says whether `Document`/`Workbook`/`Book`/`Writer` are safe for concurrent use. Read-vs-Open naming is consistent: Read is eager and returns content, Open is lazy and has Close. Keep it that way.

### Encodings

Compared with the standard library's encoding/json, all six keep `Marshal(v) ([]byte, error)` / `Unmarshal(data, v) error` except plist. cbor, toml and yaml also have `NewDecoder(r)`/`NewEncoder(w)` with `Decode(v)`/`Encode(v)`. Struct tags are `<format>:"name,opts"` with `"-"` everywhere. Differences across the siblings:

- **omitzero.** toml and yaml implement it separately from omitempty. cbor treats `omitzero` as a synonym for `omitempty` (cbor/fields.go:105), which differs from encoding/json: an empty non-nil slice is dropped, and so is a zero struct under plain omitempty (encode.go:353-357). ini (marshal.go:96) and plist (plist.go:232) ignore omitzero. Behaviour fix, note it in PLAN.
- **Untagged field names.** yaml lower-cases them on Marshal (fields.go:90, like yaml.v3). toml, ini and plist keep the Go name. cbor falls back to `json` tags (fields.go:44-46); none of the others does.
- **Embedded structs.** Flattened in cbor, plist, toml and yaml; ini does not flatten them (marshal.go:82-97).
- **DisallowUnknownFields.** It returns `*Decoder` in toml and yaml (toml/decode.go:82, yaml/decode.go:91), unlike json's method, which returns nothing. In cbor it is a `DecOptions` field instead. Not worth a break, because statement calls compile either way.
- **Error types.** The names differ: `SyntaxError` in cbor and yaml, `ParseError` in toml and ini, `DecodeError`/`EncodeError` in toml, yaml and ini, `UnmarshalTypeError` in cbor, and plist has no error types at all. Renames are not allowed under the add-only policy, so document the set instead. toml, yaml and ini flatten errors returned by a caller's `UnmarshalTOML`/`UnmarshalYAML`/`UnmarshalText` into `Msg` strings (toml/decode.go:278, yaml/decode.go:339, ini/marshal.go:323). As a result `errors.Is`/`As` on the caller's own errors fail, against API.md "Always wrap with %w". Add-only fix: add an `Err error` field and `Unwrap()` to `DecodeError`.
- **Limits.** None of the six has `ErrTooLarge`. Depth, item-size and object-budget failures are plain strings: cbor decode.go:124, :989; plist binary.go:288, :375; toml parse.go:478; yaml parser.go:349. The fix is add-only: add an `ErrTooLarge` sentinel and wrap these errors with it. toml's and yaml's Decoders `io.ReadAll` the whole input (toml/decode.go:86, yaml/decode.go:98). toml says so; yaml's Decoder doc ("reads ... from a stream") doesn't.
- **Options.** cbor and ini use value option types with `Marshal`/`Unmarshal` methods (`cbor.DecOptions{}.Unmarshal`, `ini.Options{}.Marshal`), a protojson-style idiom whose zero value is the default. Recommend recording that in API.md as the encoding exception, not breaking these packages.

| Package | Verdict | Notes |
|---|---|---|
| encoding/cbor | keep | Closest to json (Marshaler/Unmarshaler use bytes, `RawMessage`, `Valid`, `SyntaxError{Offset}`). Fix the omitzero semantics (fields.go:105). `Decoder.MaxItemSize` overflow should wrap a new `ErrTooLarge` (decode.go:989). The `MaxDepth`/`MaxItemSize` field docs should say "0 means 512" / "0 means 64 MiB". No concurrency doc. |
| encoding/ini | keep | `Parse(data, o Options)` (ini.go:134) takes a value, not `*Options` as API.md says, but zero = defaults and it matches cbor's option-value idiom. No callers in the repo; leave it and document the exception. Wrapped errors in `marshal.go:636-650` lack the "ini:" prefix until EncodeError adds it. Fix the stale comment at ini.go:128 ("maxLine" above `maxKeys`). |
| encoding/plist | keep | `Marshal(v, Format)` and `Unmarshal(data, v) (Format, error)` (plist.go:67, :83) depart from json, but they mirror howett.net/plist and two packages here use them (app/pack, sys/autostart). Add-only gaps: no exported errors at all (add `ErrFormat` and `ErrTooLarge`), and no Decoder/Encoder. The binary object and byte budgets exist (binary.go:286-288, :374-375) but can't be named or changed. |
| encoding/sqlite | fix before stable | `OpenFile(path)` has no options, unlike every sibling `OpenFile(name, opt)`. There is no `ErrFormat` or `ErrNotFound` to branch on; see below. |
| encoding/toml | keep | json-shaped. `Version`/`SetVersion` are clean. Needs the `DecodeError.Err`/`Unwrap` fix above, an `ErrTooLarge` for depth (parse.go:478), and a concurrency sentence for Decoder/Encoder. radui uses it (4 imports), so no breaks. |
| encoding/yaml | keep | json-shaped. The alias budget and depth limits are documented. Same add-only fixes as toml (`DecodeError.Unwrap`, `ErrTooLarge`). The Decoder doc should say it reads the whole stream into memory on the first Decode (decode.go:95-103). |

**encoding/sqlite (fix before stable)**
- `func OpenFile(path string) (*DB, error)` (db.go:189) → `func OpenFile(path string, o *Options) (*DB, error)`. nil means defaults. `o.WAL` set by the caller overrides the automatic `path+"-wal"` lookup. This gives sqlite the same `Open(r, size, *Options)` / `OpenFile(name, *Options)` pair as docx, xlsx, epub and odf, and lets `CachePages` be set for files. Release note: "sqlite.OpenFile takes *Options (nil = defaults), like Open." Route: nothing in radlib or radui imports encoding/sqlite, so I recommend the direct break in v0.5.0. The add-only alternative is a new `OpenFileOptions(path, o *Options)` with `OpenFile` deprecated, which leaves a worse name forever.
- Add-only, same release: `var ErrFormat = errors.New("sqlite: not a valid database")`, with `(*Error).Unwrap() error { return ErrFormat }` so the existing typed error stays and gains a sentinel (db.go:15-22). Also `var ErrNotFound = errors.New("sqlite: not found")`, wrapped by `Table`/`Index` (schema.go:212, :231), and `var ErrUnsupported`, wrapped by `Get` on WITHOUT ROWID tables and scans of virtual tables (schema.go:247, :299). A comment on `Error`'s doc ("returned for files that are not valid") should list these.

### Text and script

| Package | Verdict | Notes |
|---|---|---|
| text/intern | keep | Small and documented: concurrent-safe `Table`, zero `Atom` = none, a zero `Table` works lazily (atom.go:69-72). Could say outright that the zero Table is usable. |
| text/buffer | keep | A model package: its zero value is documented, the concurrency section covers Buffer and Snapshot, panics are documented as programmer errors, and units (byte offsets, UTF-16 columns) are spelled out. |
| text/fts | keep | `New(*Options)` with nil = defaults (fts.New is the API.md example), `ErrFormat`, a concurrency contract, and a validated `ReadFrom`. Gaps: the doc doesn't say the zero `Index` is unusable ("use New"; index.go:64-65 builds the maps). `Add` panics past `MaxFields`, which is fine because it is documented. |
| text/highlight | keep | `Registry`, `Theme` and `State` concurrency documented, `Highlighter` tied to its buffer's goroutine, `DefaultMaxLineLength` and `MaxLineLength` follow API.md, and the regex bounds are set (rule.go:304-305). The `NewRegistry()` zero value is undocumented. |
| text/highlight/grammars | keep | `Default()` shared registry documented as not to add to. Minor asymmetry with themes: `Grammar(name)` returns nil while `themes.Get` returns `ErrUnknown`, and `Source(Language)` here vs `Source(name)` there. An add-only `Get(name) (*highlight.Grammar, error)` would align them. |
| text/highlight/themes | keep | Fresh theme per call ("yours to change"), `ErrUnknown`, `List`/`Info`. Concurrency rules come from `highlight.Theme`. |
| text/hyphen | keep | Mirrors text/spell's discovery API (`Find`/`FindIn`/`Languages`/`SearchPath`/`Open`/`OpenLang`, `ErrNotFound`, `ErrBadDictionary`), with a concurrency-safe `Dict` and bounded compound work. The name `Dict` vs spell's `Dictionary` is inconsistent but can't change. |
| text/hyphen/patterns | keep | `Open(tag)` returns `hyphen.ErrNotFound`, `Has`, `Languages`. Cost and concurrency are documented. |
| text/regex | fix before stable | Unbounded by default: a zero `BacktrackLimit` means no time limit, against API.md "bounded by default". `Regexp` has no concurrency doc; see below. |
| text/spell | keep | Concurrency-safe `Dictionary`, sentinels, bounded work, discovery API shared with hyphen. Optional add-only: `Words` could also come as an `iter.Seq2`. |
| script/js/ast | stays experimental | Package doc has `# Status` / `Experimental:` (ast.go:10-14): types only, no parser to check against. No Example yet (doc-gate item 3). |

**text/regex (fix before stable)**
- `Regexp.BacktrackLimit`/`SearchLimit` (regex.go:38-46): zero means unlimited. A hostile pattern or input given to `Compile` + `MatchString` can run exponentially; only memory is capped, by `ErrStackLimit`. Proposed:
  ```go
  const DefaultBacktrackLimit = 1_000_000 // steps per match attempt (value to be chosen against test262/TextMate corpora)

  type Regexp struct {
      // BacktrackLimit bounds the work of one match attempt; zero means
      // DefaultBacktrackLimit. ExecUTF16 returns ErrBacktrackLimit past it.
      BacktrackLimit int
      // Unbounded turns BacktrackLimit off, as a JavaScript engine needs.
      Unbounded bool
      SearchLimit int
      // ...
  }
  ```
  Release note: "regex: a zero BacktrackLimit now means DefaultBacktrackLimit; set Regexp.Unbounded for the old unlimited behaviour." Route: API.md allows tightening a default for safety, but "zero keeps its meaning forever" pulls the other way, so treat it as a deliberate v0.5.0 break listed in api-breaks.txt. The add-only alternative is to only export `DefaultBacktrackLimit` and document "set it for untrusted patterns", which leaves the package unsafe by default. Recommend the break. Its only in-repo user, text/highlight, already sets both limits. The paused JS engine would set `Unbounded`.
- Add-only, same release: the `Regexp` doc should say "safe for concurrent use by multiple goroutines; do not change BacktrackLimit or SearchLimit while matching". Matching uses a sync.Pool of VMs (vm.go:79). The field doc at regex.go:39 names a nonexistent `Exec`; it should say `ExecUTF16`.

Audited against API.md on main, 2026-12-09 (US Central). Read-only; no repo files changed. web/html and web/css were audited as main stands (the au/web audit ran elsewhere; its branch au/web-html-css is merged, 71a26a7). None of these packages is marked Experimental.

Findings that apply to every package here:
- **Concurrency.** Only web/css/cascade states a concurrency rule (cascade.go:33, style.go:172). property.Registry is guarded by an RWMutex (registry.go:60) but its doc does not say so. The other packages need one sentence each, such as "use from one goroutine" for the media readers and writers and for av1.Decoder, and "safe for concurrent use once parsed" for the parsed CSS values.
- **Limits.** The media containers hard-code their limits as unexported constants (matroska/reader.go:18-19, mp4/reader.go:15-18). No option overrides them and no `DefaultMax…` constant names them.
- **No ctx needed** in media or video. They are io.Reader or in-memory decoders, and the caller cancels by closing the reader. The one callback in this set that fetches from the network without a context is cascade's `Loader`.

### Media and video

| Package | Verdict | Notes |
|---|---|---|
| media | keep | Small shared model (Track, Packet, Demuxer/Muxer/Seeker). Doc gaps: no container ever returns `ErrUnsupported` (media.go:157), even though its doc says it is returned. There is no shared `media.ErrTooLarge` for the containers' sentinels to wrap. `Track.SeekPreroll` is an `int64` in nanoseconds (media.go:97) where API.md wants `time.Duration`. Its unit is documented, so leave it. The doc does not say whether `Packet.Data` aliases reader buffers. |
| media/matroska | fix before stable | Limits are hidden and cannot be overridden. A bug: compressed or encrypted tracks are passed through silently. Some errors do not wrap the sentinels. `ClusterDuration` is in int64 milliseconds. |
| media/mp4 | fix before stable | Limits are hidden and cannot be overridden (reader.go:15-18). Some errors do not wrap the sentinels. |
| media/ogg | fix before stable | There is no `ErrTooLarge`: the packet-size error is a bare string (reader.go:218). `MaxPacket` can only be set after `NewReader` has already read the headers. `PageDuration` is a float64 in seconds. |
| video/av1 | fix before stable | Field-name typos (`TransferCharacteris`, `ReducedStillPict`). No exported errors: the unsupported, invalid and pixel-limit errors are all unexported (header.go:11-12, 876). `FrameType` is a bare int. |

**Shared across media/matroska, media/mp4 and media/ogg**
- Add one reader-options shape to all three, so that the limits can be overridden and are applied from the very first byte:
  ```go
  // ReaderOptions bounds what a Reader loads into memory. Nil or a zero field means the default.
  type ReaderOptions struct {
      MaxHeader int64 // matroska: Tracks/Info/Cues/CodecPrivate; mp4: moov. Zero means DefaultMaxHeader.
      MaxPacket int64 // one block / sample / packet. Zero means DefaultMaxPacket.
  }
  const DefaultMaxHeader, DefaultMaxPacket = ... // the current values: matroska 64 MiB/256 MiB, mp4 256 MiB/256 MiB, ogg -/16 MiB
  func NewReaderOptions(r io.Reader, opt *ReaderOptions) (*Reader, error)
  ```
  mp4 also needs `MaxFragment` (maxMoof, 64 MiB) and `MaxSamples` (1<<26 per track).
  - Release note: "matroska, mp4, ogg: NewReaderOptions with ReaderOptions for size limits (nil = defaults); defaults exported as DefaultMax… constants."
  - Route: add-only (recommended). `NewReader(r)` stays and means `NewReaderOptions(r, nil)`. Breaking `NewReader` to add `opt` would match `dxf.Read(r, opt)`, but these packages are not used by any app yet, so that break does not pay for itself.
- Add `var ErrTooLarge = errors.New("media: too large")` to media. Change `matroska.ErrTooLarge` and `mp4.ErrTooLarge` to wrap it (`fmt.Errorf("matroska: element too large: %w", media.ErrTooLarge)`), and add `ogg.ErrTooLarge` the same way. Callers can then write a single `errors.Is(err, media.ErrTooLarge)` check that works for any Demuxer. Release note: "media: ErrTooLarge; container limit errors wrap it." Route: add-only.

**media/matroska (fix before stable)**
- Bug (API.md: "never silently handled wrongly"): `trackInfo.compressed` is set (reader.go:416) but never read. As a result, zlib or bzip2 compressed tracks and encrypted tracks return their compressed or encrypted bytes as if they were frames. Fix: for those tracks, return an error wrapping `media.ErrUnsupported` from ReadPacket, or mark the Track and document it. This is a v0.4.x bug fix and needs no signature change.
- Errors that do not wrap `ErrFormat` or `media.ErrUnsupported`: "not an EBML file" (reader.go:77), "no Tracks element before the first Cluster" (reader.go:177) and "unsupported DocType" (reader.go:91). Wrap them with `%w`. This is a behaviour fix; note it in PLAN.md.
- `Writer.ClusterDuration int64 // milliseconds` (writer.go:29) differs from its siblings: mp4 uses `FragmentDuration time.Duration` (writer.go:31) and ogg uses `PageDuration float64` seconds. Do not change the field's type: `w.ClusterDuration = 2000` would still compile, but as 2000 ns. Add `ClusterInterval time.Duration` instead (zero means use ClusterDuration, then the defaults) and mark `ClusterDuration` deprecated. Route: add-only. This is optional, low priority.

**media/mp4 (fix before stable)**
- Limits: see the shared ReaderOptions above.
- Plain `errors.New` structural errors such as "no moov box" (reader.go:96, 156), "moof before moov" (reader.go:123) and "no tracks" (reader.go:305) should wrap `ErrFormat`. This is a behaviour fix with no signature change.

**media/ogg (fix before stable)**
- `MaxPacket` (reader.go:38) is set at reader.go:81, but `NewReader` has already read the BOS and header packets with the default by the time a caller can change the field. Fix: use `ReaderOptions.MaxPacket` via `NewReaderOptions` as above, and keep the field as a setting for later packets. Over the limit, return `fmt.Errorf("ogg: packet larger than %d bytes: %w", n, ErrTooLarge)` instead of the bare error at reader.go:218.
- `Writer.PageDuration float64 // seconds` (writer.go:34): API.md says to use `time.Duration` for times. Add `PageInterval time.Duration` and deprecate `PageDuration`, for the same untyped-constant reason as matroska. Route: add-only; optional.
- Doc gap: `Comments(t, header)` says "only available for tracks whose headers were read by this Reader", but it is a package function. Reword it.

**video/av1 (fix before stable)**
- `SequenceHeader.TransferCharacteris` (header.go:32) and `ReducedStillPict` (header.go:23) are truncated names, while `Frame` already uses `TransferCharacteristics`. Add `TransferCharacteristics int` and `ReducedStillPicture bool`, fill both the old and new fields, and mark the old ones `// Deprecated: use TransferCharacteristics.` Release note: "av1: SequenceHeader.TransferCharacteristics/ReducedStillPicture added; truncated names deprecated." Route: add-only (recommended). Renaming outright is cleaner but breaks callers, and the old names can be dropped at v1.
- Export the sentinels the decoder already has internally:
  ```go
  var (
      ErrInvalid     = errors.New("av1: invalid bitstream")   // header.go:12
      ErrUnsupported = errors.New("av1: unsupported feature") // header.go:11; wrap media.ErrUnsupported
      ErrTooLarge    = errors.New("av1: frame exceeds the pixel limit") // header.go:876 today is a bare Errorf
  )
  const DefaultMaxPixels = 1 << 28 // header.go:864
  ```
  Release note: "av1: ErrInvalid, ErrUnsupported, ErrTooLarge and DefaultMaxPixels exported." Route: add-only.
- `Frame.FrameType int // 0 key, 1 inter, 2 intra-only, 3 switch` (decoder.go:42): add a `type FrameType int` with constants `KeyFrame, InterFrame, IntraOnlyFrame, SwitchFrame`. Changing the field's type is source-compatible for comparisons with untyped constants, but not for assignments to an `int`. Recommend only adding the constants, as untyped ints.
- Doc gaps: no concurrency sentence ("use from one goroutine"). Each Decode returns new Frames that do not alias decoder state (decoder.go:187, 491); say so. The colour fields differ from `media.ColorInfo`; add-only `func (f *Frame) Color() media.ColorInfo` would let packets pass between the two easily.

### Web platform

| Package | Verdict | Notes |
|---|---|---|
| web/css | keep | Consistent sentinels and %w wrapping. Depth is bounded by `MaxNesting`, and parsing stays linear. Doc gaps: `Transparent` (color.go:45) is a mutable exported var that is not marked "do not modify". No concurrency sentence for the parsed `ColorValue`/`Math` values (they hold no caches, so they are safe). The unprefixed TokenType constants (`String`, `URL`, `Number`, `Function`) differ from web/html's `TextToken` style, but they are consistent across the css family; leave them. |
| web/css/cascade | fix before stable | `Loader func(url string)` (sheet.go:72) fetches from the network with no ctx. It runs lazily inside `Style` while the cascade's lock is held (cascade.go:342-356), and there is no limit on the total number of imports. |
| web/css/media | keep | Parse never fails, and evaluation is three-valued. The `Env` zero-value rules are documented field by field. Note: the package name `media` clashes with radlib `media` in a browser that imports both, so callers will alias it. Renaming the package is not worth a break. |
| web/css/property | fix before stable | `NewProperty` panics on a bad definition (registry.go:31-36): a Must-style function without the Must name, and no error-returning form exists. The zero `Registry` is unusable (nil maps, registry.go:58-65), but the doc does not say "use NewRegistry". The concurrency rule is undocumented. |
| web/css/selector | keep | Pointer Options with nil meaning defaults, sentinels, depth limits (maxDepth 64), `MustParse`, and an optional interface for extension (`StateMatcher`). The quadratic cost of `:has()` and `:nth-child(of S)` is documented (doc.go:40). See the DOM notes below. |
| web/html | fix before stable | `Parse`/`NewTokenizer` read all of r with no size cap (api.go:41, token.go:213). Render, Text and Clone recurse on unbounded tree depth (render.go:75, node.go:173, 194), even though the parser accepts 100,000+ levels. No concurrency sentence. |
| web/sri | keep | Small and correct: `ErrMismatch`, an io.Writer `Verifier`, and spec-defined acceptance documented. Minor gaps: no concurrency sentence, and whether a zero `Verifier` is usable is not said (it accepts everything); add "use NewVerifier". |

**web/css/cascade (fix before stable)**
- `type Loader func(url string) (*Sheet, error)` (sheet.go:72) waits on the network. It is called from `index()` under `c.mu` (cascade.go:342-356, sheet.go:244) on the first `Style` call after `Add`, so one slow @import stalls every goroutine that is styling. Add:
  ```go
  // A ContextLoader fetches the sheet an @import names; it must return promptly when ctx is done.
  type ContextLoader func(ctx context.Context, url string) (*Sheet, error)

  // Cascade.ImportLoader, if set, is used instead of Loader.
  ImportLoader ContextLoader

  // Load fetches the @import sheets of every added sheet and compiles the cascade,
  // so that Style never waits on the network. It returns ctx.Err() (wrapped) if cancelled.
  func (c *Cascade) Load(ctx context.Context) error

  func DocumentSheetsContext(ctx context.Context, doc *html.Node, base string, load ContextLoader) ([]*Sheet, error)
  ```
  Release note: "cascade: ContextLoader, Cascade.ImportLoader, Cascade.Load(ctx) and DocumentSheetsContext; Loader deprecated." Route: add-only (recommended). `Loader` keeps working and is marked `// Deprecated: use ImportLoader and Load.` image/svg's `Options.Load` has the same flaw (see a3-image.md); fix both the same way.
- Limits (not a signature change): imports are deduplicated only along the current chain (`k.seen`, sheet.go:236-241), with a depth of 16 (sheet.go:75). A hostile sheet that imports N distinct URLs, each importing N more, makes N^16 Loader calls. Add a total budget (`DefaultMaxImports`, about 1,000 per cascade) and cache each URL once per compile.
- `Style(e selector.Element, o Options)` (style.go:203) takes Options by value, where API.md says `*Options` with nil meaning defaults. Its fields are the per-call inputs (Parent, Inline, Hints), so the zero value already means "the element at the root, no inline style". Recommend no break: document this as a deliberate exception in the `Options` doc. A break (`opt *Options`) would touch image/svg (style.go:87-99) and gain little.
- Doc gap: `Registered` returns a `*Registration` that callers could modify. Say that it must be treated as read-only.

**web/css/property (fix before stable)**
- `func NewProperty(name, def, initial string, inherited bool, longhands ...string) *Property` panics on input that is not a literal. Add the error-returning form:
  ```go
  func ParseProperty(name, def, initial string, inherited bool, longhands ...string) (*Property, error) // wraps ErrSyntaxDefinition
  ```
  Then document `NewProperty` as "for definitions that are literals; use ParseProperty for others". Release note: "property: ParseProperty returns ErrSyntaxDefinition instead of panicking." Route: add-only (recommended). Do not rename to `MustNewProperty`; the policy is add-only.
- Doc gaps that matter for stability: say on `Registry` that it is "safe for concurrent use" (it is, through the RWMutex at registry.go:60) and "use NewRegistry; the zero value is not usable". `Capture`'s fields are undocumented. Say that `Match`/`Valid` report false when the step budget (`maxSteps = 100000`, match.go:13) runs out, and export it as `DefaultMaxSteps`.

**web/html (fix before stable)**
- Limits: `Parse` and `NewTokenizer` call `io.ReadAll(r)` (api.go:41, token.go:213) with no cap, even though their typical input is a network body. Add `Parser.MaxBytes int64 // zero means DefaultMaxBytes (e.g. 256 MiB)` and an exported `ErrTooLarge`, and say in the doc that the whole input is read into memory. Route: add-only. A new default is a safety tightening, which API.md allows; note it in the README and PLAN.
- Recursion: `renderNode` (render.go:75), `Text` (node.go:173) and `Clone` (node.go:194) recurse once per tree level, and the tests parse 100,000 levels. A multi-megabyte `<div>` nest can exhaust Go's 1 GB stack, which is a fatal error, not a panic. Make them iterative. There is no API change; this is a v0.4.x fix.
- Doc gaps: no concurrency sentence ("a tree is plain data; do not modify it while another goroutine reads it"). `Parser` should say that it is copied by value and read at call time. The `AppendChild`/`InsertBefore`/`RemoveChild` panics (node.go:70, 91, 108) are documented as preconditions but not as panics; say "panics".

**DOM readiness (web/dom, fetch and layout are paused; these choices matter when they resume)**
- **html.Node is plain data with exported pointer fields** (`Parent`, `FirstChild`, …, `Attr`), and callers "may read and modify directly" (node.go doc). Under the add-only policy that can never change. As a result, html.Node cannot hold DOM invariants: live NodeLists, mutation observers, an ownerDocument, ID or class indexes, or shadow roots. Recommendation: decide now that web/dom has its own node type and html.Node stays the parser's output. When the DOM resumes, add a tree-builder sink interface to web/html (add-only), for example `type TreeSink interface { CreateElement(ns, name string, attrs []Attribute) any; AppendChild(parent, child any); ... }` and `Parser.Sink`. That lets web/dom build its own tree during parsing instead of copying a finished html tree. Record this decision in PLAN.md before any DOM sketch. Then nobody will try to grow html.Node into the DOM.
- **selector.Element** (match.go:19) is an interface that callers implement, so adding a method to it later breaks them. Anything the DOM needs has to come as optional interfaces, which API.md allows. Expected ones:
  - shadow trees (`ShadowHost()`, `AssignedSlot()`, part names) for `:host` and `::slotted`;
  - a document-element check, because `:root` today means "`Parent()` is nil" and would match the top element of a shadow root or a detached subtree;
  - `ID()`/`HasClass()` fast paths, because class and ID matching walk `EachAttr` on every test;
  - `LastChild()` for `:nth-last-*`.

  Its method names (`Parent`, `FirstChild`, `NextSibling`) return `Element`, so a `*dom.Element` with concretely typed methods of the same names cannot implement it directly. web/dom will need an adapter like `selector.HTMLElement`, and since adapters are compared with `==` they must be comparable. Say this in the Element doc now.
- **The :has() cost.** `Match` returns a bool, so it has no way to report that a work budget ran out. Once page script can call querySelectorAll, add a budget to `Context` (for example `MaxSteps int`, zero meaning a default) and say that an exhausted budget means "no match", or add a `MatchErr` method. Both are add-only.
- **HTML-only helpers** (`selector.QueryAll(*html.Node)`, `HTMLContext`, `cascade.StyleDocument` returning `map[*html.Node]*Style`, html.go:78, and `DocumentSheets(*html.Node)`) will be second-class once a DOM exists. They are fine to keep; just do not add more `*html.Node`-specific entry points. Write new ones against `selector.Element`.


# API inventory, group c4: net/* (29 non-internal packages)

Audited main at e63611e (2026-12-09, US Central). Read-only. Yardstick: API.md, plus PLAN.md "Package policy" (add-only) and "Documentation gate". Every proposal below is add-only unless it says otherwise. http3 and httpcache were audited as they are on main; the httpcache docs-gate pass is not on main yet.

Cross-cutting (applies to several rows; not repeated per package):
- **Defaults written back into exported fields.** `doh.Resolver.init` (doh/doh.go:77-112) and `httpcache.Transport.init` (httpcache/cache.go:102-121) write their defaults into the caller's exported fields on first use. Reading those fields at the same time as the first call is a data race, and a struct copied after first use carries the defaults with it. http3 and websocket do not do this. Fix: keep the resolved defaults in unexported fields. This is internal only.
- **Exported mutable package values** that sibling packages read: `idna.Lookup`/`idna.WHATWG` (idna/idna.go:40,46), which net/url (url/host.go:185) and psl (psl/psl.go:81) dereference on every call; `ssh.DefaultHostKeyAlgorithms` (ssh/transport.go:157); `hpack.StaticTable`; `qpack.StaticTable`. API.md asks for "documented as not to be modified". None of them says so. Siblings should take private copies.
- **Concurrency rule missing** from the type docs of: doh.Resolver, httpcache.Transport/MemoryStore/DiskStore, bloburl.Store, hpack.Decoder/Encoder, quic.Conn, ssh.Client/Channel/KnownHosts/Agent, sftp.Client, sse.Client. Most of them do lock internally.

### Networking: HTTP and web

| Package | Verdict | Notes |
|---|---|---|
| net/altsvc | keep | Zero Cache usable and concurrency documented; `now` is passed in explicitly; input bounded by header size. |
| net/bloburl | keep | Small and consistent. Store is mutex-guarded (bloburl.go:62), but its doc does not say it is safe for concurrent use. |
| net/cookiejar | keep | Model API (`New(*Options)`, nil means defaults, limits, http.CookieJar). Load is capped at 64 MiB. Minor: the type `Context` plus a trailing `ctx Context` param (jar.go:53) reads like context.Context. Doc it; don't rename. |
| net/dataurl | keep | Sentinels and doc are fine; size is bounded by the input string. |
| net/hpack | fix before stable | `Decoder.MaxListSize` zero means "no limit" (unbounded by default, against API.md Limits). The string-limit error is not a sentinel. |
| net/http3 | keep | Good RoundTripper conformance (body ownership, GOAWAY retry, `*DialError` with Unwrap, ctx from req). Limits fixed at 1 MiB (http3.go:76). Nit: the `ErrCode*` names are ints, not errors. |
| net/httpcache | fix before stable | Does not forward CloseIdleConnections. Background revalidation goroutines outlive the request's cancel. A zero `DiskStore.Dir` writes into the cwd. Concurrency docs missing. |
| net/idna | keep | Typed `*Error` with best-effort result is documented. Doc that `Lookup`/`WHATWG` must not be modified (see cross-cutting). Inherits the punycode quadratic (below). |
| net/mimesniff | keep | Pure functions. `Sniff(..., opt Options)` takes a value, not `*Options` (sniff.go:346). Harmless (two bools, zero means defaults), so no change. |
| net/psl | keep | Clean. Inherits the punycode quadratic: `RegistrableDomain` on a 240 KB CJK label takes 3.8 s. |
| net/punycode | fix before stable | Untrusted-input quadratic: Encode of an 80k-rune label takes 6.3 s. Through idna this reaches `url.Parse` (3.5 s for a 240 KB host) and psl. No length limit and no ErrTooLarge. |
| net/qpack | keep | Only used by http3, under a 1 MiB frame cap. Doc that `DecodeFieldSection(p, maxString)` treats 0 as unlimited, and that the field count is bounded only by len(p) (1-byte static refs give about 32x amplification). Possible add-only list limit later. |
| net/sse | fix before stable | Event data has no limit across lines (sse.go:204-208). The sse.go:98 doc was reworded by #103 to "cannot grow one line without limit", which is accurate (resolved); only the event-data limit is still open. `SetMaxLineLength(0)` rejected every line (fixed by #103: zero now means the default; since #108 a negative value means no limit). |
| net/url | keep | WHATWG API mirrors the spec. Doc gaps: a zero `URL{}` has Port 0, not null (-1), so say "use Parse". The exported `*EncodeSet` vars are shared. The quadratic host case is fixed in punycode. |
| net/websocket | fix before stable | "message too large" is the unexported `errTooBig` (websocket.go:737), so callers cannot branch on it. `ErrClosed` does not match `net.ErrClosed`. The package doc says "client" but the package also has Upgrader. |

**net/hpack (fix before stable)**
- Bound by default: add `const DefaultMaxListSize = 1 << 20 // bytes, RFC 7541 4.1 accounting`. Zero `MaxListSize` then means DefaultMaxListSize (hpack.go:256-261). Callers that want no limit set `math.MaxInt`. Release note: "hpack.Decoder bounds decoded header lists to 1 MiB by default (MaxListSize zero now means DefaultMaxListSize)". Route: this tightens a default limit, which API.md allows without a break. Record it in PLAN.
- Add `var ErrStringTooLarge = errors.New("hpack: string too large")`, returned (wrapped) by `ReadString` and `Decode` instead of the ad-hoc fmt.Errorf at hpack.go:188. Route: add-only.
- Doc that `ReadString(..., maxLen)` treats 0 as no limit, and add concurrency rules ("use from one goroutine") for Decoder and Encoder.

**net/httpcache (fix before stable)**
- Add `func (t *Transport) CloseIdleConnections()`, which calls Base's method when Base has one. Without it, `http.Client.CloseIdleConnections` and `http3.AltSvcTransport.CloseIdleConnections` stop at the cache layer. Route: add-only.
- Background revalidation (cache.go:609-628) runs on `context.WithoutCancel(req.Context())` for up to 1 minute. It is undocumented and cannot be stopped. Add `func (t *Transport) Close() error`, which cancels in-flight revalidations and waits for them, and document the goroutine on Transport. Route: add-only.
- `DiskStore{}` with an empty Dir reads and writes `./xx/<sha256>` in the process cwd (store.go:183-187). Fail closed instead: Put returns `errors.New("httpcache: DiskStore.Dir is empty")`. Route: bug fix, noted in PLAN.
- `Store` methods take no ctx (store.go:36). That is fine for Memory and Disk, but it cannot be added later without breaking implementers. If a network store is ever wanted, add an optional `interface{ GetContext(ctx context.Context, key string) (*Meta, io.ReadCloser, error) }` and check for it with a type assertion. Recommend not blocking on this. Just doc "Store calls are local and fast".
- Doc concurrency on Transport, MemoryStore and DiskStore. `DiskStore.Get` maps every open or parse error to ErrNotFound and deletes the file (store.go:211-219), so a permission problem silently becomes a miss. Doc it or log it.

**net/punycode (fix before stable)**
- Add `var ErrTooLarge = errors.New("punycode: input too large")` and `const MaxLength = 4096 // code points (Encode input, Decode output)`. Encode and Decode return ErrTooLarge past MaxLength. Decode's `copy` insertion (punycode.go:177) and Encode's per-code-point scan are both O(n·k). Measured on main: Encode of 80k runes took 6.3 s; `url.Parse("http://"+80k CJK+"/")` took 3.5 s; `psl.RegistrableDomain` took 3.8 s. Check the exact cap against WPT toascii and IdnaTestV2 (no label in them comes near 4096). idna should map ErrTooLarge to its UTS #46 error code A4/P4 so url still fails with ErrInvalid. Release note: "punycode rejects labels over 4096 code points with ErrTooLarge". Route: add-only sentinel plus a tightened limit, both allowed.

**net/sse (fix before stable)**
- Add `const DefaultMaxLineLength = 1 << 20`, `const DefaultMaxEventSize = 16 << 20`, `var ErrTooLarge = errors.New("sse: event too large")`, `func (d *Decoder) SetMaxEventSize(n int)` (n <= 0 means DefaultMaxEventSize) and `Client.MaxEventSize int // Zero means DefaultMaxEventSize`. Re-declare `ErrLineTooLong` to wrap ErrTooLarge. Release note: "sse bounds one event's data to 16 MiB by default". Route: add-only plus a tightened default.
- `SetMaxLineLength(n)` with n <= 0 should mean the default. Fixed by #103 (it used to fail every non-empty line); #108 then made a negative value mean no limit, so only zero means the default. Route: bug fix.
- Doc on Client that Stream updates `LastEventID`, so one Client must not run concurrent Streams.

**net/websocket (fix before stable)**
- Export the existing sentinel: `var ErrTooLarge = errTooBig // "websocket: message too large"` (websocket.go:737), returned when MaxMessageSize is exceeded, and doc it on MaxMessageSize. Route: add-only. Behaviour does not change.
- Make `ErrClosed` match `errors.Is(err, net.ErrClosed)`: `var ErrClosed = fmt.Errorf("websocket: connection closed: %w", net.ErrClosed)` (websocket.go:79). The variable's identity is kept. Route: non-breaking.
- Fix the package doc (websocket.go:1): it covers both a client (Dialer) and a server (Upgrader).
- Not proposed: `Close(code, reason)` is not an `io.Closer` (websocket.go:563). This mirrors coder/websocket and `CloseNow` exists, so keep it, and say in the Conn doc to use `CloseNow` where an io.Closer is needed.

### Networking: protocols and SSH

| Package | Verdict | Notes |
|---|---|---|
| net/dnsmsg | keep | Bounded (compression-loop and name-length checks). Doc gap: `Parse` aliases b (`RR.Data`, dnsmsg.go:133). API.md cites exactly that, but the godoc does not say it. Uses net.IP while the WebRTC packages use netip. Add-only netip accessors later if wanted. |
| net/doh | keep | ctx on every network call; 64 KiB response cap. Doc gaps: concurrency, Resolver zero value (empty URL is refused). Optional add-ons: `LookupNetIP(ctx, host) ([]netip.Addr, error)` (mirrors net.Resolver) and `var ErrNotFound` with `(*Error).Is`, matching mdns.ErrNotFound. Also the write-back issue (cross-cutting). |
| net/ntlm | keep | Pure message builder, bounds-checked. Doc that ParseChallenge aliases msg (TargetName/TargetInfo), and that NTLMv1 is used when the server does not negotiate NTLM2 (as curl does). |
| net/quic | fix before stable | No `Conn.Close` (io.Closer). `Stream.Write` blocks with no ctx or deadline. The ctx deadline is turned into ErrHandshakeTimeout without wrapping ctx.Err(). `pc` ownership on error is unclear. `MaxIncomingStreams` invites bidirectional streams that are then rejected. |
| net/sftp | fix before stable | No ctx anywhere: `NewClient` can hang forever on INIT, and Download/Upload are long. StatusError does not match `fs.ErrNotExist`/`fs.ErrPermission`. Concurrency is undocumented. |
| net/ssh | fix before stable | `NewClient` runs the handshake and auth, and `OpenSession`/`Exec`/`Subsystem` wait on the server, all with no ctx or timeout. A nil cfg panics (client.go:96). Concurrency is undocumented. |

**net/quic (fix before stable)**
- Add `func (c *Conn) Close() error`, which is `CloseWithError(NoError, "")`. This makes Conn an `io.Closer` as API.md "Context"/"I/O" ask. Route: add-only.
- Add `func (s *Stream) WriteContext(ctx context.Context, p []byte) (int, error)`, the counterpart of `ReadContext`. `Write` (stream.go:190-221) waits only on wnotify or connection close. Route: add-only. `Write` stays as WriteContext with context.Background.
- Dial (conn.go:230-236): return `fmt.Errorf("%w: %w", ErrHandshakeTimeout, ctx.Err())` so `errors.Is(err, context.DeadlineExceeded)` holds as API.md requires, and `errors.Is(err, ErrHandshakeTimeout)` keeps working. Route: non-breaking.
- Ownership: on success Conn closes pc (conn.go:441). On the ctx and closed paths pc is closed through CloseWithError. On a `tls.Start` or `processTLS` error, pc is left open (conn.go:216-219). Make it always close (or never close) pc on error, and doc it on Dial.
- Any peer-initiated bidirectional stream is a STREAM_STATE_ERROR (conn.go:620-625), yet `Config.MaxIncomingStreams` advertises credit for them. Either doc "must be 0; reserved", or add `func (c *Conn) AcceptStream(ctx context.Context) (*Stream, error)` and accept them. Recommend the doc now and AcceptStream when there is a server side.
- Doc the concurrency rule on Conn.

**net/sftp (fix before stable)**
- Add `func NewClientContext(ctx context.Context, rw io.ReadWriteCloser) (*Client, error)`. The INIT/VERSION read (sftp.go:128-150) blocks forever on a silent server. On ctx end it closes rw. Route: add-only. NewClient stays, documented as using context.Background.
- Add `func (c *Client) DownloadContext(ctx context.Context, h string, off uint64, limit int64, w io.Writer) (int64, error)` and `func (c *Client) UploadContext(ctx context.Context, h string, off uint64, r io.Reader) (int64, error)` (sftp.go:504, 576). For the single-round-trip methods, doc that `Close` fails every pending request (the loop closes all pending channels, sftp.go:186-191) rather than doubling the API. Route: add-only.
- Add `func (e *StatusError) Is(target error) bool`, mapping StatusNoSuchFile to `fs.ErrNotExist` and StatusPermissionDenied to `fs.ErrPermission` (sftp.go:69). Route: add-only.
- Doc that Client is safe for concurrent use (requests are pipelined, so it appears to be) and that `Version`/`Ext` are read-only. A `File` type with io.ReaderAt/io.WriterAt, or an `fs.FS` view, is a later add-only (API.md I/O), not a blocker.

**net/ssh (fix before stable)**
- Add `func NewClientContext(ctx context.Context, conn net.Conn, addr string, cfg *ClientConfig) (*Client, error)` (client.go:91). It covers the version exchange, kex and auth. On ctx end it sets a past deadline on conn and returns an error wrapping `ctx.Err()`. Optionally add `func Dial(ctx context.Context, network, addr string, cfg *ClientConfig) (*Client, error)`. Route: add-only. Keep NewClient as the Background form, as dtls keeps `Handshake` beside `HandshakeContext`.
- Add `func (c *Client) OpenSessionContext(ctx context.Context) (*Channel, error)`, `func (ch *Channel) ExecContext(ctx context.Context, cmd string) error` and `func (ch *Channel) SubsystemContext(ctx context.Context, name string) error`. Each waits on `<-ch.replies` with no escape (client.go:523-538). Route: add-only.
- Return `errors.New("ssh: nil ClientConfig")` instead of panicking on a nil cfg, or doc nil as a programmer error. Same for a nil HostKeyCallback ("Required").
- Doc concurrency on Client, Channel, KnownHosts and Agent. Doc that DefaultHostKeyAlgorithms must not be modified. `Agent.Signers` talks to another process; a ctx form can come later.

### Networking: WebRTC

| Package | Verdict | Notes |
|---|---|---|
| net/dtls | stays experimental | Marked Experimental (conn.go:34). It is the best-shaped package in the stack (crypto/tls mirror: net.Conn, deadlines, `HandshakeContext`, `*Config`). Its `ErrHandshakeTimeout` means retransmits ran out; quic's means a ctx deadline. |
| net/ice | stays experimental | Marked (agent.go:23). `NewAgent(cfg Config)` takes a value, unlike dtls/quic `*Config`. Callbacks are setter methods `OnCandidate(f)` (agent.go:334-349), not API.md On… fields. `ErrClosed` (agent.go:132) does not match net.ErrClosed, although `ice.Conn` is a net.Conn. |
| net/mdns | stays experimental | Marked, and not checked against Avahi/Bonjour. `NewResponder()` takes no Options and no ctx. `Resolve(ctx, name)` is fine. |
| net/rtcp | stays experimental | Marked (rtcp.go:25). Pure codec plus estimators. The concurrency of BandwidthEstimator/NACKGenerator/TWCCRecorder needs stating before promotion. |
| net/rtp | stays experimental | Marked, and only checked against one Chrome packet. JitterBuffer/SampleBuilder concurrency and limits need stating. |
| net/srtp | stays experimental | Marked. Concurrency is documented. The type name `srtp.Context` (srtp.go:194) collides in meaning with context.Context (as cookiejar.Context does). Doc it; don't rename. |
| net/stun | stays experimental | Marked. `Serve(conn)` (client.go:211) blocks with no ctx and stops only when conn closes. The Client doc says "a UDP socket it owns" (client.go:114), but NewClient says "does not close conn". `Close` sets a past read deadline on that conn (client.go:171). |
| net/turn | stays experimental | Marked. `Allocate(ctx, cfg Config)` takes a value Config. `ErrClosed` (turn.go:62) does not match net.ErrClosed, although Relay is a net.PacketConn. `Close` does up to 2 s of network I/O (turn.go:679). Whether Relay closes `Config.PacketConn`/`Conn` is not documented. |

Before any of these is promoted, settle these points as one stack:
1. Config passing. Use `*Config`, nil meaning defaults, everywhere (dtls and quic already do; ice and turn take values).
2. Closed errors. Make each package's `ErrClosed` wrap `net.ErrClosed`, as dtls does (dtls/conn.go:858).
3. Context. Give every blocking entry point a ctx: `stun.Serve`, mdns responder start-up, turn `Close`. A ctx deadline should wrap `ctx.Err()`, as quic should too.
4. Callbacks. Use one style, either On… fields (API.md) or setters, across ice and websocket.
5. Ownership. State for every type whether Close closes the socket it was given: stun.Client, turn.Relay, ice.Conn, dtls.Conn, quic.Conn.
6. Addresses. netip is used throughout the stack, but dnsmsg/doh still return net.IP.
