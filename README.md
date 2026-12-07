# radui-go

From-scratch Go packages for native UI: windowing, input, a CPU rasterizer
and (later) text and widgets. Standard library and
[radlib-go](https://git.radon.win/radon/radlib-go) only, and
`CGO_ENABLED=0` always.

Targets: Linux on Wayland, and macOS. See [PLAN.md](PLAN.md) for the design
and roadmap.

| Package | Status | What it is |
| --- | --- | --- |
| `gfx` | Working | CPU rasterizer into a premultiplied BGRA framebuffer (Wayland `ARGB8888` layout). Paths with lines, quadratic/cubic Béziers and arcs; analytic anti-aliasing; non-zero and even-odd fills; strokes with miter/round/bevel joins and butt/round/square caps; rectangular clip stack; affine transforms; image drawing with bilinear filtering. `Surface` implements `image.Image`, `draw.Image` and the renderer-neutral `Canvas` interface. |
| `platform/wayland` | Working | Wayland client speaking the wire protocol over a Unix socket: message encoding, fd passing, object ids, roundtrips, and hand-written bindings for the core objects and xdg-shell. Seat, pointer, keyboard, output, fractional scale, viewporter, xdg-decoration and cursor-shape. Shared memory comes from `radlib-go/memfd`. |
| `platform/wayland/xkb` | Working | XKB text keymap parser (keycodes, key types, groups, virtual modifiers) mapping evdev keys to keysyms and characters, a full keysym name/Unicode table, and `xkb/compose` for X11 Compose tables (dead keys and the Compose key) with locale lookup and `~/.XCompose` includes. Moved from RadTerm, where it has run in daily use and under fuzzing. |
| `platform/xkb` | Working | XKB keymap parser and keyboard state: keysyms, levels, groups, virtual modifiers, Caps Lock and Control transformations, text output. Golden-tested against libxkbcommon for us, de, fr and us+ru. Being replaced by `platform/wayland/xkb`; `window` still uses this one until it is ported. |
| `platform/darwin` | Planned | Objective-C runtime bridge over `radlib-go/ffi`, then AppKit. |
| `window` | Working on Wayland | One cross-platform window and event API: explicit poll loop, CPU framebuffer in shared memory, keyboard (with layouts and repeat), pointer, scroll, HiDPI including fractional scale. Server-side decorations on KDE/wlroots, drawn client-side decorations elsewhere (GNOME, Weston). macOS backend is phase 4. |
| `text` | Planned | Glyph rendering, shaping and line breaking over `radlib-go/sfnt` and `radlib-go/unicode`. |

## Examples

    go run ./examples/demo                   # the API sketch: window, events, drawing
    go run ./examples/gfxdemo -o demo.png    # headless gfx sample
    go run ./examples/wlinfo                 # list Wayland globals, outputs and seats
    go run ./examples/wlsolid                # Wayland window, colour-cycling framebuffer
    go run ./examples/wlsolid -frames 120

## Building

Both repositories are private, so the Go tool needs to know not to use the
public proxy and how to authenticate:

    go env -w GOPRIVATE=git.radon.win
    # plus git credentials for git.radon.win, e.g. in ~/.netrc or a git credential helper
