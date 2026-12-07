# radui-go

A native UI toolkit for Go, written from scratch: windows and input, a CPU
rasterizer, and text. It uses only the Go standard library and
[radlib-go](https://git.radon.win/radon/radlib-go), and every build is
`CGO_ENABLED=0`.

Nothing in it is specific to one application. It is layered so an app can
take as much as it needs: only the rasterizer (headless), a window with a
framebuffer, or text on top of both. Widgets come later.

Linux on Wayland works today. macOS is planned and not started.
[PLAN.md](PLAN.md) has the design, the roadmap and the place to pick up.

```
go get git.radon.win/radon/radui-go
```

Both repositories are private, so the Go tool has to be told not to use the
public proxy, and git needs credentials for git.radon.win:

```
go env -w GOPRIVATE=git.radon.win
```

## Rules

- **Never cgo.** No C compiler, no linked C libraries. Wayland is spoken
  over its socket, keymaps are parsed by our own XKB reader, fonts by
  `radlib-go/font/sfnt`.
- **No external dependencies.** Go standard library and radlib-go only.
- **General-purpose code lives in radlib-go.** Font parsing, Unicode
  algorithms, memfd and the C-call bridge are there, and radui-go imports
  them. Only UI code belongs here.
- **No global state.** Everything hangs off an `App`, a `Window`, a `Face`
  or a `Renderer` the caller created.
- **The app owns the loop.** Events are pulled with `Poll`. A callback
  layer may be added on top later; it will not replace polling.
- **HiDPI is visible.** A window reports its scale, framebuffers are in
  device pixels, and the app chooses how to use the scale.
- **Drawing goes through `gfx.Canvas`**, so a GPU renderer can be added
  later without changing apps.
- **`window` does not leak platform types.** Apps never import
  `platform/...`.

## Packages

| Package | Status | What it is |
|---|---|---|
| `gfx` | Working | CPU rasterizer into a premultiplied BGRA surface. Paths with lines, quadratic and cubic Béziers, arcs, ellipses and rounded rectangles; analytic anti-aliasing; non-zero and even-odd fills; strokes with miter, round and bevel joins and butt, round and square caps; a rectangular clip stack; affine transforms; image drawing with bilinear filtering; coverage masks for cached glyphs. Headless: it imports no window or platform code. |
| `text` | Working | Fonts (TrueType and CFF) with per-grapheme fallback, kerning, line wrapping (UAX #14), bidi reordering (UAX #9), alignment, ellipsis truncation, caret positions and hit testing, and a renderer with a glyph cache at quarter-pixel positions. Headless like `gfx`. |
| `window` | Working on Wayland | One window and event API for every platform: explicit poll loop, CPU framebuffer in shared memory, keyboard with layouts, compose sequences and repeat, pointer, scroll, cursors, and HiDPI including fractional scale. Server-side decorations where the desktop offers them, drawn decorations elsewhere. |
| `platform/wayland` | Working | Wayland client over the Unix socket: wire encoding, fd passing, object ids, and hand-written bindings for the core protocol, xdg-shell, seat, pointer, keyboard, output, fractional-scale-v1, viewporter, xdg-decoration and cursor-shape-v1. |
| `platform/wayland/xkb` | Working | XKB text keymap parser (keycodes, key types, groups, virtual modifiers) that maps keys to keysyms and characters, with the full keysym name and Unicode table. Came from RadTerm, where it is in daily use. |
| `platform/wayland/xkb/compose` | Working | X11 Compose tables: dead keys and the Compose key, locale lookup, `~/.XCompose` with includes. |
| `platform/darwin` | Not started | Only a package comment. It will hold the Objective-C runtime bridge over `radlib-go/sys/ffi` and the AppKit window backend. |

Dependencies point one way: `text` uses `gfx`; `window` uses `gfx`, `text`
(for title bars) and `platform/*`. `gfx` and `text` never import `window`,
so they work in tests, servers and image generators.

## A window

```go
package main

import (
	"log"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/window"
)

func main() {
	app := window.NewApp()
	w, err := app.NewWindow(window.Options{Title: "demo", Width: 800, Height: 600, AppID: "demo"})
	if err != nil {
		log.Fatal(err)
	}
	for app.Running() {
		for ev := range app.Poll() {
			switch e := ev.(type) {
			case window.KeyEvent:
				if e.Pressed && e.Key == window.KeyEscape {
					w.Close()
				}
			case window.TextEvent:
				log.Printf("typed %q", e.Text)
			case window.CloseEvent:
				w.Close()
			}
		}
		if w.Closed() {
			break
		}
		fb := w.Framebuffer() // *gfx.Surface in device pixels
		s := w.Scale()
		fb.SetTransform(gfx.Scale(s, s)) // draw in logical units from here on
		fb.Clear(gfx.RGB(30, 30, 30))
		fb.FillRect(gfx.Rect{X: 10, Y: 10, W: 200, H: 40}, gfx.RGB(80, 160, 255))
		w.Present()
	}
	if err := app.Err(); err != nil {
		log.Fatal(err)
	}
}
```

How the loop behaves:

- `Poll` returns the events that are ready. With nothing pending it sleeps
  until there is input, a window change, or the compositor is ready for the
  next frame after `Present`. A loop that draws every time round is
  therefore paced to the display. `PollTimeout` is the same with a limit on
  the wait.
- `Framebuffer` is the surface for the next frame. It holds an older frame,
  so redraw what you need. It is valid until `Present`.
- `NewApp` never fails directly. A connection error shows up in `Err` and
  from the first `NewWindow`, and `Running` is false.
- `CloseEvent` is a request. The window stays open until the app calls
  `Close`. `Running` turns false when the last window closes.

### Events

| Event | Meaning |
|---|---|
| `KeyEvent` | A key went down, up or repeated. `Key` is the key by meaning in the active layout (`KeyA`, `KeyF5`, `KeyEnter`), `Code` is the raw scancode, `Mods` the modifiers. |
| `TextEvent` | Text produced by typing, after the layout, modifiers, dead keys and compose sequences. Use this for text input and `KeyEvent` for shortcuts. |
| `PointerEvent` | Motion, enter and leave, in logical units relative to the content area. |
| `ButtonEvent` | A mouse button press or release with its position. |
| `ScrollEvent` | Scrolling in lines. `Precise` marks touchpad-style input. |
| `ResizeEvent` | New content size, in logical units and in device pixels. |
| `ScaleEvent` | New HiDPI scale. It may be fractional, such as 1.5. |
| `FocusEvent` | Keyboard focus gained or lost. |
| `CloseEvent` | The user asked to close the window. |

Sizes in `Options`, `Size` and pointer positions are logical units.
`FramebufferSize` and the surface are device pixels. `Scale` converts
between them.

A press inside the content area captures the pointer: while a button is
held, motion and the release are delivered to the app with content
coordinates even when the pointer is over the title bar or the border, so
a drag does not end early.

### Decorations

On desktops with server-side decorations (KDE, wlroots compositors) the
window asks for them through xdg-decoration and the desktop draws the
frame. Where that is missing or refused (GNOME, Weston) the window draws
its own: a title bar with the title and close, maximize and minimize
buttons, drag to move, double-click to maximize, a right-click window
menu, resize borders with matching cursors, and a soft shadow. The app
does not see any of it. Its framebuffer is the content area only.

## Drawing

```go
s := gfx.NewSurface(400, 200)
s.Clear(gfx.RGB(250, 250, 250))

p := gfx.NewPath().RoundRect(gfx.Rect{X: 20, Y: 20, W: 160, H: 90}, 12)
s.Fill(p, gfx.RGB(80, 160, 255))
s.Stroke(p, gfx.StrokeStyle{Width: 3, Join: gfx.RoundJoin}, gfx.RGB(20, 60, 120))

s.Save()
s.Translate(300, 100)
s.Rotate(math.Pi / 6)
s.FillRect(gfx.Rect{X: -40, Y: -40, W: 80, H: 80}, gfx.RGBA(240, 120, 40, 180))
s.Restore()

f, _ := os.Create("out.png")
png.Encode(f, s) // *Surface is an image.Image and a draw.Image
```

- **Pixel format.** A `Surface` stores premultiplied alpha in B, G, R, A
  byte order, which is Wayland's `ARGB8888` and what CoreGraphics takes
  directly. A window's framebuffer lives in the shared-memory buffer the
  compositor reads, with no conversion pass. `gfx.Color` itself is plain
  (not premultiplied) 8-bit RGBA.
- **Rasterizer.** Curves are flattened to lines within a tolerance of 0.1
  device pixels, and lines are accumulated as exact signed area per pixel.
  Anti-aliasing is analytic, with no supersampling.
- **Strokes** become fill geometry and are filled with the non-zero rule,
  so overlapping segments never cancel or leave seams.
- **State.** `Save` and `Restore` keep the transform and the clip.
  `ClipRect` intersects the clip with a rectangle in the current transform.
- **`Canvas`** is the interface with all of the drawing calls. `*Surface`
  implements it. Code that draws through `Canvas` will work with a GPU
  backend when there is one.
- `Paint` is a `Color` today. Gradients and patterns will implement it
  later.

## Text

```go
fonts, err := text.SystemFonts(400) // the desktop UI font, then fallbacks
if err != nil {
	log.Fatal(err)
}
face := text.NewFace(16, fonts...) // 16 logical pixels

l := face.Layout("Hello, שלום. A long line wraps at word boundaries.",
	text.Options{MaxWidth: 180})

r := text.NewRenderer() // keep one per app: it holds the glyph cache
r.DrawLayout(canvas, l, 20, 120, gfx.RGB(20, 20, 20))

x, top, bottom := l.Caret(5)    // where the caret sits before byte 5
i := l.Index(x, (top+bottom)/2) // and back from a point to a byte offset: 5
w := face.Advance("measure me") // width of one line
```

- A `Face` is a list of fonts at one size. Characters the first font lacks
  come from the next, chosen per grapheme cluster so a base letter and its
  marks stay in one font. `text.Open`, `Parse` and `ParseCollection` load
  specific files; `SystemFonts` finds the platform UI font and scans the
  font directories each time, so call it once.
- `Layout` breaks paragraphs at line separators, wraps at UAX #14
  opportunities, and reorders each line with the bidi algorithm. White
  space at a wrap hangs past the edge and never starts a line. A word wider
  than the line is split at grapheme boundaries. `Truncate` keeps one line
  and ends it with an ellipsis.
- `Options.Dir` sets the base direction. The default takes it from each
  paragraph's first strong character. `AlignStart` and `AlignEnd` follow
  that direction; `AlignLeft` and `AlignRight` do not.
- The `Renderer` caches glyph masks per font, size and quarter-pixel
  offset, so text at fractional positions stays sharp and repeated text is
  a blit. Under rotation or skew it fills the outlines instead. All sizes
  are logical; the canvas transform carries the HiDPI scale.

## Using the lower layers

`platform/wayland` can be used on its own, as `examples/wlsolid` and
`examples/wlinfo` do. The wire layer (`Conn`, `Encoder`, `Decoder`,
`Proxy`) moves messages and file descriptors; the protocol layer gives
typed requests and events. The connection is found the standard way:
`WAYLAND_SOCKET`, then `WAYLAND_DISPLAY` under `XDG_RUNTIME_DIR`.

`platform/wayland/xkb` turns the keymap text a compositor sends into
keysyms and characters, and `xkb/compose` follows Compose sequences. Both
are plain parsers with no Wayland dependency, so a terminal or a remote
desktop client can use them directly. Compose tables are found through
`XCOMPOSEFILE`, `~/.XCompose` and the locale (`LC_ALL`, `LC_CTYPE`,
`LANG`).

## Examples

```
go run ./examples/demo                 # window, events and drawing
go run ./examples/gfxdemo -o demo.png  # headless drawing sample
go run ./examples/wlinfo               # list Wayland globals, outputs and seats
go run ./examples/wlsolid              # bare Wayland window without the window package
```

`demo` and `wlsolid` take `-frames N` to exit after N frames, which is
useful under a headless compositor.

## Limits

- Text layout and hit testing are linear in the length of the text. A
  single 100,000-character word lays out in about 0.2 seconds.
- Rasterizer coordinates are clamped to about ±10⁹ device pixels, and
  non-finite coordinates are dropped, so hostile path data cannot index
  outside the surface.
- Fonts inherit the limits of `radlib-go/font/sfnt`: composite glyphs are
  capped in depth and total size.
- The glyph cache is an LRU with a byte budget (`Renderer.Budget`, 4 MiB
  by default). `Renderer.CacheSize` reports what it holds.

## Known gaps

- **macOS.** `platform/darwin` is a stub and `window` returns
  `ErrUnsupported` off Linux. This is phase 4 and needs a Mac to run on,
  because `radlib-go/sys/ffi` has never run on real Apple hardware.
- **Shaping.** There is no GSUB, so no ligatures and no contextual forms.
  Arabic and Indic scripts will not join or reorder correctly. GPOS is
  used for pair kerning only, so combining marks sit at their default
  positions. Latin, Greek, Cyrillic, Hebrew and CJK are fine.
- **Fonts.** No colour emoji (CBDT, sbix, COLR), no CFF2, and variable
  fonts render their default instance.
- **Window.** No clipboard, drag and drop, IME (text-input protocol),
  touch or tablet input, popups or child windows, or fullscreen API yet.
  `Present` damages the whole frame.
- **Pointer capture ends if the compositor says the pointer left** during a
  drag. The app then gets `PointerLeave` without a button release, so treat
  `PointerLeave` as the end of a drag.
- **gfx.** No gradients, image patterns, dashes or path-shaped clips yet.
  Text has no gamma correction or stem darkening, so light text on a dark
  background looks slightly thin.
- **No widgets.** `widget` is phase 7.

## Testing

```
go test ./...
go vet ./... && GOOS=darwin go vet ./...
```

The tests need no display. `window` is tested against a fake backend, and
the client-side decoration tests render into a surface.

| Area | Checked against |
|---|---|
| `gfx` | Exact coverage for known shapes, fill rules, stroke joins and caps, clipping and transforms; `FuzzDraw` for arbitrary path data. |
| `platform/wayland/xkb` | A golden suite of about 16,000 key, modifier and group results from libxkbcommon for the us, de, fr and us+ru layouts; fuzzed. |
| `xkb/compose` | The system Compose tables when present; fuzzed. |
| `text` | Kerned advances match `hb-shape` on the bundled test fonts. In review, 4,000 random layouts and 32,000 hit tests were compared between the fast paths and the straightforward ones. |
| `window` | The poll loop through a fake backend, keysym-to-key mapping, decoration hit testing and drawing, and pointer capture. Run end to end under headless Weston at scale 1 and scale 2. |

For an end-to-end run without a desktop, start a headless compositor and
point the examples at it:

```
weston --backend=headless --socket=wayland-t --idle-time=0 &
WAYLAND_DISPLAY=wayland-t go run ./examples/demo -frames 120
```

`--idle-time=0` matters: without it Weston stops sending frame callbacks
after a while and `Poll` waits forever. Setting `CSD_PNG=out.png` or
`TEXT_PNG=out.png` makes the decoration and text tests write what they
drew.

The two bundled test fonts in `text/testdata` are small subsets of DejaVu
Sans and Inter, with their licences beside them.

## Regenerating data

`platform/wayland/xkb/keysyms.go` is generated from the X.Org keysym
headers (`xorg-x11-proto-devel` on Fedora):

```
go generate ./platform/wayland/xkb
```

The xkb golden files are made by
`platform/wayland/xkb/testdata/golden/gen_golden.py`, which needs
libxkbcommon. Neither is needed to build or test.

## Working on radui-go

- Run `gofmt`, `go vet ./...`, `GOOS=darwin go vet ./...` and
  `go test ./...` before pushing. `-race` needs cgo and is not used.
- Work goes straight to `main`. Pull with `--rebase` first.
- New general-purpose code goes in radlib-go, then bump the radlib-go
  version in `go.mod`.
- Update [PLAN.md](PLAN.md) when a phase ends. Its "Where to pick up"
  section is the current state.
