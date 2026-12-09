# image/gfx/displaylist: API sketch

Status: **sketch for review** (2026-12-08). `displaylist.go` holds the
proposed types and signatures; every body panics. Nothing may import the
package until the sketch is approved. The GPU consumer is designed in
radui-go `gfx/gpu/DESIGN.md` (branch `sketch/gpu-renderer`).

## Why and where

Josh: "GPU rendering all the way baby", with the display list as the
interface and the CPU path kept only as a headless test oracle. Repo
split (decided): the display-list types and the oracle live here, in
radlib-go; the GPU renderer that consumes them lives in radui-go.

- Imports: `image/gfx` (geometry, colours, blend modes, oracle target),
  `font/sfnt` (glyph outlines, oracle only). No radui import, no cgo.
- Producers: niton's paint phase (DOM and layout to display list), later
  radui widgets through a recording `gfx.Canvas` adapter.
- Consumers: `radui/gfx/gpu` (product), `Replay` (oracle), `Scene.HitTest`
  (input routing without the main thread), and later an encoder that
  sends transactions from a sandboxed renderer process.

## Model

```
Transaction ──Apply──> Scene ──Replay──> gfx.Canvas (oracle)
    │                    │  └─────────> gpu.Renderer (product)
    │                    ├─ layer tree:  Layer{Transform, Clip, Opacity, Blend,
    │                    │               Filter, Backdrop, Scroll, Content, Children}
    │                    ├─ pictures:    PictureID -> *Picture (immutable commands)
    │                    ├─ properties:  PropertyID -> transform | opacity | offset
    └─ resources ──────> Store: images, fonts, paths (each with a generation)
```

Three levels, each with its own update cost:

1. **Properties** (scroll offset, an animated transform or opacity): a few
   bytes; no re-raster of any content, only re-compositing.
2. **Layers**: a node of the compositing tree. A layer's content is a
   `Picture` drawn in the layer's own space. Replacing a layer node is
   cheap; its Picture may stay.
3. **Pictures**: recorded drawing commands, immutable once `Finish`ed and
   named by `PictureID`. Replaced whole; chunks inside give finer damage.

Layers are created by the producer where the browser needs compositing
anyway: the root, scroll containers, `position: fixed`, elements with
`will-change`, animated transform or opacity, video, and canvas. Ordinary
opacity, blend and filter groups stay inside a Picture as
`PushLayer/PopLayer` (gfx `SaveLayer` semantics). Stacking-context paint
order is the producer's job: Children are already in paint order.

## Commands

All commands live in a Picture and are recorded with `Recorder`, read with
`Picture.Visit`. Oracle column: the `gfx.Canvas` call sequence `Replay`
issues; that sequence *is* the definition.

| Command | Data | Oracle |
|---|---|---|
| Save / Restore | | `Save` / `Restore` |
| Concat | 2D affine | `Concat` |
| ClipRect | rect | `ClipRect` (axis-aligned) or `ClipPath` (rotated) |
| ClipRRect | rect + 4 elliptical radii | `ClipPath(rrectPath)` |
| ClipPath | PathID | `ClipPath` with the path's fill rule |
| PushLayer / PopLayer | opacity, blend, filter, bounds | `SaveLayer` or `SaveFilterLayer` / `Restore` |
| FillRect, FillRRect, FillPath | geometry + Paint | `FillRect` / `Fill` |
| StrokePath | PathID + Stroke + Paint | `Stroke` |
| DrawBorder | outer rrect, 4 widths, colours, styles | per side: `Fill` of the side's trapezoid clipped to the ring; dashes and dots as paths; double, groove, ridge, inset, outset as two rings |
| DrawBoxShadow | rrect, offset, blur, spread, colour, inset | `DrawShadow` of the spread rrect, clipped to outside (or inside) the box with an even-odd `ClipPath` |
| DrawGlyphs | FontID, size, glyphs, colour, flags | per glyph `DrawMask(RasterizeGlyph(...))` when the transform is a translation; else `Fill` of the outline |
| DrawImage | ImageID, src, dst, sampling | `Fill` of dst with a `Pattern` (Nearest for `Nearest`) |
| BackdropFilter | rrect + filter | `BackdropFilter(rrectPath, f)` |
| HitRegion | tag + rrect | ignored |

