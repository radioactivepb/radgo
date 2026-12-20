# The display list (image/gfx/displaylist)

Status: **API sketch, revision 2** (2026-12-09), after the first
independent review. `displaylist.go` has the planned package doc and every
type and signature; bodies panic. `example_test.go` is the quick start,
compiled but not run. This page is the **canonical description of the
display list**: web/layout, niton and radui-go `gfx/gpu/DESIGN.md` link
here instead of restating it.

## Pick-up notes (paused 2026-12-09 by Josh; review round 2 not finished)

Review items, state on this branch (radlib `sketch/displaylist`):
- DONE 1 Stale pointers: `//go:uintptrescapes` on `ffi.Call`, `Frame.Ptr`
  (heap escape plus keep-alive); the reviewer's probe is `TestStackMove`
  in `sys/ffi/dynlink` (fails 40/400 without the fix).
- DONE 2 errno is cleared and read inside the trampoline (`Frame.Errno`).
- DONE 3 PM conditions: Linux `sys/ffi` has the darwin API (Ptr, Bool,
  Reset, CString, MustSym, Deref); the shim is the opt-in
  `sys/ffi/dynlink`; real cgo variant under CGO_ENABLED=1; `go1.28` guard
  and `TestGoVersion`; `go list -deps` test and a static-binary test;
  `rc-check.sh` (passed go1.24.7, 1.25.0, 1.26.0, 1.27.0; go1.28rc1 not
  downloadable here); NOTICE (runtime/cgo, BSD; nothing from purego).
  OPEN: the go.mod line `toolchain go1.24.7` is proposed, not applied;
  radui's static test for `window` not written.
- DONE 4 No signal masking anywhere in the code. OPEN: radui DESIGN.md
  text still describes a masked render thread.
- DONE 5 Clip and scroll replay (property trees, viewport clips), edge
  pixel defined in Tolerance.
- DONE 6 Hostile input in the sketch: per-client namespaces, tree
  validation, quotas, sealed memfds, recomputed chunk hashes.
- DONE 7 Recorder: DrawMask, DrawShadow, ResetClip, SetTransform,
  SetAlpha, SetBlendMode; D5 is M.
- DONE 8 Text: PlaceGlyphs (uniform-scale rule, 1/64 px, quarter-px x),
  RasterizeColorGlyph via font/color.
- OPEN: the radui DESIGN.md revision (shader Go IR, Vulkan 1.3 and macOS 13
  defaults, de-risk steps, hardware check script, -race and glibc notes).

## Purpose

The display list is what a page (or a widget tree) paints, recorded as data
that a renderer draws later, possibly in another process. Josh: "GPU
rendering all the way baby", with the display list as the interface and
the CPU path only as the test oracle. Repo split (decided): the types and
the oracle live here; the GPU renderer that consumes them is radui-go
`gfx/gpu`.

- Imports: `image/gfx` (geometry, colour, oracle target), `font/sfnt` and
  `font/color` (glyphs, oracle only). No radui import, no cgo.
- Producers: niton's paint phase; radui widgets through a recording
  `gfx.Canvas` adapter (D5).
- Consumers: `radui/gfx/gpu` (product), `Replay` (oracle), `Scene.HitTest`
  (input routing and async scrolling), the transaction decoder in the
  browser process once renderers are sandboxed.
- Not for one-off CPU drawing into an image: use a `gfx.Surface`.

## Model

```
Scene (viewport size in device px, scale = device px per CSS px; browser-owned)
 └─ Client (one per producer: browser UI, each tab; own ID namespace and Quota)
     ├─ Store: images, fonts, paths (each with a generation)
     ├─ Pictures: immutable command streams, split into invalidation chunks
     ├─ property trees: Spatial (Transform | Scroll), Clip, Effect
     └─ Layers: one paint-ordered list; each Layer = (Picture, Spatial, Clip, Effect)
```

This is Chromium's "property trees plus paint-ordered layer list" model
(CompositeAfterPaint), not a tree of layers. It answers the review's
question about positioned descendants directly: what a layer moves with,
what clips it, and which group it is composited in are three independent
pointers, so

- a `position: fixed` element inside a scroller uses the root spatial node:
  painted in DOM order, neither scrolled nor clipped by the scroller;
