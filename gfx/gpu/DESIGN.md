> EXPERIMENTAL design, WORK IN PROGRESS: not built; open questions decided at build time.

# gfx/gpu: GPU renderer API sketch

Status: **sketch for independent review** (2026-12-08). No code yet: the
renderer consumes radlib-go `image/gfx/displaylist` (branch
`sketch/displaylist`, its DESIGN.md), which radui cannot import until a
radlib release carries it. The Vulkan-loading prototype is on that radlib
branch under `sys/ffi/internal/linuxffi`.

Josh: "GPU rendering all the way baby." GPU is the product renderer, the
display list is the interface, the CPU path is the test oracle only.
macOS and Linux first-class, Windows must build, Go only, no cgo.

## Pick-up notes (paused 2026-12-09 by Josh; review round 2 not finished)

This file is still revision 1. The radlib side of round 2 is pushed on
radlib `sketch/displaylist`; its `image/gfx/displaylist/DESIGN.md` has the
per-item status (uintptrescapes, errno, PM conditions, clip and scroll
replay, hostile input, Recorder coverage, text) and is the canonical
display-list page. Open here:
- drop the "render thread with async signals blocked" plan (signals reach
  C threads through the extra M; the code masks nothing);
- the shim is now `sys/ffi/dynlink` (opt-in, cgo variant, pinned Go,
  rc-check.sh); no -race and glibc only for GPU binaries in v1;
- shaders in one Go IR emitting MSL and SPIR-V;
- defaults Vulkan 1.3 (Mesa 22+) and macOS 13; one HAL (decided);
- next de-risk: shm plus VK_EXT_external_memory_host on lavapipe, arm64
  TLS under qemu-user, dmabuf LINEAR on Josh's hardware under sway;
- the hardware check script outline; text per the displaylist PlaceGlyphs
  rule; a radui test that `window` stays static.

## Recommendations

1. **One thin internal HAL (`gfx/gpu/internal/hal`) over Vulkan and
   Metal**; batching, atlases, compositing and damage are written once
   above it. Both APIs have the same model (command buffers, pipelines,
   explicit sync), so the HAL is about 15 types. Not a public API.
2. **Linux: load libvulkan.so.1 through a Linux backend of radlib
   `sys/ffi`** that does runtime/cgo's job in Go assembly ("fake cgo").
   The prototype works here (below).
3. **Wayland: present dmabufs through our pure-Go `platform/wayland`**
   (`zwp_linux_dmabuf_v1`), not `VK_KHR_wayland_surface`, which needs
   libwayland-client's `wl_display*` and `wl_surface*`, objects our Go
   client does not have. Fallback: render into the `wl_shm` buffer.
4. **macOS: Metal over `sys/objc`**, rendering into IOSurface-backed
   textures shown by the present path `window` already has.
5. **Text: A8 coverage atlas** from the oracle's own glyph rasterizer.
6. **Paths: analytic shader primitives for what pages mostly draw, CPU
   coverage masks in an atlas for general paths.** Compute (Vello-like)
   later if needed; stencil-and-cover rejected.
7. **About seven small shaders**: MSL source compiled by Metal at run
   time; SPIR-V from a small Go SPIR-V builder in the repo. No offline
   tools.

## Shape

```
displaylist.Scene -> gpu.Renderer (shared Go) -> hal -> hal/vulkan | hal/metal
window.Window <- ExternalBuffer import and present (dmabuf, shm, IOSurface)

func NewDevice(opt Options) (*Device, error)
func (d *Device) NewRenderer(w *window.Window) (*Renderer, error)
func (r *Renderer) Render(s *displaylist.Scene, damage []image.Rectangle) error
func (r *Renderer) RenderOffscreen(s *displaylist.Scene) (*gfx.Surface, error) // tests
```

The app keeps the poll loop and calls `Render` when `!w.FramePending()`.

HAL: `Device` (NewBuffer with Device/Upload/Readback memory, NewTexture
in BGRA8/RGBA8/R8/RGBA16F, NewPipeline, NewEncoder, Submit with a
timeline `Fence` value, ExportTexture, Limits) and `Encoder` (BeginPass
with load op, SetPipeline, SetBindings, SetScissor, instanced Draw,
EndPass, CopyBufferToTexture, CopyTextureToBuffer). Vulkan 1.1 plus
`dynamic_rendering`, `synchronization2`, `timeline_semaphore` and
`push_descriptor`; Metal 2 on macOS 13+. One fixed binding layout (a
uniform buffer, an instance buffer, four textures).

## Vulkan without cgo: findings and prototype

