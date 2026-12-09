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

Audited main as checked out at /home/user/wt/api-review (rv/fonts and PR #9 not considered). No non-internal package lives at font/ itself; font/shape/gen*.go are `//go:build ignore` generators, not API. All six packages have a package comment and at least one Example.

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

Audited against API.md on main (/home/user/wt/api-review), 2026-12-09 (US Central). Read-only; no repo files changed.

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

Audited main at 8873d16, 2026-12-09 5:32 AM CST. I ran `go doc -all` under GOOS=linux, darwin and windows for every sys/* package, and file:line references point into sys/. In-flight branches (fix/win32-call-escape, au/sys-ffi-objc, rv/mentorsoft-sys) were not looked at.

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
