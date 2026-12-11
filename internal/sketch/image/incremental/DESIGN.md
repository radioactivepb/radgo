# image/incremental: API sketch

Status: sketch for independent review, 2026-12-08 9:30 PM CST. Branch
`sketch/image-ico-bmp-incremental`. Bodies panic, except
`Header.DisplaySize`. Nothing imports the package. PLAN.md "Browser
readiness", Images row: "No incremental decode for progressive display
(decoders take a whole reader) ... incremental decode M". Build order
step 6.

## 1. Goals and non-goals

Goals (Stage 1):
- One interface for every format niton shows:
  - feed bytes as they arrive;
  - learn the size as soon as the headers are in (layout needs the
    natural size);
  - get partial pixels: rows top to bottom (bottom-up BMP from the
    bottom), Adam7 and GIF interlace passes, progressive JPEG scans;
  - get animation frames as each completes.
- Output is display-ready premultiplied sRGB BGRA (`Pixels`), so the
  display list gets dirty rectangles with no further conversion.
- Bounded cost. Total decode work is at most `WorkFactor` (default 3)
  times one full decode. Memory and pixel limits follow the existing
  decoders' defaults.
- Pixels after `Close` are identical to the one-shot decoders'
  (`image/png`, `image/jpeg`, `gifanim`, `apng`, `webp`, `avif`,
  `bmp`), converted by `image/icc` and premultiplied.
- An animation `Player` with browser timing, including waiting for
  frames that have not arrived.

Non-goals (Stage 1):
- Partial display of still WebP and AVIF. They show at Close. Most are
  small, and AV1 has no row-wise output in `video/av1`.
- Downscale-during-decode (Firefox has it) and discarding animation
  frames to re-decode later (Chromium has it). Frames are kept, up to
  `MaxTotalPixels`.
- Wide gamut or HDR output (the display list's `RGBA16FPremul` comes
  later); `KeepColorSpace` is the hook.
- JPEG XL, HEIC, arithmetic-coded or 12-bit JPEG (stdlib cannot decode
  them; see open question 2).
- `img.decode()`, `decoding=async` and lazy loading. Those are the
  loader's and the event loop's concern; this package provides the
  primitives.

## 2. Spec sections