The problem: a `CGO_ENABLED=0` Linux binary is static, makes threads with
`clone(2)` and points the thread pointer (FS, TPIDR_EL0) at Go's own TLS.
libvulkan and the drivers are glibc code: they need a glibc TCB on the
calling thread (errno, the stack guard at `%fs:0x28`, malloc arenas) and
start threads of their own.

Approaches:
- **Pure-Go ELF loader** mapping libvulkan ourselves: rejected. It must
  also load and initialise glibc (rtld internals, TLS layout, IRELATIVE
  ifuncs) and a driver's dependencies (lavapipe pulls in LLVM and
  libstdc++). That is writing ld.so.
- **Kernel DRM ioctls directly**: a GPU driver per vendor. No.
- **System ld.so plus a cgo-compatible runtime without cgo** ("fake
  cgo"): **chosen**. It is what github.com/ebitengine/purego does on
  Linux (its `internal/fakecgo`, which as I understand it came out of the
  earlier notti/nocgo experiment). The Go runtime keeps the needed
  symbols linkname-accessible *for* purego: Go 1.24 `runtime/cgo.go` and
  `runtime/cgocall.go` name it in "hall of shame" comments (`iscgo`,
  `set_crosscall2`, `cgocall`, `_cgo_setenv`). We write our own rather
  than import it.

The prototype (linux/amd64, 463 lines plus 360 of tests):
1. `//go:cgo_import_dynamic` makes Go's internal linker emit `PT_INTERP`
   and `DT_NEEDED libc.so.6`; ld.so sets up glibc and the main TCB first.
2. Assembly defines `_cgo_init`, `_cgo_thread_start`,
   `_cgo_notify_runtime_init_done` and `_cgo_pthread_key_created`; Go sets
   `runtime.iscgo` and the setenv hooks. With `_cgo_init` set, rt0 leaves
   FS alone and keeps `g` in the executable's static TLS block.
3. Each new M is a detached pthread (signals blocked while it is made,
   as runtime/cgo does), so every Go thread can run C.
4. Calls go through `runtime.cgocall`: a blocking C call releases its P
   like a system call, and stop-the-world does not wait on it.
5. The trampoline and `Frame` are sys/ffi's darwin/amd64 ones unchanged
   (same System V ABI).

Results here (Ubuntu 24.04, glibc 2.39, Go 1.24.7; I installed Mesa 25.2.8
`mesa-vulkan-drivers` for the test):
- `dlopen("libvulkan.so.1")`, `vkGetInstanceProcAddr`,
  `vkEnumerateInstanceVersion` (1.3.275),
  `vkEnumerateInstanceExtensionProperties`: 24 extensions including
  `VK_KHR_wayland_surface` and `VK_EXT_headless_surface`.
- `vkCreateInstance`, `vkEnumeratePhysicalDevices` ("llvmpipe (LLVM
  20.1.2, 256 bits)", API 1.4), `vkCreateDevice`, which started 10 driver
  threads made by C.
- With those threads alive, 200 SIGUSR1s to the process: delivered, no
  crash. 64 locked goroutines making 128k libc calls under GC pass; errno
  reads back through glibc TLS; `os.Setenv` reaches C `getenv`; a 500 ms
  `usleep` in C does not hold up `runtime.GC()`.
- Lavapipe has `external_memory_fd`, `external_memory_dma_buf`,
  `external_memory_host`, `timeline_semaphore`, `push_descriptor`; not
  `image_drm_format_modifier` or `external_semaphore_fd`.
- A call costs about 0.25-0.33 µs (getpid through cgocall, loaded
  machine). The renderer makes hundreds of calls a frame, not one per item.

What fake cgo implies:
- A binary that imports it is dynamically linked to glibc on Linux (musl
  untested). Only GPU users import it; `window` and tools stay static.
- It rests on unsupported runtime internals kept alive for purego; a Go
  release can break it. Run its tests first on every Go upgrade, both
  arches.
- `-race` on Linux needs cgo, so race runs of GPU code use
  `CGO_ENABLED=1` with the real runtime/cgo (the fake files are `!cgo`).
- Signals: driver threads inherit the creating thread's mask. Make device
  and queue calls from one render thread (`LockOSThread`) with async
  signals blocked, so driver threads never take Go's signals. Strays are
  handled through an extra M (shown above).
- No C-to-Go callbacks in v1: `pAllocator` NULL, no debug messenger
  (tests read validation output instead). Callbacks need `crosscall2`,
  `cgocallback` and `_cgo_bindm`: about 300 more lines of assembly per arch.

**Is sys/ffi on Linux a reasonable package? Yes, M** (1.5-2.5k lines with
amd64 and arm64 assembly and tests; L with callbacks): fake cgo per arch,
the darwin `Open`/`Sym`/`Frame.Call` API, the darwin arm64 trampoline
with generic AAPCS64 variadics (registers, not stack). Unproven: the
arm64 TLS-slot handling runtime/cgo does there (no arm64 host here).
Runtime risks: a C call that never returns pins an M; a crash in C kills
the process with a traceback that stops at the trampoline; C must run on
g0 pthread stacks (8 MiB), never goroutine stacks, which cgocall ensures.

**DRM/KMS + `VK_KHR_display`** serves displays without a compositor
(kiosks). Not needed for a desktop browser; the dmabuf code carries over.

## Device and swapchain per window

One `hal.Device` per process, on the GPU whose DRM node matches the
compositor's `linux-dmabuf` feedback main device. Per window, three
render textures (frames in flight) and their window-side buffers.

Additive `window` API, with no GPU types in `window`:

```go
type ExternalBuffer struct { FD int; Offset, Stride, Fourcc uint32; Modifier uint64; W, H int; IOSurface uintptr }
func (w *Window) BufferFormats() []BufferFormat // linux-dmabuf feedback
func (w *Window) ImportBuffer(b ExternalBuffer) (BufferID, error)
func (w *Window) PresentBuffer(id BufferID, damage []gfx.Rect, done SyncFD) error
func (w *Window) BufferBusy(id BufferID) bool   // until wl_buffer.release
```

- **Wayland.** Exportable images with a modifier from the compositor's
  list (`VK_EXT_image_drm_format_modifier`), else LINEAR. Sync: export a
  sync_file per frame (`VK_KHR_external_semaphore_fd`) and attach it with
  `DMA_BUF_IOCTL_IMPORT_SYNC_FILE` (Linux 6.0+), as Mesa's own WSI does;
  `wp_linux_drm_syncobj_v1` explicit sync where offered; last resort,
  wait on the fence before `attach`. Where dmabuf fails or the device is
  a CPU (lavapipe, CI), import the `wl_shm` memfd mapping with
  `VK_EXT_external_memory_host` and render straight into it. GNOME's
  client-side decorations, drawn into the shm buffer today, move to a
  `wl_subsurface` with its own small shm buffer. Fractional scale,
  viewporter and frame callbacks are unchanged.
- **macOS.** `MTLCreateSystemDefaultDevice` via sys/ffi, the rest via
  sys/objc. Targets are `newTextureWithDescriptor:iosurface:plane:` over
  the IOSurfaces `cocoaWindow` already rotates, so present stays
  `setContents:`. Completion without callbacks: poll
  `MTLSharedEvent.signaledValue` before handing a surface over (no
  completion-handler blocks). `CAMetalLayer` later for lower latency.
- **Windows** builds `gpu` with a stub returning `ErrUnsupported`; apps
  keep the CPU framebuffer there.

## Resource upload and lifetime

- An upload ring per frame in flight (mapped, 8 MiB, grows) for instance
  data, uniforms and pixels.
- Textures keyed by ImageID and generation; `UpdateImage` copies only its
  rect. LRU under a budget (256 MiB, or 1/4 of memory on integrated
  GPUs); evicted images re-upload from the Store.
- Frees wait for the timeline value of the last frame that used the
  resource. Layer textures (`LayerComposite`, scrollers) are cached by
  LayerID and re-rastered only where damaged.

## Text

| Option | Small text | Matches oracle | Cost |
|---|---|---|---|
| A8 coverage atlas | best (exact analytic AA) | identical masks | one entry per size and subpixel offset |
| SDF / MSDF | soft or wrong at 9-14 px, corner artifacts | no | one entry for all sizes |
| GPU outlines (Slug-like) | good | close | complex shaders, per-pixel curve cost |

Pages are mostly small text at a few sizes, and goldens must match the
oracle: **coverage atlas**. Key (font, glyph, size in 1/64 px, x subpixel
0-3); masks from `displaylist.RasterizeGlyph` (font/sfnt outlines, gfx
analytic AA, the scheme radui `text` uses today); 2048² R8 pages, shelf
packing, page eviction by last use; rasterized on worker goroutines.
COLR, CBDT and sbix go to an RGBA page. Glyphs over 256 px or under
non-translation transforms are drawn as paths; MSDF only if zoom
animations need it. No LCD subpixel AA.

## Paths

| Option | Verdict |
|---|---|
| Stencil-and-cover | AA needs MSAA (4x memory, edges unlike the oracle), two passes and a stencil clear per path. Rejected |
| CPU tessellation + AA fringe | Large CPU code, approximate fringes. Not needed |
| CPU coverage-mask atlas | Reuses `gfx.RasterizeMask`: matches the oracle, parallel, cached by PathID and scale. **v1** |
| Vello-style compute | Best at scale, but ~12 compute shaders written twice and hard to debug. Later, if SVG or canvas pages need it |

Rects, rrects, borders, box shadows (analytic Gaussian rrect shadow),
gradients, images and glyphs are instanced analytic primitives; rrect
clips are analytic; path clips are atlas masks. Shaders: `quad` (solid,
gradient ramp, image, rrect coverage, borders), `glyph`, `mask`,
`shadow`, `composite` (layers, opacity, separable blends), `blend`
(non-separable modes and filters on a backdrop copy), `blur`. About 1.5k
lines of MSL plus the same logic as SPIR-V builder calls.

## Images and colour

UNORM textures, not `_SRGB`: blending in sRGB-encoded space with
premultiplied alpha, as CSS and the oracle do. Colour conversion on decode
(`image/icc`); mipmaps on upload for `Smooth`. Wide gamut (v2): RGBA16F
targets with extended-range sRGB-encoded values, IOSurface or
`CAMetalLayer` tagged extended sRGB on macOS, `wp_color_management_v1` on
Wayland where present.

## Frame pacing and damage

Pacing stays in `window` (frame callbacks; the display-rate timer on
macOS). Damage is the Scene's rects plus those of the frames since this
buffer was last shown; we own the buffers, so the age is exact. Drawing
is scissored to it and the rects go to `damage_buffer`. Scrolling a
cached layer only re-composites. Async scrolling uses `Scene.HitTest`
and scroll property updates on the render thread. `wp_presentation`
timing later.

## Testing

- **Goldens vs the oracle**: each scene through `RenderOffscreen` and
  `displaylist.Replay`, then `displaylist.Compare` (2/255 interior, 24/255
  on AA edges, at most 0.1% over); mismatch images to `testdata/out/`.
  One scene file per command family, then page captures from niton.
- **Linux CI**: lavapipe through the shm path; validation layers when
  installed, never required. SwiftShader is an alternative ICD.
- **Dmabuf path**: lavapipe cannot test it (no modifiers); by hand on
  Intel or AMD under weston/sway until a GPU runner exists.
- **macOS**: Metal on Josh's Mac; offscreen tests need no window.
- **Fuzz**: random display lists through both paths within the tolerance.

## Milestones (S < 1k lines, M 1-5k, L 5-20k)

| # | Work | Size | After |
|---|---|---|---|
| G0 | radlib `sys/ffi` Linux backend, amd64 and arm64 | M | |
| G1 | hal/vulkan: device, buffers, textures, a pipeline, readback; SPIR-V builder | M | G0 |
| G2 | Renderer core: rects, rrects, gradients, images, scissor clips; goldens on lavapipe | M | G1, displaylist D1-D2 |
| G3 | Glyph atlas, path mask atlas, rrect and path clips | M | G2 |
| G4 | Groups, blend modes, filters, blur, shadows, backdrop | M | G3 |
| G5 | Wayland present: shm, then dmabuf, sync_file, subsurface CSD | M | G2 |
| G6 | hal/metal and macOS present; goldens on a Mac | M-L | G2 |
| G7 | Layer compositing, texture cache, damage, scrolling | M | G4, D3 |
| G8 | Performance on real pages; decide on compute paths | M | niton paint |

About L in total (15-25k lines).

## Risks

1. **Fake cgo breaks on a Go upgrade.** Its tests run first on every Go
   bump; keep it small and close to runtime/cgo.
2. **arm64 Linux TLS** under fake cgo is unproven here.
3. **Linux driver variety** (modifiers, implicit sync, NVIDIA's driver).
   Fallbacks (LINEAR, CPU wait, shm) keep it working, slowly; real
   hardware runs needed before claiming support.
4. **Two shader sources drift.** Same golden corpus on both backends.
5. **Text look** follows the oracle: hinting or macOS-style dilation
   would be a change to `RasterizeGlyph` for both paths.
6. **Atlas and image memory** on long pages: budgets are part of G3.
7. **No GPU in CI** beyond lavapipe; performance needs hardware.

## Open questions for Josh

1. One HAL over Metal and Vulkan (recommended) or two renderers?
2. Accept fake cgo (dynamically linked GPU binaries on Linux, runtime
   internals kept for purego) as the price of Vulkan without cgo?
3. Minimum targets: Vulkan 1.1 plus the extensions above (Mesa 2022 on),
   macOS 13+?
4. Lavapipe in CI plus your manual hardware runs enough for Linux sign-off?
5. Text: coverage atlas matching the CPU rasterizer, no LCD AA, no
   hinting: the right look for niton?