- an absolutely positioned descendant whose containing block is above the
  scroller uses that block's spatial and clip nodes: not scrolled, not
  clipped by it, still painted in order;
- everything that does scroll with a scroller hangs under its `Scroll`
  node and is clipped by its `Viewport`, because in CSS whatever scrolls
  with a container is clipped by it.

Update costs: a scroll offset or an animated transform or opacity is one
small node in a Transaction (re-composite only, no re-raster); a changed
layer list is a few bytes per layer; a changed Picture is re-recorded and
diffed by chunk.

## Units, spaces and zero values

- Pictures, nodes, hit regions and glyph positions are **CSS px** in the
  space of the layer's spatial node. The root spatial space times the
  viewport scale is device space. Viewport size, damage, `HitTest` points,
  `DrawMask` offsets, `DrawShadow` lengths and quota areas are **device px**.
- The browser owns viewport size and scale (`Scene.SetViewport`); clients
  cannot set them. A client that records device px (radui widgets) puts a
  1/scale `Transform` node at its root.
- Zero values mean "no effect": `Matrix{}` is the identity, `Transparency`
  is 1 - opacity so zero is opaque, `LayerParams{}` is a plain group, IDs
  of 0 are the client's root nodes, `Paint{}` paints nothing.
- Pictures store float32. Producers keep coordinates small by giving tall
  content its own spatial nodes (one per tile of at most 16,384 CSS px),
  since float32 loses sub-pixel precision past about 2^20.
- Colours are straight 8-bit sRGB; blending and interpolation are
  premultiplied in sRGB-encoded space, as CSS and gfx define them.

## Commands

Recorded with `Recorder` (methods mirror `gfx.Canvas`), read with
`Picture.Visit`. The oracle column is what `Replay` does, which is the
definition.

