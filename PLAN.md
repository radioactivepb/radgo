# radui-go plan

radui-go is a generic native UI toolkit for Go. Nothing in it is specific to
browsers or any one application. It is organized in layers so an app can use
as much or as little as it needs: just the rasterizer, a window with a
framebuffer, or eventually the widget toolkit.

## Ground rules

- **Pure Go, never cgo.** Every build is `CGO_ENABLED=0`.
- **No external dependencies.** Only the Go standard library and packages
  from [radlib-go](https://git.radon.win/radon/radlib-go).
- **General-purpose code lives in radlib-go.** Anything useful outside UI
  work (C calls without cgo, memfd, font file parsing, image codecs) goes
  there, and radui-go imports it.
- **No global state.** Everything hangs off an `App`, a `Window` or an
  explicitly created object. Two apps in one process must not interfere.
- **Explicit poll loop first.** The app owns the loop and pulls events.
  Callback-style APIs may come later as a layer on top, not a replacement.
- **HiDPI is visible.** A window reports its scale; framebuffers are in
  device pixels and the app decides how to use the scale.
- **The renderer sits behind an interface** (`gfx.Canvas`) so a GPU backend
  can be added later without breaking apps that draw through it.
- **Platforms:** Wayland on Linux and macOS. Others may come later; the
  `window` package must not leak platform types so a new backend is purely
  additive.

## Packages, bottom to top

| Package | Purpose |
| --- | --- |
| `platform/wayland` | Pure-Go Wayland client: wire protocol over a Unix socket, fd passing, shm buffers (via `radlib-go/sys/memfd`), `wl_compositor`, `xdg-shell`, `wl_seat`, keyboard, pointer, `wl_output`, and later fractional scale, cursor shape, clipboard and decorations. |
| `platform/wayland/xkb` | Our own XKB keymap text parser: keycodes to keysyms, modifier state, UTF-8 output. `xkb/compose` reads X11 Compose tables. (Done, from RadTerm.) |
| `platform/darwin` | Objective-C runtime bridge on top of `radlib-go/sys/ffi` (dynamic imports plus assembly trampolines for `objc_msgSend`), then `NSApplication`, `NSWindow` and an `NSView` that shows a CPU-drawn bitmap through CoreGraphics. |
| `window` | One cross-platform API over both platforms. Apps never import `platform/...`. |
| `gfx` | CPU rasterizer drawing into a premultiplied 32-bit framebuffer: paths, fills (non-zero and even-odd), strokes (joins, caps, dashes later), anti-aliasing, clipping, affine transforms, image blitting. |
| `text` | Glyph rasterization and caching on top of a TTF/OTF parser, basic shaping (cmap, kerning, later GSUB/GPOS basics) and line breaking. The font *file parser* is general-purpose and lives in `radlib-go/font/sfnt`; segmentation, line breaking (UAX #14), bidi (UAX #9) and normalization come from `radlib-go/unicode/...`. |
| `widget` | Later, optional: a minimal retained toolkit with layout, buttons, text input and scrolling. |

Dependency direction: `widget → text → gfx`, `window → gfx + platform/*`.
`gfx` and `text` never import `window` or any platform package, so they are
usable headless (tests, image generation, servers).

## API feel

```go
app := window.NewApp()
w, _ := app.NewWindow(window.Options{Title: "demo", Width: 800, Height: 600})
for app.Running() {
    for ev := range app.Poll() {
        switch e := ev.(type) {
        case window.KeyEvent:
        case window.ResizeEvent:
        case window.CloseEvent:
            w.Close()
        }
    }
    fb := w.Framebuffer() // *gfx.Surface
    fb.Clear(gfx.RGB(30, 30, 30))
    fb.FillRect(gfx.Rect{10, 10, 200, 40}, gfx.RGB(80, 160, 255))
    w.Present()
}
```

## Key technical decisions

- **Pixel format.** `gfx.Surface` stores premultiplied alpha in B, G, R, A
  byte order (a little-endian `0xAARRGGBB` word). That is exactly Wayland's
  `ARGB8888` and CoreGraphics' `kCGImageAlphaPremultipliedFirst |
  kCGBitmapByteOrder32Little`, so a window's framebuffer can live directly in
  the shared-memory buffer the compositor reads, with no conversion pass.
  `Surface` also implements `image.Image` and `draw.Image` (premultiplied
  `color.RGBA`) for interop with `image/png` and friends.
- **Rasterizer.** Paths are transformed, curves flattened to lines, and lines
  accumulated as exact signed area into a per-pixel buffer (the "signed area
  accumulation" approach used by modern font rasterizers). A prefix sum per
  row gives the winding coverage, and the fill rule is applied to it. This
  yields analytic anti-aliasing with no supersampling.
- **Strokes** are converted to fill geometry (positively oriented segment
  quads plus join and cap polygons) and filled with the non-zero rule, so
  overlaps never cancel or seam.
- **Clipping** starts as a rectangle stack; arbitrary path clips use a
  coverage mask later.
- **Wayland buffers.** Double (triple when needed) buffered `wl_shm` pool,
  frame callbacks for pacing, buffer release tracking, and damage tracking
  so `Present` only uploads what changed.
- **macOS bridge.** `objc_msgSend` has no fixed signature, so calls go through
  `radlib-go/sys/ffi`'s frame-based trampoline. AppKit must run on the main
  thread; `window.NewApp` locks the calling goroutine to the main OS thread
  on darwin and documents that it must be called from `main`.
- **Module access.** Both repos are private. Building outside this setup
  needs `GOPRIVATE=git.radon.win` and git credentials for git.radon.win.

## Roadmap

Each phase ends with tests passing and a working example where a display is
involved.

### Phase 0: layout and plan (done)
- Move general-purpose code to radlib-go (`ffi`, `memfd`).
- Move the Wayland client to `platform/wayland`.
- This plan; package stubs for `window`, `gfx`, `text`, `platform/darwin`.

### Phase 1: `gfx` core (headless, fully testable) (done)
- `Color`, `Rect`, `Point`, `Affine`; `Surface` with `Clear`, `FillRect`,
  `Fill`, `Stroke`, `DrawImage`; clip stack and transform.
- Path building: lines, quadratic and cubic Béziers, arcs, ellipses, rounded
  rectangles; flattening with a tolerance in device pixels.
- Anti-aliased scanline rasterizer with non-zero and even-odd rules.
- Stroker: miter, round and bevel joins; butt, round and square caps.
- Image blitting: copy, source-over, scaled and transformed with bilinear
  filtering.
- `Canvas` interface implemented by `*Surface`.

### Phase 2: Wayland input and output (done, except the binding generator)
- `wl_seat`, `wl_pointer` (enter, leave, motion, button, axis, frame),
  `wl_keyboard` (keymap fd, enter, leave, key, modifiers, repeat info).
- `xkb` keymap parser: keycodes, types, symbols, compat enough for
  modifiers and levels (done, moved from RadTerm, with `xkb/compose`);
  key repeat in the window layer.
- `wl_output` scale and `preferred_buffer_scale`, then
  `wp_fractional_scale_v1` and `wp_viewporter`.
- `xdg-decoration` for server-side decorations where offered.
- Binding generator over the protocol XML if the hand-written bindings
  start to sprawl.

### Phase 3: `window` on Wayland (done)
- `App`, `Window`, `Options`, events (`KeyEvent`, `TextEvent`,
  `PointerEvent`, `ButtonEvent`, `ScrollEvent`, `ResizeEvent`,
  `ScaleEvent`, `CloseEvent`, `FocusEvent`).
- Framebuffer living directly in shm (up to three buffers), `Present`
  paced by frame callbacks so `Poll` sleeps until the next frame is due.
- Integer and fractional scale (fractional-scale-v1 plus viewporter),
  key repeat, server-side decorations where offered, cursor-shape-v1 with
  a drawn fallback arrow.
- `examples/demo` matches the API sketch above.

### Phase 3b: client-side decorations (done)
- Server-side decorations are requested through xdg-decoration (KDE,
  wlroots). Where they are unavailable or refused (GNOME, Weston) the
  window draws its own: title bar with close, maximize and minimize,
  drag to move, double-click to maximize, right-click window menu,
  resize borders with matching cursors, and a soft shadow. Decorations
  share the app's shm buffer; the app's framebuffer is a view of the
  content area only.
- Title text comes from `text` with the system UI font (bold), centred
  and truncated with an ellipsis before the buttons.
- Later: damage regions from the app (`PresentRect`) instead of
  full-frame damage.

### Phase 4: macOS
- `platform/darwin`: objc runtime (`objc_getClass`, `sel_registerName`,
  `objc_msgSend` variants including struct returns), autorelease pools,
  `NSApplication`, `NSWindow`, a view backed by a `CGImage` built from the
  framebuffer, and an event pump that polls `nextEventMatchingMask`.
- `window` backend for darwin with the same events.
- First run of `radlib-go/sys/ffi` on real hardware: needs Josh's Mac.

### Phase 5: `text` (done)
- `radlib-go/font/sfnt`: TTF/OTF/TTC parsing: glyf and CFF outlines,
  cmap 0/4/6/12/13, metrics, GPOS pair kerning with legacy `kern`
  fallback, names, and `ReadInfo` for cheap scanning. Checked against
  fontTools/HarfBuzz goldens and fuzzed.
- `radlib-go/font/sysfont`: scans the platform font directories and
  matches family lists by weight and slant.
- `gfx`: `Mask`, `RasterizeMask` and `Canvas.DrawMask` for cached glyphs.
- `text`: `Font`, `Face` with per-grapheme font fallback, shaping (cmap
  plus kerning, bracket mirroring), `Layout` with UAX #14 wrapping,
  UAX #9 bidi reordering, alignment, ellipsis truncation, caret and hit
  testing, and a `Renderer` with an LRU glyph cache at 1/4 px subpixel
  offsets (outline fill fallback under rotation). `SystemFonts` loads
  the default UI font plus fallbacks. Kerned advances match hb-shape.

## Where to pick up (paused 2026-12-07)

Everything above is on main and tested. Next, in order:

1. Phase 4 (macOS). `platform/darwin` holds only `doc.go`. Build the objc
   bridge over `radlib-go/sys/ffi`, then AppKit and the darwin `window`
   backend, and `text.SystemFonts` on macOS (sysfont already knows the
   Library font folders). Needs Josh's Mac to run.
2. Text follow-ups, none blocking:
   - GSUB in `font/sfnt` (ligatures, Arabic joining forms, `ccmp`) and
     GPOS mark positioning; then use them in `text.Face.shape`.
   - CFF2 and font variations (default instances work for glyf fonts).
   - Colour emoji (CBDT/sbix/COLR) are not drawn.
   - `Layout` speed: `breakLines` shapes each segment twice and Layout
     shapes again (about 0.5 ms for 900 characters at 300 px). Shape once
     and slice.
   - Gamma or stem darkening for light text on dark backgrounds.
3. Left open by the review pass (2026-12-07), none blocking:
   - A `wl_pointer.leave` during a drag ends the pointer capture, and the
     app gets `PointerLeave` without a button release. Synthesizing the
     release, or documenting the contract per platform, is undecided.
   - `Present` damages the whole frame; `PresentRect` is still to do.
   - The review made wrapping, truncation and hit testing linear in the
     text length (`fitGraphemes`, one-pass caret table in `Index`). White
     space now never starts a wrapped line.
4. Phase 6 as listed below.

### Phase 6: polish and callbacks
- Clipboard and cursors on both platforms, IME hooks.
- Optional callback-driven loop on top of polling.
- Gradients and path clip masks in `gfx`.

### Phase 7: `widget` (optional)
- Retained tree, box layout, button, label, text input, scroll view.

### Later
- GPU renderer behind `gfx.Canvas`.
- Other platforms if wanted.
