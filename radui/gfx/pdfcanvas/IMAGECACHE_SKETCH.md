> Built on fix/pdfcanvas-image-cache (issue #16): content keys with SHA-256 as proposed; raster fallbacks (`placeDevice`) stay uncached. Kept as the design record.

# Sketch: correct image cache in pdfcanvas (`*gfx.Surface` keys)

Status: built (issue #16). Tests: imagecache_test.go; BenchmarkImageKey measured about 1.3 GB/s (3 ms for 1000x1000) on the linux/amd64 build machine.
Decision behind it: DECISIONS.md, 2026-12-08: "the stale `*gfx.Surface`
image cache is fixed (content hash or opt-in cache), not only
documented." PLAN.md item at the "Stale `*gfx.Surface` cache" line.

## Problem today

`Document.images` is a `map[*gfx.Surface]*pdf.Image`
(gfx/pdfcanvas/pdfcanvas.go:73). `Canvas.DrawImage(src, dst)` embeds
`src` the first time it sees that pointer and reuses the embedded image
for every later call with the same pointer. Three faults follow:

1. **Stale images (wrong output).** A surface redrawn between two
   `DrawImage` calls is printed with its old pixels. This happens in our
   own code: `Root` keeps one `r.backdrop` surface, blurs into it each
   frame and draws it with `DrawImage` (widget/root.go:1024), so a
   multi-page export through pdfexport would repeat the first page's
   backdrop. `gfx.Surface.Pix` is an exported slice, so no method hook
   can notice changes.
2. **Duplicates.** Equal pixels in different surfaces are embedded once
   per pointer. `widget.Icon` builds a fresh surface with
   `gfx.FromImage` when it has no cached one (widget/icon.go:37), so the
   same icon can be embedded once per draw.
3. **Retention.** The map's keys keep every drawn surface alive until the
   Document is dropped, pixels included, though the PDF writer already
   has the data.

## Proposal: key by content, not by pointer

No exported API changes. Inside `Document`:

```go
type imageKey struct {
	w, h int
	sum  [sha256.Size]byte // over the visible pixels, row by row
}

images map[imageKey]*pdf.Image
```

`DrawImage` hashes `src`'s visible pixels (`W*4` bytes of each of the
`H` rows, skipping stride padding, so a sub-surface sharing a bigger
`Pix` hashes only its own pixels), looks the key up, and embeds on a
miss. Results:

- A changed surface gets a new key and is embedded again: never stale.
- Equal pixels anywhere share one embedded image: duplicates go away.
- The Document keeps 48 bytes per distinct image and no surface
  pointers: nothing is retained.

`placeDevice` (the rasterized fallbacks: gradients, shadows, colour
glyphs) keeps writing each raster directly, unhashed: each one is a new
surface drawn once, so caching would only cost time.

### Why SHA-256

The correctness bar says incorrect output is not allowed. A 64-bit hash
(`hash/maphash`, FNV) makes a collision, which would silently print the
wrong picture, unlikely but possible with no way to notice. SHA-256
makes it practically impossible and is in the stdlib. Cost: about
1.5 to 2 GB/s with the CPU's SHA extensions (amd64, arm64), so a
1000×1000 surface (4 MB) takes about 2 to 3 ms per `DrawImage`; the
first embed of the same surface (RGB conversion plus Flate) costs tens
of milliseconds, and a page is drawn once. Benchmarked in the build step
(`BenchmarkDrawImageHash`), with the numbers in the commit message.

### Docs

`Canvas.DrawImage` godoc gains: "Images are embedded once per distinct
content: drawing the same pixels again, from any surface, reuses the
embedded image, and a surface changed since it was last drawn is
embedded anew. The Document keeps no reference to src."

`Document` godoc gains the retention sentence: "It holds a small record
per embedded image, not the images."

The package doc's "Known limits" section is unchanged (this was never
listed there); the changelog gets a Fixed line: "pdfcanvas: a surface
redrawn between DrawImage calls is no longer printed with its old
pixels; identical images are embedded once."

## Migration

None. Signatures stay; output changes only where it was wrong (stale)
or wasteful (duplicates). Nothing for api-breaks.txt.

## Tests (build step)

- Stale: draw surface S, change one pixel in `S.Pix`, draw S again on a
  second page; the PDF has two image objects and page 2's image decodes
  to the changed pixel. Fails on main today.
- Dedupe: two distinct surfaces with equal pixels give one image object;
  equal pixels at different sizes (1×4 vs 2×2) give two.
- Sub-surface: a surface whose `Stride` is wider than `W*4`, with
  different bytes in the padding, hashes equal to its tight copy.
- Retention: after `DrawImage(S)` and dropping S, a finalizer on S runs
  (`runtime.GC` loop with a timeout), proving the Document lets go.
- Backdrop: pdfexport of a two-page widget tree with a blurred backdrop
  changes between pages; each page gets its own image.
- `-race` and the 386 build (hash over `[]byte`, no unsafe).
- Benchmark as above.

## Rejected alternatives

- **Opt-in `Canvas.DrawImageCached` with `DrawImage` uncached.**
  Correct, but every icon and image would be embedded once per draw
  unless the caller knows to opt in, and the cached variant keeps the
  stale bug for callers who mutate. Content keys give correctness and
  dedupe with no API.
- **Generation counter on `gfx.Surface`** (bump on every draw call).
  Misses direct writes to the exported `Pix`, and is a radlib change for
  one radui consumer.
- **Pointer key plus a cheap hash** (PLAN.md's first idea). Still
  retains surfaces and still embeds duplicates; the cheap hash has the
  collision problem above.
- **64-bit hash plus a byte compare against a kept copy.** Correct, but
  keeps a copy of every image's pixels: the retention problem again.
- **Dedupe inside radlib's `pdf.Writer.Image`.** Would help every
  writer user, but changes a radlib API's behaviour (two calls returning
  one `*pdf.Image`) and its cost for callers who never repeat images.
  Can be proposed separately for radlib if wanted.
- **Document-only fix** ("don't mutate a surface after drawing it").
  The decision rules it out, and our own `Root` backdrop breaks it.

## Open questions for review

1. SHA-256 versus a 128-bit non-crypto hash: sketch picks SHA-256
   (stdlib, collision-safe, fast enough). Say if the benchmark should
   gate it.
2. Should repeated raster fallbacks (`placeDevice`) also go through the
   cache? Sketch says no; equal shadows on many widgets could share,
   but hashing every raster costs on every fill with a gradient.

## Overlap

Checked 2026-12-09 against the other team's branches. Only
ui/widget-godoc touches gfx/pdfcanvas/pdfcanvas.go: godoc rewrites
(package doc paragraph, `Writer`, `Translate`, `Scale`, `ClipRect`,
`Clear`, `FillRect`, `Stroke`), none on `DrawImage`, the `Document`
struct or its cache. The implementation edits the `Document` struct,
`NewDocument` and `DrawImage`, so it should rebase on ui/widget-godoc
once that lands (doc-only conflicts at most). No branch touches
widget/root.go's backdrop code (ui/hidpi-keys changes root.go's key
handling only).