Paint is a closed sum (colour, linear, radial, conic, image) with no
pointers to pixels, so it encodes; `ImagePaint` refers to an `ImageID`
and carries repeat and spacing for CSS backgrounds. Filters are data
(`FilterOp`) because `gfx.Filter` is opaque; `Filter.Gfx()` converts.

Deliberately absent from v1: 3D transforms and perspective (a later
`Layer.Transform3D`; Pictures stay 2D), `mask-image` (a later
`PushMask(ImageID|PictureID)`), text decorations (producer emits rects
and paths), SVG filters beyond the CSS shorthands, video (an `ImageID`
updated per frame is enough until the media stage).

## Numbers and coordinates

- The API takes `gfx` types (float64); Pictures store **float32**, which
  is what the GPU consumes. A float32 holds 24 bits of mantissa, so
  absolute page coordinates past about 2^20 px lose sub-pixel precision.
  Rule: a Picture's coordinates are relative to its layer; producers
  split very tall content (long documents) into tiles or child layers
  of at most 16,384 px each.
- Device pixels after the layer transforms, gfx's convention: pixel
  (x, y) covers [x, x+1) × [y, y+1); integer rect edges fill whole pixels.
- Colours are straight 8-bit sRGB (`gfx.Color`) in commands; blending
  and interpolation are premultiplied and in sRGB-encoded space, as CSS
  and gfx define them. Wide gamut adds a float colour form later (v2).

## State, clips and effects

- Save/Restore saves transform and clip. PushLayer saves them too and
  opens a group. They nest in any order but must balance within a
  Picture; `Finish` rejects unbalanced input, decoding rejects depth
  over `Limits.MaxDepth` (default 256).
- Clips only intersect. Rect clips under axis-aligned transforms are
  scissor rects on the GPU; rrect clips are analytic in shaders; path
  clips become coverage masks. Clip-out exists only inside primitives
  that need it (box-shadow).
- Layer-tree effects apply to the layer and its subtree as a group, in
  this order: transform, scroll translation, clip, filter, opacity,
  blend. `Backdrop` filters what is behind the layer inside its clip.

## Resources

- **Images** (`Store.AddImage`): premultiplied BGRA8 (gfx layout), A8, and
  later RGBA16F. Each has a generation; `UpdateImage(id, rect, ...)`
  replaces a region (GIF and APNG frames, progressive decode) and bumps
  it. Colour conversion (ICC, CMYK JPEG) happens before `AddImage`, with
  `image/icc`.
- **Fonts** (`AddFont(data, index)`): file bytes plus collection index;
  outlines come from `font/sfnt`. Variation coordinates join the key when
  sfnt supports variable fonts. `RasterizeGlyph` is the one glyph
  rasterizer (sfnt outline, `gfx.RasterizeMask`, quarter-pixel x
  positions like radui `text`), shared by the oracle and the GPU atlas so
  both start from identical coverage.
- **Paths** (`AddPath`): interned, so renderers cache tessellation or
  coverage by ID and the same SVG icon costs one upload.
- Removal is deferred: a resource is freed when no Picture in the Scene
  or in a transaction in flight names it (reference counts per ID,
  checked at `Apply`).

## Hit-test data

`HitRegion(tag, rrect)` is recorded in the paint stream, so it inherits
the exact transforms, clips and scroll offsets of what it covers, and the
paint order gives z order. `Scene.HitTest` walks layers front to back,
inverts transforms, applies scroll offsets and clips, and reports tags
with the local point. This lets the GPU side scroll and route wheel
events without asking the main thread. `pointer-events: none` is simply
no region.

## Serialisation

Goal: a renderer process sends Transactions to the browser process,
which owns the GPU. The format is internal (both ends are the same
build), but the decoder treats input as hostile.

- Picture encoding: four little-endian streams: `ops []byte` (one opcode
  per command), `u32 []uint32` (IDs, counts, enums), `f32 []float32`
  (geometry, colours as 4 floats only in v2), and `blob []byte` (glyph
  arrays, dash arrays, stops). Each command has a fixed operand shape per
  opcode, so `Visit` is a switch with no allocation. In memory the
  Picture is the same four slices, so encoding a Picture is a copy.
- Transaction framing: magic `RDL1`, Version, epoch, then tagged
  sections (resources, pictures, layers, removals, properties), each
  `u32 tag, u32 length`. Unknown tags are an error, not skipped.
