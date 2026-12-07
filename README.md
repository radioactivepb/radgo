# radui-go

From-scratch Go packages for native UI: windowing, input and (later)
graphics and text. Standard library only, and `CGO_ENABLED=0` always.

Targets: Linux on Wayland, and macOS.

| Package | Status | What it is |
| --- | --- | --- |
| `wayland` | Working | Wayland client speaking the wire protocol over a Unix socket. Message encoding, fd passing, object ids, roundtrips. Hand-written bindings for `wl_display`, `wl_registry`, `wl_compositor`, `wl_surface`, `wl_shm`, `wl_shm_pool`, `wl_buffer`, `wl_callback`, and xdg-shell `xdg_wm_base`, `xdg_surface`, `xdg_toplevel`. `ShmFile` wraps `memfd_create` + `mmap`. |
| `ffi` | Untested | darwin only. Calls C functions without cgo: `dlopen`/`dlsym` via `//go:cgo_import_dynamic`, and amd64/arm64 assembly trampolines that load integer and float argument registers and stack slots, invoked through the runtime's libc call path. It compiles for both architectures but has not run on a Mac yet. |

## Examples

`examples/wlsolid` opens a toplevel window and presents a double-buffered,
colour-cycling framebuffer driven by frame callbacks.

    CGO_ENABLED=0 go run ./examples/wlsolid            # until the window is closed
    CGO_ENABLED=0 go run ./examples/wlsolid -frames 120

It has been verified against Weston 13 in headless mode.

## Planned

- `wayland`: binding generator over the protocol XML, `wl_seat` pointer and
  keyboard, cursor shape, fractional scale, clipboard.
- `xkb`: XKB keymap text parser (keycodes to keysyms and UTF-8).
- `objc`, `appkit`: Objective-C runtime and AppKit/CoreGraphics wrappers over `ffi`.
- `window`: one cross-platform window and event interface over both backends.
- `raster`, `truetype`: software 2D rasterizer, font parsing and glyph rendering.
- Later: GPU rendering, and Objective-C to Go callbacks on macOS.