- HTML [img element: update the image data, "image request" states and
  "partially available"](https://html.spec.whatwg.org/multipage/images.html#img-req-state):
  an image is *partially available* while it decodes and may be shown.
  `Header` arriving maps to "dimensions known", and `Done` to
  "completely available".
- HTML [images: determining the image's type](https://html.spec.whatwg.org/multipage/images.html#update-the-image-data)
  and MIME Sniffing [§8.2 image type pattern matching](https://mimesniff.spec.whatwg.org/#matching-an-image-type-pattern):
  `Sniff` and `FormatForMIME`.
- CSS Images 3 [image-orientation](https://drafts.csswg.org/css-images-3/#the-image-orientation):
  the `from-image` default, so `Header.Orientation` and `DisplaySize`.
- PNG (W3C, third edition) [§8 Interlacing](https://www.w3.org/TR/png-3/#8Interlace),
  GIF89a appendix E (interlace), ITU T.81 Annex G (progressive JPEG).
- Animation timing: `image/anim` (`EffectiveDuration`, 10 ms rule) and
  the HTML ["animated images" note](https://html.spec.whatwg.org/multipage/images.html#images-processing-model)
  (all `<img>` with the same image share one timeline; that is the
  caller's choice of one Player per image).

## 3. Why not wrap the standard library as it is

`image/png.Decode` and `image/jpeg.Decode` take an `io.Reader` and
return no image unless the stream is complete. I checked this here with
Go 1.24.7: half of a PNG gives `png: invalid format: not enough pixel
data` and half of a JPEG gives `invalid JPEG format: short Huffman
data`, both with a nil image. Their working images are unexported. So
"re-decode on more data" with stdlib alone shows nothing until the end,
which is what we have today.

Options per format:

| Approach | Partial pixels | Work | New code |
|---|---|---|---|
| A. Re-decode the prefix with stdlib | none (stdlib returns nothing) | n/a | 0 |
| B. Re-decode the prefix with a tolerant decoder, on a geometric schedule | yes | <= `WorkFactor` x one decode | small: the decoders below |
| C. Stateful incremental decoders (resume where they stopped) | yes | 1x | large: own inflate, own JPEG |
| D. stdlib in a goroutine fed by an `io.Pipe` | none (stdlib still returns at the end only) | 1x | 0, and still no partial pixels |

The sketch takes **B**, with the smallest tolerant decoders that work:

| Format | Partial display | Mechanism (Stage 1) | New code |
|---|---|---|---|
| PNG, non-interlaced | rows top to bottom | internal `image/internal/pngraster`: chunks, inflate with stdlib `compress/zlib` from the start of IDAT on each pass, unfilter the complete rows, convert. The final pass must equal `image/png` | S-M, about 1,200 lines |
| PNG, Adam7 | 7 passes | the same, with the pass count | (included) |
| APNG | frame 0 as PNG; later frames when complete | `pngraster` for frame 0; add-only `apng` `DecodeFrames` (section 6) | S |
| JPEG, progressive | after each complete scan | internal `image/internal/jpegscan` finds the last complete scan; prefix plus EOI goes to `image/jpeg`, whose `reconstructProgressiveImage` runs at EOI | S, about 700 lines with the baseline part |
| JPEG, baseline | complete MCU rows | `jpegscan` walks the Huffman codes (no IDCT) to the last complete MCU, then appends a synthetic valid tail: each remaining block coded as DC difference 0 plus EOB, then EOI. `image/jpeg` decodes it and rows past the MCU count are dropped | (included) |
| GIF | rows or passes of frame 0; later frames when complete | `gifanim` already keeps the pixels of a frame cut short (`salvage`, interlace order included). Needs add-only `DecodeFrames` and a rows-decoded count | S |
| WebP, still | none | `(*webp.Decoder).DecodeImage` at Close | 0 |
| WebP, animated | frames when complete | add-only `webp` `DecodeFrames` | S |
| AVIF, still | none | `(*avif.Decoder).DecodeImage` at Close | 0 |
| AVIF, sequence | frames when complete, if `moov` comes before `mdat` | add-only `avif` `DecodeFrames` | S |
| BMP | rows (bottom-up from the bottom) | `bmp.DecodePrefix` (this branch) | in bmp |
| ICO, CUR | none | `ico` at Close | 0 |

**Cost of B.** Let N be the encoded bytes and P the canvas pixels.
- Schedule: a partial pass runs when the data is at least 16 KiB and at
  least twice as long as at the last pass.
- Byte work is then at most N(1 + 1/2 + 1/4 + ...) = 2N.
- Pixel work for sequential rows is also at most 2P, since each pass
  produces the rows seen so far.
- Progressive JPEG and interlaced passes produce all of P every time,
  so a work account caps them: a partial pass runs only while work
  spent plus this pass stays within (WorkFactor - 1) times one full
  decode, estimated from P and `ExpectedSize` (or the current length).
  With the default 3, progressive JPEG shows about two refinements
  before the final image. Small images show more, since they are
  cheap.

Measured here (stdlib, linux/amd64, machine at load about 13 on 4
cores, so this is a rough guide):
- 1920x1080 JPEG at quality 85 (218 KB): 25 ms per decode;
- 1920x1080 PNG (2.0 MB, noisy content): 100 ms per decode.

At WorkFactor 3 the worst extra CPU is about 50 ms (JPEG) and 200 ms
(PNG) for such images. The work is spread over the download, which is
long by comparison on the slow links where progressive display matters.
A 24 MP camera JPEG (about 12 times 1080p) costs about 300 ms per pass,
so up to 600 ms extra. The work account applies to large images too:
they get fewer passes, not more.

**Cost of C (own stateful decoders), for comparison:**
- own resumable inflate: S, about 800 lines. `compress/deflate64` has
  an inflater that could be adapted. Removes the 2N byte term for PNG.
- own JPEG decoder: M-L, about 5,000 lines. It covers Huffman and
  arithmetic, baseline, progressive and lossless, 8 and 12 bit, CMYK
  and YCCK, and IDCT and upsampling matching libjpeg-turbo, so that
  pixels equal Chrome's. stdlib's upsampling differs from
  libjpeg-turbo's "fancy" upsampling, so a Chrome pixel oracle for JPEG
  fails today regardless of this sketch.

C is the better end state for JPEG. It is not needed to ship
progressive display, so it is open question 2.

**Why not goroutines (D).** Go's decoders block on `Read`, so a
goroutine per image fed through a pipe would give stateful decoding
for free, but only for code that exposes partial results, which stdlib
does not. Each blocked decode also holds a goroutine and its buffers
for as long as the network stalls, and cancellation needs care. B
keeps the Decoder a plain value with no background work, so it can run
on any worker pool.

## 4. Data model

- `Decoder` (opaque): it holds
  - the encoded bytes received (all of them; every pass re-reads from
    the start, up to `MaxBytes`);
  - the format adapter;
  - the schedule state (bytes at the last pass, work spent);
  - the canvas;
  - for animations, the completed `anim.Frame`s;
  - the ICC transform (`icc.NewTransform(src, icc.SRGB(), intent, 0)`,
    built once when the header is in).
- `Header`: coded size, `Orientation`, `Animated`, `LoopCount`, `Frames`
  (-1 if unknown). `DisplaySize` swaps the sides for orientations 5 to 8.
- `Pixels{Pix, Stride, Rect}`: premultiplied BGRA, sRGB-encoded. This
  is byte-compatible with `gfx.NewSurfaceFrom(pix, w, h, stride)` and
  with the display list's `Image{Format: BGRA8Premul}`.
- `Progress`: `Decoded`, `HeaderReady`, `Dirty`, `Valid`, `Pass`,
  `NewFrames`, `Done`. `Dirty` is what the renderer must upload;
  `Valid` is what holds real data.
- Animations: completed frames are `anim.Frame` values (NRGBA, already
  converted to sRGB) in `Animation()`, which only grows. `Player`
  composites them with `anim.Compositor` and premultiplies the result
  into its own `Pixels`.
- Pipeline per pass and row:
  1. the format decoder gives NRGBA (or the format's native type) rows;
  2. the ICC transform runs on RGB, with alpha kept, through
     `Transform.Bytes`;
  3. `Premultiply` writes into the canvas;
  4. the rectangle goes into `Dirty`.
- Rows that did not change since the last pass are not converted again,
  except where the format revises them: progressive scans, interlace
  passes, BMP's zero-alpha switch.
- Zero values:
  - `Options{}` sniffs, uses the default limits, replicates interlace
    and converts to sRGB;
  - `Limits{}` means the defaults; `WorkFactor` below 1 means 3, and 1
    means a single decode at Close;
  - `Format(0)` means sniff;
  - a `Decoder` must come from `NewDecoder`.

### Schedule and Update

- `Write` only appends (copies), so the network goroutine never does CPU
  work.
- `Update` decides whether to decode:
  - before the header is known: always (cheap header parse);
  - after: per the schedule in section 3;
  - after `Close`: the final pass, always.
- `NextAt()` tells the caller how many bytes are worth waiting for.
- The schedule is based on byte counts only, never on time. So results
  depend only on the bytes and on where `Update` was called, which
  makes tests deterministic. The final output never depends on how the
  data was split into writes.

### Interlace

`InterlaceReplicate` (zero value) fills pixels of later passes from the
nearest decoded pixel above and to the left (blocks of the Adam7 pass
size; GIF rows duplicated down to the next decoded row). This is close
to what Firefox shows: Haeberli-style row filling in its `Deinterlacer`
for GIF, and an interpolating filter for Adam7. `InterlaceSparse` leaves
those pixels transparent.

### Animation and Player

- Frame 0 is shown progressively through `Canvas()` like a still.
  Every later frame becomes visible only when complete. Chromium and
  Firefox both wait for a frame to be fully received before showing it.
- `Player.Advance(now)`:
  - shows every frame whose time has come, compositing each in order
    (exact, as disposal needs), at most one full loop per call;
  - durations go through `anim.EffectiveDuration`;
  - when the next frame is due but not yet decoded, it waits: `next`
    is zero, and the caller calls again after an Update with
    `NewFrames > 0`;
  - `LoopCount` is honoured, but only once the decoder is Done (the
    frame count is unknown before that for GIF).
- Rule 1 of the HTML note (all `<img>` with one URL share a timeline)
  is met by one Player per decoded image, shared.
- **image/anim, add-only:** document that `Animation.Frames` may grow
  between `Compositor.Next` calls. The implementation already reads
  `len(c.a.Frames)` on every call, so this is a doc change.

## 5. Concurrency and ownership

- A `Decoder` and its `Player` are owned by one goroutine; nothing is
  safe for concurrent use.
- `Canvas()`, `Animation()` and `Player.Canvas()` return memory owned by
  the Decoder or Player. It is valid until the next `Update`, or
  `Advance`/`Reset` for the Player. `Write` and `Close` never touch
  pixels.
- To pass pixels to another goroutine or process, use
  `Pixels.Clone(dirty)`, or have the owner goroutine copy them into the
  display-list transaction itself (section 7).
- No goroutines are started. All work happens inside `Update` and
  `Advance`, and cancelling is simply not calling them.
- Typical loop on a decode worker:

```go
d, err := incremental.NewDecoder(incremental.Options{
	Format:       incremental.FormatForMIME(essence), // or 0 to sniff
	ExpectedSize: contentLength,
})
for chunk := range chunks { // from fetch Response.Internal.Body
	if _, err := d.Write(chunk); err != nil { /* ErrTooLarge: stop */ }
	if n := d.NextAt(); n == 0 || received >= n {
		p, err := d.Update()
		publish(d, p) // header to layout, Dirty to the display list
	}
}
d.Close()
p, err := d.Update()
publish(d, p)
```

## 6. Plugging into radlib

| Package | Exported API used | Change needed |
|---|---|---|
| `image/bmp` (this branch) | `(*Decoder).DecodePrefix`, `Info.Profile`, `Info.Intent` | none |
| `image/ico` (this branch) | `(*Decoder).Parse`, `DecodeEntry`, `Largest`, `Select` | none |
| `image/jpeg` (stdlib) | `Decode` on the prefix the walker builds | none |
| `image/jpegmeta` | `Parse` (frame type, ICC, `Orientation`, size before decode), `DefaultMaxPixels` | none |
| `image/png` (stdlib) | final-pass reference in tests | none |
| `image/apng` | `(*Decoder).Parse` (`Info.ICC`, `SRGB`, `Gamma`, `Animated`, `DefaultHidden`) | add `DecodeFrames` (below) |
| `image/gifanim` | `Parse`, `(*Decoder).DecodeAll` | add `DecodeFrames` plus a rows-decoded count for the last partial frame |
| `image/webp` | `(*Decoder).Parse`, `DecodeImage` | add `DecodeFrames` |
| `image/avif` | `(*Decoder).Parse`, `DecodeImage` | add `DecodeFrames` |
| `image/anim` | `Animation`, `Frame`, `Compositor`, `EffectiveDuration` | doc only (section 4) |
| `image/icc` | `Parse`, `SRGB`, `NewTransform`, `Transform.Bytes`, `Intent` | none (bmp proposes `NewRGB`) |
| `image/exif` | `Orient` only in tests (the painter rotates in production) | none |
| `image/gfx` | layout compatibility with `Surface`; `FromImage` rounding for `Premultiply` | none |
| `net/mimesniff` | `SniffImage` inside `Sniff` | none |

**Add-only proposal, the same shape in four packages** (gifanim, apng,
webp, avif):

```go
// DecodeFrames decodes the frames with index >= from that are complete
// in data, which may be a prefix of the file. It returns them in the
// image/anim model with the Info so far. It returns io.ErrUnexpectedEOF
// (with the frames it has) when data ends inside the structure; that
// is not fatal. Limits are the Decoder's, counted from frame 0.
func (d *Decoder) DecodeFrames(data []byte, from int) ([]anim.Frame, *Info, error)
```

This keeps each pass at O(bytes + new frames' pixels) instead of
re-decoding every frame. gifanim's `DecodeAll` already walks the block
structure itself, so it is the smallest change. gifanim's limit error is
`ErrTooBig`, where the others use `ErrTooLarge` or none. Not renamed;
`incremental` maps both to its own `ErrTooLarge`.

**Internal packages (no exported API, described here for review):**
- `image/internal/pngraster`: `Decode(prefix []byte, opt) (rows,
  pass, err)`. It does IHDR/PLTE/tRNS/IDAT, stdlib `compress/zlib`, the
  five filters, Adam7, every colour type and bit depth, and gAMA/cHRM/
  sRGB/iCCP pass-through. `apng` may later use it for frames too.
- `image/internal/jpegscan`: a marker walker (SOF, DHT, SOS, DRI, RSTn)
  and a Huffman symbol walker that counts complete MCUs without IDCT.
  It builds the truncated-plus-EOI stream (progressive) or the
  synthetic-tail stream (baseline). Restart markers give exact cut
  points when present.

## 7. Handoff to the display list (assumptions)

Remote check: `git branch -r | grep sketch` on radlib-go shows only
`origin/sketch/fetch-origin`. The display-list sketch is not pushed. I
read it in the local clone `sk-gpu-lib`, branch `sketch/displaylist`
(commit 8f4e79f, 2026-12-08 9:14 PM CST),
`image/gfx/displaylist/displaylist.go` and DESIGN.md "Resources". Its
image API:
- `Format`: `BGRA8Premul`, `A8`, later `RGBA16FPremul`;
- `Image{W, H, Format, Stride, Pix, Opaque}`, where "Pix is owned by the
  Store once added";
- `Store.AddImage(*Image) ImageID`;
- `Store.UpdateImage(id, r image.Rectangle, pix []byte, stride int)`,
  which "replaces the pixels in r (an animation frame, progressive
  decode) and bumps the generation";
- `Store.RemoveImage`;
- `Limits.MaxImagePixels`;
- "Colour conversion (ICC, CMYK JPEG) happens before AddImage, with
  image/icc".

The flow this sketch assumes:
1. **On `HeaderReady`:**
   - the producer calls `AddImage(&Image{W, H, BGRA8Premul, 4*W,
     transparent Pix, Opaque: false})`;
   - layout gets `DisplaySize()`;
   - the painter draws with `DrawImage(id, src, dst, sampling)` under
     the transform for `Orientation`.
2. **On each Progress with a non-empty `Dirty`:**
   `UpdateImage(id, Dirty, canvas.Pix[off:], canvas.Stride)`. The
   format and stride are the same, so nothing is converted.
3. **Animations:** one ImageID per image. On each `Player.Advance`
   change, `UpdateImage(id, changed, ...)` from `Player.Canvas()`.
4. **On `Done`:** if `Opaque()`, the image is marked opaque.

Assumptions about the display list. Each is also an open question
there:
- **A1.** `UpdateImage` copies `pix` before it returns. The decoder
  keeps its own canvas, since the Store owns the Pix given to AddImage.
  If it does not copy, we must `Clone` each dirty rectangle.
- **A2.** Image updates can travel in `Transaction.Resources` (still
  opaque in the sketch) as well as through `Store`. After the process
  split, decoding of hostile data happens in the sandboxed renderer,
  and the GPU process owns the Store.
- **A3.** `AddImage` with nil `Pix` means "transparent, allocate it
  yourself". Otherwise each image needs a second full-size buffer while
  it decodes.
- **A4.** Opacity can be set after `AddImage` (a `SetOpaque(id)`, or a
  flag on the last update), since it is known only at the end.
- **A5.** `Limits.MaxImagePixels` is at least our `MaxPixels` (2^26).
  Images larger than the GPU's maximum texture size (often 16384) are
  tiled by the renderer, not by the decoder.
- **A6.** Orientation is a draw-time transform, not a pixel rotation.
  Partial updates stay simple, and `image-orientation: none` stays
  possible.

## 8. Limits for untrusted input

| Limit | Default | Enforced |
|---|---|---|
| `MaxBytes` | 2^27 (128 MiB) | `Write` refuses past it (`ErrTooLarge`), keeping nothing of that write |
| `MaxPixels` | 2^26 | at the header, before the canvas is allocated |
| `MaxTotalPixels` | 2^27 | sum of kept frame areas (as `avif`) |
| `MaxFrames` | 16,384 | frames kept |
| `WorkFactor` | 3 | the schedule's work account (section 3) |
| per-format limits | `MaxPixels` passed to bmp, ico, gifanim, apng, webp, avif; jpegmeta's frame check before `image/jpeg` | each pass |

- Memory is at most `MaxBytes + 4*MaxPixels + 4*MaxTotalPixels` plus
  the format decoder's working set during a pass. The working set is
  freed after the pass, since no decoder state persists.
- CPU is at most `WorkFactor` times one full decode, plus the header
  parses. Header parses are bounded too: at most one per Update before
  the header is known, and the caller sees `NextAt() == 0` then, so it
  should rate-limit those Updates by bytes. A header parse of a 16 KiB
  prefix is microseconds.
- Interaction with fetch: `web/fetch` caps `Content-Encoding` output
  (sketch section 13) before bytes reach `Write`. `MaxBytes` is the
  second bound.

## 9. Conformance and test plan

1. **Equivalence (the main property).** For every file in the corpora
   below:
   - write it in random chunk sizes (seeded), with an Update after each
     write;
   - after Close, `Canvas()` (or every frame) must equal the one-shot
     decoder's output, colour-converted and premultiplied;
   - at every partial pass, rows inside `Valid` must equal the final
     rows, for sequential formats;
   - for progressive and interlaced formats, `Pass` must be monotonic
     and the final output must be exact.
2. **Corpora.**
   - PngSuite (basn, basi interlaced, filters, bit depths, tRNS).
   - The existing oracle testdata of apng, gifanim, webp and avif in
     this repo.
   - libjpeg-turbo's test images (testorig.jpg baseline, testimgint.jpg
     progressive, restart-marker files).
   - bmpsuite.
   - The ICO files of the ico sketch.
3. **Work bound.** Internal counters (bytes re-read, pixels produced)
   checked against `WorkFactor * full` for each file at several
   chunkings.
4. **Truncation.** Every file cut at many lengths and then closed: no
   panic, and the partial result is kept.
5. **WPT tests that need no JS.**
   - Mechanically filter reftests (`<link rel=match>`) whose test and
     reference files contain no `<script>`.
   - The decode-relevant directories are
     `css/css-images/image-orientation/` (EXIF orientation,
     `from-image` / `none`) and
     `html/semantics/embedded-content/the-img-element/` (the subset that
     passes the filter).
   - Until niton's layout and renderer exist, the harness decodes each
     referenced image with this package and compares it with the
     reference where the reference is itself an image. Full reftests
     run later through the display-list CPU oracle.
   - WPT's `images/` directory is used as a smoke corpus (decode
     without error, equivalence property).
6. **Player.** A fake clock covers the 10 ms rule, loop counts, waiting
   for late frames, and catch-up after a long gap (at most one loop
   per Advance).
7. **Fuzzing.** `FuzzIncremental`: random bytes split by a
   fuzzer-chosen chunking into `Write`/`Update`, for each Format. It
   checks:
   - no panic;
   - allocations within section 8;
   - the final output equals the one-shot decode whenever the one-shot
     decode succeeds.
   Run 10 minutes per format before merge.
8. Builds and vet on linux/amd64, darwin/arm64 and windows/amd64.

## 10. Risks

- **The baseline JPEG synthetic tail** relies on stdlib accepting a
  stream we build: valid Huffman codes, a correct bit position and byte
  stuffing. If `image/jpeg` changes its internals, the partial rows may
  differ. The final pass is still the real file. Tests 1 and 4 catch
  regressions.
- **`pngraster` is a second PNG pixel decoder** next to stdlib's. The
  final pass could use `image/png` instead, so that a raster bug can
  only affect partial frames. Recommended for Stage 1, at the cost of
  one extra decode inside the work budget.
- **2x memory for encoded bytes.** All encoded data is kept until Done,
  as Chromium's SharedBuffer does.
- **Large progressive JPEGs** get few refinements under the work
  account. That is a feature, but users on slow links see fewer steps
  than in Chrome.
- **Cross-sketch dependency:** assumptions A1 to A6 on an unmerged
  display-list sketch.

## 11. Open questions

1. **Approach B (bounded re-decode) for Stage 1** rather than stateful
   decoders. *Recommendation:* yes. It ships progressive display for
   PNG, JPEG, GIF and BMP with about 2,000 new lines (pngraster,
   jpegscan, four `DecodeFrames`) and keeps the final pixels identical
   to today's decoders.
2. **Own JPEG decoder.** *Recommendation:* a separate sketch after
   Stage 1. It fixes arithmetic and 12-bit JPEG (PLAN gap) and
   libjpeg-turbo pixel parity, and removes the re-decode cost. Until
   then, jpegscan plus stdlib.
3. **pngraster for the final pass, or image/png.** *Recommendation:*
   image/png for the final pass in Stage 1 (section 10), and switch
   once pngraster equals image/png on PngSuite and the fuzz corpus.
4. **Default `WorkFactor` 3, growth 2, first pass at 16 KiB.**
   *Recommendation:* adopt these, then measure on real pages once the
   loader exists.
5. **`InterlaceReplicate` as the default.** Firefox fills early passes;
   the Chromium PNG behaviour is not checked yet. *Recommendation:*
   replicate. The difference is visual only and transient.
6. **What niton shows after a mid-stream data error.**
   *Recommendation:* keep the pixels decoded so far (`Update` keeps the
   canvas and returns the error), and have the loader mark the request
   "broken" for events (`error` fires) while still painting the partial
   image. Verify against Chrome with bmpsuite b/ and truncated PNG and
   JPEG before the loader is written.
7. **Display-list assumptions A1 to A6** (section 7).
   *Recommendation:* the display-list sketch adopts them: copy
   semantics for UpdateImage, updates in ResourceUpdates, nil Pix in
   AddImage, settable Opaque, and orientation at draw time.
8. **Package name and placement.** *Recommendation:*
   `image/incremental` as one package over all formats. Per-format
   incremental types would duplicate the schedule, colour conversion
   and Player.
9. **Keeping all animation frames** (no discard and re-decode).
   *Recommendation:* keep them in Stage 1, bounded by `MaxTotalPixels`.
   Discarding is a later optimisation for long GIFs.