- Bulk pixels and font files can go out of band: a section names a
  shared-memory region (a `sys/memfd` fd over SCM_RIGHTS on Linux; Mach
  memory entry or POSIX shm on macOS, later) plus offset and size.
  In-process use passes slices and never copies.
- Validation in `DecodeTransaction`: every ID must exist (or be added in
  the same transaction), operand counts must fit the streams, floats must
  be finite, nesting is bounded, and `Limits` cap bytes, commands, path
  points, glyphs and image pixels. Fuzz targets: `DecodeTransaction`,
  and decode-then-`Replay` onto a small surface with a time budget.

## Invalidation and partial updates

- A Picture is split into **chunks** by `BeginChunk(key)`. The producer
  picks stable keys (DOM node id and paint phase). A chunk's `Hash` covers
  its encoded commands and the generations of the resources it uses.
- `Scene.Apply` computes damage in device pixels:
  - a replaced Picture: diff chunks by key; a chunk that was added,
    removed, moved in order or changed hash damages its old and new
    bounds, mapped through the layer's current screen transform;
  - a changed layer node or property: the layer's old and new screen
    bounds (clipped), except a pure scroll offset change on a layer with
    a cached texture, which damages the viewport but needs no re-raster;
  - an updated image: the bounds of chunks that use it.
- Rect lists are merged to at most 8 (as `widget.Root` does) and handed to
  the renderer with the epoch, so it can combine them with buffer age.
- The renderer keeps whatever caches it likes keyed by (PictureID, chunk
  key, hash) and resource generations; the display list never asks it to
  invalidate anything explicitly.

## CPU oracle replay contract

`Replay(c, scene)` must be deterministic (no maps iterated, no goroutines
whose order matters) and is the specification:

1. Clear to `Background`. Walk the layer tree depth-first in Children
   order. For each layer: `Save`; `Concat(Transform)`; translate by
   `-Scroll.Offset` for its children and content; `ClipPath(Clip)`;
   `SaveFilterLayer(Opacity, Blend, Filter)` when any effect is set;
   `BackdropFilter` first if set; visit Content; recurse into children;
   `Restore`s.
2. Each command maps to the gfx calls in the table above. Property values
   override the stored layer values.
3. Glyphs use `RasterizeGlyph` with the pen x rounded to the nearest
   quarter pixel and y to a whole pixel, exactly like radui `text`.
4. Out-of-range input that `Finish` or `DecodeTransaction` would reject
   never reaches Replay; Replay returns an error rather than panicking.

Additions this needs, none of them in `image/gfx` itself: a per-corner
elliptical rrect path builder, the border and box-shadow geometry, and
repeat-with-spacing tiling, all in this package. `gfx.Canvas` already
has everything else (path clips, filter layers, all blend modes, shadows,
backdrop filters, masks).

`Compare(want, got, tol)` defines the tolerance the GPU goldens use:
`MaxDelta` for interior pixels (default 2/255 premultiplied, for
rounding), `EdgeDelta` for anti-aliased edge pixels (default 24/255) and
`MaxFraction` of pixels allowed over it (default 0.1%), with a mismatch
image for test artifacts. Per-test overrides are allowed for blur and
gradients and must be justified in the test.

## Milestones (sizes as in PLAN: S < 1k lines, M 1-5k)

| # | Work | Size |
|---|---|---|
| D1 | Types, Recorder, Picture streams, Visit, Store; unit tests | M |
| D2 | Replay oracle with border, shadow, rrect geometry; goldens checked by eye and against Chrome screenshots for borders and shadows | M |
| D3 | Layer tree, Scene.Apply, chunks and damage; HitTest | M |
| D4 | Encoding, DecodeTransaction, limits, fuzzing; out-of-band memory on Linux | M |
| D5 | Recording `gfx.Canvas` adapter for radui widgets | S |

D1 and D2 unblock the GPU renderer's first milestone; D3 and D4 can follow
in parallel with it.

## Open questions

1. Layer-tree transforms: 2D affine only in v1 (CSS 3D waits), agreed?
2. Should glyph positions be float32 in user space (current sketch) or
   26.6 fixed point to make quarter-pixel snapping exact on both sides?
3. Out-of-band memory on macOS: Mach memory entries or POSIX shm? Only
   matters once the process split starts.
4. Producer layering policy (which elements get a Layer) belongs to
   niton; this package only needs it documented there.
