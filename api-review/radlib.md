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

