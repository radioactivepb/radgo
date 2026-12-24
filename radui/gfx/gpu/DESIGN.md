# How package gpu works

For people who work on it. What it is for and how to use it is in the
package documentation (README.md).

## The parts

| Package | What it does |
| --- | --- |
| `gpu` | The `Renderer`. Opens the card in the background, one *surface* per window, tells `radui/window` when it can't draw. `engine.go` and `cards.go` are for every system; `wayland.go` has what differs. |
| `internal/paint` | `gfx.Canvas` on a card: turns paths, pictures, text, shadows and filters into instances of quads. Holds the cache of masks, pictures and shadows. |
| `internal/device` | What `paint` needs from a card: frames, passes, textures, buffers, 14 programs. No graphics API in it. |
| `internal/vulkan` | `device.Device` with Vulkan 1.3. |
| `internal/chelper` | Calls C functions without cgo, in a helper process. |
| `internal/present` | Hands pictures to the Wayland compositor (`zwp_linux_dmabuf_v1`, `wp_linux_drm_syncobj_v1`). |
| `internal/wintest`, `internal/showtest` | Programs that test real windows and a compositor on a machine with a card. |

## Why a helper process

A Vulkan driver is a C library. It needs the C library's loader, thread
local storage and threads, which a static Go program doesn't have, and which
can't be set up in it for good without cgo. So `chelper` writes a small ELF
program (a few hundred bytes, no Go in it) to a sealed memory file at run
time and starts it through the system's own `ld.so`. It does one thing: it
waits on a socket for a batch of C calls in shared memory, makes them, and
answers. A frame is one or two batches, so the detour costs about as much as
a system call.

- The helper gets the socket and the memory by inheritance, has no other
  descriptors and a small environment, and ends when the app does.
- Everything it writes back (sizes, offsets, handles) is checked before the
  app uses it. It isn't a sandbox: it runs with the user's rights.
- A driver that crashes takes the helper along, not the app. One that hangs
  runs into the limits in `vulkan/limits.go`. The window then draws with the
  CPU renderer and tries the card again later, a few times.
- What the driver allocates stays in the helper.

## Why the CPU still computes coverage

Edges look the same as in the CPU renderer because they are the same:
`gfx.Rasterizer.Runs` computes the coverage of a shape's edges, and the card
only blends it. Fully covered spans go to the card as rectangles. What takes
the CPU long, which is touching every pixel of a large area, is the card's
work: pictures, gradients, layers, blurs.

Rounding is done in the programs as `gfx.Surface` does it, so results agree
to within 2 of 255, blurs and shadows to within 3. The tests draw everything
twice and compare. Known to be worse: long chains of blurs and colour
matrices, in a few pixels.

## Frames

1. `BeginFrame` asks the surface whether the card is ready (a picture of the
   chain is free, and the card isn't frames behind) and returns its canvas.
   The canvas is a texture of the window's size that keeps its pixels, so
   only what changed is drawn. Scrolling copies.
2. `Present` copies what changed since each picture of the window's chain was
   last shown into the next free one, adds the window's own border and shadow
   as four strips, and attaches it. The compositor waits for the card's fence
   (explicit sync, or the kernel's implicit fences where there is none).
3. A picture is used again only when the compositor has released it.

Pictures stay on the card. Anyone may write to `Surface.Pix`, so only the
hash of the pixels tells whether the card has a picture. A large one has a
hash for each tile, and one that comes from the same memory as before is the
same as far as the tiles are that a drawing reads: a text cursor on a 4K
background doesn't cost a look at all of it (`paint/large.go`).

A `Renderer` opens the card once, also for several `window.App`s on
goroutines of their own (`cards.go`). Each App has its own `paint.Painter`,
so that one which stops in the middle of a frame keeps only its own pictures
from being freed. No App waits for the card with the device locked.

A window changes between the CPU renderer and the card only between two
frames, and paints everything then. When it goes back to the CPU and when it
tries the card again is the same on every system: `radui/window/render_common.go`.

## Things that are easy to break

- A texture that a frame uses may not be freed before that frame is sent
  off. `Canvas.holds` keeps the ones drawn later; `flush` sends off what is
  there and goes on in a new frame, so nothing kept from before it counts.
- The effects count as draws: software drivers run out of time on very long
  command buffers.
- The card is the one the *compositor* uses. NVIDIA's takes no linear
  buffers, so drawing on another card is not possible there.
- The software driver (llvmpipe) is refused in windows, since the CPU
  renderer is faster. Tests allow it.

## Tests

`RADUI_GPU_TEST=need` makes the tests fail where there is no card or
software driver, instead of skipping; another value picks the card with that
in its name. With `VULKAN_HEADERS` set to a copy of the Vulkan headers the
struct layouts are checked against them. CI has only the software driver and
no compositor that takes its pictures, so before a release run on a real
desktop, on each card:

    go test ./radui/gfx/gpu/...
    go run ./radui/gfx/gpu/internal/wintest
    go test -run xxx -bench . ./radui/gfx/gpu/internal/wintest

The last one draws moving frames at 4K with the card and with the CPU. A
144 Hz screen leaves 6.9 ms for one.