| Command | Oracle (gfx) |
|---|---|
| Save, Restore, Concat, SetTransform, SetAlpha, SetBlendMode | same calls; SetTransform is relative to the Picture's base transform |
| ClipRect, ClipRRect, ClipPath | `ClipRect` (axis-aligned) or `ClipPath` |
| ResetClip | back to the Picture's base clip (the layer's clip), not the surface |
| PushLayer / PopLayer | `SaveLayer` / `SaveFilterLayer` with 1-Transparency / `Restore` |
| FillRect, FillRRect, FillPath, StrokePath | `FillRect` / `Fill` / `Stroke` |
| DrawBorder | per side, the side's trapezoid clipped to the ring; dashes and dots as paths; double, groove, ridge, inset, outset as two rings |
| DrawBoxShadow | `DrawShadow` of the spread rrect, clipped outside (or inside) the box with an even-odd path clip |
| DrawShadow | `DrawShadow` (gfx's own semantics, device px) |
| DrawGlyphs | `PlaceGlyphs`, then `DrawMask(RasterizeGlyph)` or the colour image; outline `Fill` when not atlas |
| DrawMask | `DrawMask` at the Picture origin's device pixel plus (x, y) |
| DrawImage | `Fill` of dst with a `Pattern` on level `MipLevel` for Smooth, `Nearest` for Nearest |
| BackdropFilter | `BackdropFilter(rrect path, f)` |
| HitRegion | ignored |

`Paint` is a closed sum with no pixel pointers (so it encodes). Filters
are data (`FilterOp`) because `gfx.Filter` is opaque; `Filter.Gfx(scale)`
converts. Not in v1: 3D transforms (the encoding is already 4×4),
`mask-image`, SVG filters beyond the CSS shorthands.

## Replay: the oracle algorithm

`Replay(c, scene)` is deterministic (no map iteration, no goroutines):

1. Clear to transparent. `device(n)` for a spatial node is
   `Scale(scale)` times the chain of local-to-parent maps from the root:
   `Matrix` for a Transform node, `Translate(-Offset)` for a Scroll node.
2. Walk the root client's layer list. An embedding layer recurses into the
   embedded client with its spatial, clip and effect as that client's
   roots.
3. Effects: keep a stack of open effect nodes. Before a layer, close
   (`Restore`) every open node that is not an ancestor of the layer's
   effect, then open each node from the stack top down to it: `Save`;
   apply the node's clip (step 4); `SetTransform(device(node.Spatial))`;
   `BackdropFilter` if set; `SaveFilterLayer(1-Transparency, Blend,
   Filter.Gfx(scale of node.Spatial))`.
4. Clips, for a layer or an effect: `Save`, then, outermost first, for
   each **Scroll ancestor** S of its spatial node: `SetTransform(device(
   S.Parent))` and `ClipRect(S.Viewport)`; then for each **clip node** from
   the root of its clip chain: `SetTransform(device(clip.Spatial))` and
   `ClipPath(shape)`. Each clip is in its own node's space, so a scroller's
   viewport stays put while its content moves (the first sketch applied
   the clip after the scroll translation; fixed).
5. The layer: `SetTransform(device(layer.Spatial))`, visit the Picture,
   `Restore`. After the last layer, close all open effects.
6. Blur sigmas are clamped to `Quota.MaxBlurSigma` (device px) here and in
   the GPU renderer alike.

`Apply` guarantees the shape Replay needs: one parent per node, no cycles,
depth at most `MaxTreeDepth`, 2D matrices, and contiguous effect subtrees
in the layer list.

## Text

One function decides placement for both renderers, `PlaceGlyphs(run,
toDevice)`:

- if `toDevice` is a uniform scale s plus translation (rotation and skew
  excluded), glyphs are **atlas glyphs**: device size = round(Size × s ×
  64) / 64, pen x snapped to the nearest quarter device pixel (`SubX`), y to
  the nearest whole one. So text at 1.5× zoom stays crisp atlas text
  rasterized at 1.5 × size;
- otherwise, or above 256 px device size, the run is drawn as outlines
  with `Fill` under the full transform (rotation, skew, non-uniform scale).

`RasterizeGlyph` (A8, font/sfnt outlines, `gfx.RasterizeMask`, the scheme
radui `text` uses today) and `RasterizeColorGlyph` (COLR v0/v1, CBDT, sbix
through font/color, premultiplied BGRA) are the only glyph rasterizers.
No hinting in v1 (lead PM default); hinting would change these two
functions, so both renderers would follow. Synthetic bold and oblique are
applied to the outline before rasterizing.

## Resources

- **Images**: BGRA8 premultiplied, A8 (masks), later RGBA16F. Colour
  conversion (`image/icc`) happens before `AddImage`. `UpdateImage`
  replaces a region and bumps the generation (animation frames,
  progressive decode). `MipChain` (2×2 box filter, premultiplied) and
  `MipLevel` (floor of log2 of the minification) are shared, so Smooth
  matches exactly: the GPU samples the same level with `textureLod`.
- **Fonts**: file bytes plus collection index; variation coordinates join
  the key once font/sfnt has variable fonts.
- **Paths**: interned copies, so renderers cache coverage by ID.
- **Lifetime**: removal is deferred until no Picture in the Scene or in a
  Transaction in flight names the resource (reference counts per ID).

## Hit testing

`HitRegion` is recorded in the paint stream, so regions inherit the exact
transforms, clips and viewports of what they cover, and paint order is z
order. `Scene.HitTest` walks the layer list front to back (reversed), maps the device
point through the inverse of `device(spatial)`, applies the clips and
viewports as in Replay, and reports (client, tag, local point). Scroll
routing uses the Scroll nodes' Viewport and ContentSize.

## Serialisation and hostile input

A sandboxed renderer process sends Transactions to the browser process,
which owns the GPU. Both ends are the same build, so the format is
internal, but the decoder treats every byte as hostile.

- Picture layout: four little-endian streams, `ops []byte`, `u32
  []uint32` (IDs, counts, enums), `f32 []float32` (geometry, colour), `blob
  []byte` (glyph and dash arrays, stops). Each opcode has a fixed operand
  shape, so `Visit` is an allocation-free switch, and encoding a Picture
  is a copy.
- Transaction framing: magic `RDL1`, Version, epoch, tagged sections
  (`u32 tag, u32 length`); unknown tags are errors.
- **Namespaces**: every ID is local to its Client; one client can neither
  name nor exhaust another's objects. Embedding another client is a
  browser decision (the browser's own client holds the `Embed` layers).
- **Validation** (`DecodeTransaction`, then `Client.Apply`): counts fit
  their streams, floats are finite, nesting within `Limits.MaxDepth`,
  every ID exists in the client's namespace or is added in the same
  transaction, each node has one parent and the trees are acyclic
  (checked by walking with a depth bound of `MaxTreeDepth`), node and
  layer counts within quota, matrices 2D, effect contiguity, epoch
  sequential. On any error nothing is applied.
- **Quotas** per client, cumulative (`Quota`): bytes of images, fonts and
  pictures, path points, nodes, layers, tree depth; per frame, the device
  area of offscreen groups and effects (`MaxOffscreenArea`); blur sigma is
  clamped to `MaxBlurSigma`.
- **Shared memory**: bulk pixels and font files may travel in memfds. The
  decoder accepts only fds sealed with `F_SEAL_WRITE | F_SEAL_GROW |
  F_SEAL_SHRINK` (checked with `F_GET_SEALS`; `sys/memfd` creates them), so
  the sender cannot change bytes after validation.
- **Chunk hashes** are never sent; the decoder recomputes them.
- Fuzz targets: `DecodeTransaction`; decode then `Apply` then `Replay` onto
  a small surface under a time budget.

## Invalidation and partial updates

- `BeginChunk(key)` splits a Picture; keys are the producer's stable
  identities (DOM node and paint phase). A chunk hash covers its encoded
  commands and the generations of resources it uses.
- `Client.Apply` returns device-pixel damage, merged to at most 8 rects
  (as `widget.Root` does):
  - replaced Picture: chunks added, removed, reordered or with a new hash
    damage their old and new bounds through the layer's `device(spatial)`
    and clips;
  - a changed node: the old and new device bounds of every layer under it;
    a scroll offset on a `LayerComposite` layer damages its viewport but
    needs no re-raster;
  - an updated image: the bounds of chunks that use it.
- Renderers key their caches on (client, PictureID, chunk key, hash) and
  resource generations; nothing asks them to invalidate explicitly.

## Tolerance

`Compare(want, got, tol)`: per channel, premultiplied 8-bit. An **edge
pixel** is a pixel of `want` with a pixel in its 3×3 neighbourhood
(clamped at borders) that differs from it by more than `MaxDelta` in any
channel: anti-aliased edges and steep gradients. Every pixel may differ by
`MaxDelta` (default 2), edge pixels by `EdgeDelta` (24), and at most
`MaxFraction` (0.1%) of pixels by more. The definition uses only `want`,
so it is deterministic and renderer-independent. Per-test overrides (wide
blurs) must say why in the test.

## Recording Canvas adapter (D5) for radui

`gfx.Canvas` maps onto the Recorder as follows; the hard parts are why D5
is **M**, not S:
- `Fill`, `Stroke`, `ClipPath` take `*gfx.Path`: the adapter interns paths
  by content hash per frame and frees unused ones.
- `DrawImage(*gfx.Surface)` and `Pattern` images need ImageIDs: an
  identity map from `*Surface` to ImageID, plus a content hash or an
  explicit "changed" call from widgets, because a Surface can be redrawn
  in place.
- `DrawMask` (radui text) becomes A8 images cached by mask pointer;
  `DrawShadow`, `SetAlpha`, `SetBlendMode`, `ResetClip` and
  `SetTransform` map one to one; `Clear` is a FillRect with blend Src.
- radui records device px, so its client root has a 1/scale Transform.

## Milestones (S < 1k lines, M 1-5k)

| # | Work | Size |
|---|---|---|
| D1 | Types, Recorder, Picture streams, Visit, Store, PlaceGlyphs, mips; tests | M |
| D2 | Replay with property trees; border, shadow, rrect geometry; colour glyphs; goldens checked against Chrome screenshots for borders and shadows | M |
| D3 | Client, Apply validation, quotas, chunks and damage, HitTest | M |
| D4 | Encoding, DecodeTransaction, sealed memfds, fuzzing | M |
| D5 | Recording `gfx.Canvas` adapter for radui | M |

D1 and D2 unblock GPU milestone G2; D3 and D4 run alongside it.

## Open questions

1. Glyph positions as float32 CSS px (current) or 26.6 fixed point?
2. Sticky positioning: a third `SpatialKind` later, or producer-side?
3. Out-of-band memory on macOS (Mach memory entries or POSIX shm) once the
   process split starts.
