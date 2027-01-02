# How package gpu works

For people who work on it. What it is for and how to use it is in the
package documentation (README.md).

## The parts

| Package | What it does |
| --- | --- |
| `gpu` | The `Renderer`. Opens the card in the background, one *surface* per window, tells `radui/window` when it can't draw. `engine.go`, `cards.go` and `renew.go` are for every system; `wayland.go`, `windows.go` and `cocoa.go` have what differs. |
| `internal/paint` | `gfx.Canvas` on a card: turns paths, pictures, text, shadows and filters into instances of quads. Holds the cache of masks, pictures and shadows. |
| `internal/device` | What `paint` needs from a card: frames, passes, textures, buffers and the programs. No graphics API in it. |
| `internal/vulkan` | `device.Device` with Vulkan 1.3. |
| `internal/d3d11` | `device.Device` with Direct3D 11, and the swap chain of a window. |
| `internal/d3d12` | `device.Device` with Direct3D 12, tried with `RADUI_GPU=d3d12`. |
| `internal/metal` | `device.Device` with Metal, for Apple silicon. |
| `internal/remote` | `device.Device` whose driver runs in a helper process, on Windows and macOS: both sides of it. |
| `internal/helper` | Turns the app's program into that helper. |
| `radgo/internal/chelper` | Calls C functions without cgo, in the helper process on Linux. |
| `internal/present` | Hands pictures to the Wayland compositor (`zwp_linux_dmabuf_v1`, `wp_linux_drm_syncobj_v1`). |
| `internal/stale` | What each of a window's pictures lacks. |
| `internal/wintest`, `internal/showtest` | Programs that test real windows and a compositor on a machine with a card. |
| `internal/edgetest` | Drags the corner of a real window on Windows and photographs its edge. |
| `internal/losetest` | Draws windows and logs who draws them, to try a real driver failure, sleep or a locked screen by hand. |

## Why a helper process on Linux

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
  CPU renderer and tries the card again later: soon at first, every ten
  minutes if it fails again and again.
- What the driver allocates stays in the helper.
- NVIDIA's driver keeps 32 bytes for each frame until its device is destroyed
  (#650), 7 MB an hour at 60 frames a second. When that comes to 50 MB and no
  window has drawn for 0.3 seconds (a caret blinks more slowly), the display
  opens the card once more in a second helper, copies the windows' canvases
  there through ordinary memory and ends the first (`renew.go`). The app draws
  nothing for it. The buffer on the screen stays until the window's next frame.
  An app that never rests gets the new helper at 200 MB, between two frames.
  Displays that share a card follow the first one that changed. A display that
  finds no moment for its new helper closes that after 10 seconds, so that
  there aren't two for long.

## The helper on Windows and macOS

There Go can call the system's libraries without cgo, but a driver that
crashes would still take the app along, and one that hangs would hold the UI
thread for as long as it likes: after a reset that can be a minute. So the
app starts its own program again (`internal/helper`; in Apple's App Sandbox
another one, see below), and `internal/remote`
stands for the card in the app. It is a `device.Device` like the others:
nothing above it knows of the helper.

- **`internal/helper` serves in its `init`**, before `main`. It imports
  little, but Go may set up other packages first (see README.md). The
  environment variable `RADGO_GPU_HELPER` makes the process a helper; it
  carries the numbers of two pipes' ends and is not passed on.
- **The first messages compare the versions of both sides**, since the
  program's file may have been replaced since the app started. Different ones
  don't work together: the driver runs inside the app then, as it does
  whenever no helper can be started. `RendererInfo.NoHelper` has the reason.
- **What a frame draws goes through shared memory, orders go through the
  pipes.** The app makes the memory, so it never waits for the helper to get
  more. The helper has the card read it directly if the driver can
  (`device.Importer`), or copies it.
- **The app doesn't wait for a frame.** `Submit` sends it off, and the answer
  comes later: that the driver has taken it, and how many frames the card has
  drawn by then. An error in between counts as the loss of the card.
- **The helper waits for the card only when the app asks**, which it does when
  it can't go on before a frame is drawn, and a moment after the last one.
  A thread that waits in the system for each frame cost three times as much
  processor time as the rest of the helper, because Go's runtime then looks
  after it every 20 µs.
- **Some orders are waited for.** The app does wait where it
  needs an answer: up to a second for a new texture or chain, up to 100 ms
  for the first picture of a new size, and for pixels that it reads. After
  one wait was in vain the next ones aren't tried until the helper says
  something. That is `device.ErrBusy`: the CPU draws the frame.
- **A hung driver is found by its silence.** The helper owes an answer to
  everything it gets. If it owes one and says nothing for four seconds (30
  with a software driver), or if the card alone is at work and needs more than
  ten, the app ends it. The time is counted in short
  steps, so that a computer that slept doesn't look like a hung driver.
- **Any end of the helper is a loss of the card**: the window goes on with
  the CPU renderer and tries again later, as on Linux. A window at rest is
  woken for that, since on Windows its picture may have gone with the helper.
- A driver that crashed or hung in a helper is not opened inside the app
  afterwards, also when no other helper can be started: the CPU draws then.
- `RADUI_GPU_HELPER=off` opens the driver inside the app, to compare.
  `RADUI_GPU_REMOTE=1` makes the tests of `gpu` and `internal/paint` draw
  through a helper, also on Linux, where apps never do.

## Windows

`internal/d3d11` calls the methods of Direct3D's COM objects in the helper
process. The swap chain is made there too, on the app's window: Windows allows
that for another process's window.

- **The swap chain is of the old kind** (bitblt model), for one reason: the
  CPU renderer has to be able to take over between two frames, and Windows
  never lets GDI draw again on a window that has had a chain of the newer
  kind (flip model). The price is one copy a frame on the card. `Present`
  doesn't wait for the screen; `radui/window/frameclock.go` times frames.
- **After a reset of the driver GDI waits too**, on each window that a hung
  driver still has its hands on, until the system has got rid of the helper.
  That can take ten seconds and more, and the app would wait with it. So until
  `WindowChain.Gone` another thread copies the CPU renderer's frames to the
  window, one at a time. If it has to wait, the app goes on, and its last frame
  is shown afterwards.
- **The helper knows of the screen's scale**, as the app does. If it didn't,
  Windows would tell its swap chain a smaller window at 150 %, and `Present1`
  would show a changed part of a frame at two thirds of its size. Only a real
  Windows shows that, with a scale set.
- **The helper leaves the app's messages alone.** DXGI can't hook the window
  procedure of another process, so what it does about Alt+Enter otherwise
  doesn't happen. Inside the app all calls of a chain are made on the UI
  thread, since DXGI sends the window messages.
- **Frames in flight** (`frame.go`, `ticket.go`): a frame's memory is used
  again once the card has drawn it, which an event for each frame says. A
  window is at most two frames ahead of the card. A card that doesn't
  finish a frame within seconds counts as lost, and so do all errors but
  a lack of memory.
- **While an edge is dragged** the UI thread waits for the card, up to
  100 ms, so that the frame is there when Windows shows the new size. What
  the window grows by is filled at once with the colour at its corner, or
  it would be black until then.
- **The canvas's texture can be larger than the canvas**, so that resizing
  doesn't make a new one for each size: use `Canvas.Resize`'s size, not the
  texture's.
- **The chain has the size of the window's content**, which at a scale such
  as 1.5 can be a pixel less than the framebuffer's. Windows would show a
  picture of any other size scaled, and so blurred.
- Windows leaves out frames while the screen is locked and doesn't say when
  that ends. The window then repeats the last one every second.
- See-through windows work as with the CPU renderer: Windows takes the alpha
  of a chain of this kind once `DwmSetClientAlpha` has told it to
  (`radui/window/wineffects_windows.go`).
- When an app comes to rest after a large frame, no other frame follows that
  would let go of its memory. So a timer gives back what wasn't used for 10
  seconds, and flushes: Direct3D 11 frees nothing before the next flush.
- `check.go` looks at each frame before the card gets it. Direct3D passes
  over most mistakes without a word.
- Popups stay on the CPU: they are layered windows, which need the picture in
  memory.
- The shaders are HLSL, compiled with Microsoft's compiler by
  `go run ./radui/gfx/gpu/internal/d3d11/compile` on Windows. A test fails if
  a source has changed since. They must stay the same as the GLSL ones.

### Direct3D 12
`internal/d3d12` draws the same frames with Direct3D 12. It is used only with
`RADUI_GPU=d3d12`, in 64-bit programs, and Direct3D 11 takes over where it
can't be opened (`internal/helper/helper_windows.go`).

- **Direct3D 11 shows the pictures** (`shared_windows.go`). A window that has
  had a frame of Direct3D 12 can never be drawn on by GDI again, as with the
  flip model. So the two share a texture on the same card: Direct3D 12 draws
  the window's picture there, and Direct3D 11 copies what has changed to its
  chain. Two fences that they share keep the order, on the card: the program
  waits for neither.
- **The shaders are Direct3D 11's**, byte for byte, but for those that copy.
- **The words of `Paints` are bound through a descriptor table**, not as a
  root descriptor. The compiled shader reads some of them before it knows
  that it needs them, at any index. Only a view in a table has its size
  checked; the other way drivers crash.
- **Textures share heaps of 16 MB** (`memory.go`), as a texture of its own
  needs a system call and at least 64 KB. Larger ones have their own memory.
  What a frame uses is let go once the card has drawn it, since Direct3D 12
  keeps nothing alive.
- **Copies to a target are drawn**, with two small shaders of its own: cards
  keep a target compressed only while it is drawn on. On a Radeon 780M that
  takes a sixth off a 4K frame that scrolls.
- **The app writes a frame's instances and words where the card reads them**,
  in memory that stays mapped. Texels are copied once more, because each row
  has to begin at a multiple of 256 bytes.
- The debug layer (`Options.Log`, and in every test if Windows has the
  feature "Graphics Tools") finds most mistakes.

## macOS

`internal/metal` calls Metal, a part of the system, through
`radlib/sys/objc`. That happens in the helper process (`internal/remote`).
Only Macs with Apple silicon have it: Intel Macs keep the CPU renderer.

- **A window's pictures are IOSurfaces** (`cocoa.go`) that become the
  contents of its layer, as the CPU renderer's do, so the two can take turns.
  A `CAMetalLayer` would be a second layer above that one, and it blocks
  when it has no picture free. `IOSurfaceIsInUse` says when the screen has
  given one back; nothing tells of it, so the window asks again after a
  millisecond while it waits.
- **The app makes the pictures and shows them; the helper only draws.** An
  IOSurface goes to the helper once, as a Mach port in a message
  (`internal/mach`), since a pipe can't carry one. So does the memory of a
  frame's streams. The two find each other without a name: what a process
  starts gets a copy of its exception ports, so while the app starts the
  helper it names a port of its own for the one kind of exception that macOS
  never raises (`EXC_RPC_ALERT`). `mach_ports_register` would be the plain way,
  but macOS fills those places anew at the start of each program. The kernel
  says which process a message came from.
- **Nobody waits for the card.** Once the driver has taken a frame over
  (`waitUntilScheduled`), the system lets the screen wait for it. The app does
  wait for that, a second at most: a picture that no driver has yet would be
  shown as it was before. That is so in both places where the driver can run.
  Metal's call itself has no limit. In the helper it may take for ever, since
  the app ends a helper that says nothing for 4 seconds. Without a helper
  another goroutine makes the call, and the window goes on without it: the CPU
  draws, no other window waits while the driver is stuck, and after the same 4
  seconds the card counts as lost. Other calls of Metal have no way out there if
  the driver hangs in them; only the helper has one for all.
- **A frame can have several command buffers**, as programs that are timed need
  their own. Each has only its own errors, so the ticket asks them all
  (`ticket.look`). A queue has room for 64 that aren't done and then waits
  without a limit, so timing stops before that (`recorder.roomy`).
- **The app, the helper and the card share memory**, so a frame's streams are
  Metal buffers over the memory that the app writes to
  (`newBufferWithBytesNoCopy`). Nothing is copied.
- **In Apple's App Sandbox** (`internal/remote/program_darwin.go`) an app may
  not register a name, which is why there is none. Its own program can't be the
  helper there: it is signed with `com.apple.security.app-sandbox`, and macOS
  ends a program that asks for a sandbox if it is in one already. With
  `com.apple.security.inherit` as well a program takes over the sandbox it was
  started in, but then it can't be started outside of one. So the app ships a
  second program, `gpuhelper`, which is signed so. Its version has to fit, but
  it is another program, so only the versions of radgo and Go are compared.
  If it is missing or doesn't start, the driver runs in the app.
- **Frames in flight** (`frame_darwin.go`, `ticket_darwin.go`): a shared
  event gets the number of each frame that is drawn. A command buffer keeps
  what it uses, so textures are let go at once.
- Metal ends the process over a mistake if its checks are on
  (`MTL_DEBUG_LAYER=1`), and does anything at all if not. So frames are
  checked before (`device/check.go`).
- The shaders are compiled from their source by the system when the card is
  opened, in about a quarter of a second the first time; the system keeps
  the result. They must stay the same as the GLSL ones.

## Video frames

`Canvas.DrawVideo` (`paint/video.go`) draws a `video.Frame` with one quad. The
program `Video` reads the planes as textures and turns them into colours with
the numbers of `internal/yuv`, which the CPU uses too, so both look the same.

- **Two textures, luma and chroma pairs.** Three planes are woven into two when
  they are uploaded, so there is one program for all frames. The formats are
  R8 and RG8, or R16 and RG16 for more than 8 bits. A card may lack those of
  16 bits: `Info.Has` says so, and then 8 bits of each sample are uploaded.
- **A few frames keep their textures** (films), so that a frame that is drawn
  again isn't uploaded again. At rest one stays.
- **Interlaced frames** show one of their two pictures. The shader makes up
  the rows between its rows, each from seven rows of the frame: fine detail
  from the picture's own rows, the rest also from those of the other picture.
  `vidframe.Rows` says which rows are kept, and `radlib/video/interlace.go`
  has the same filter for the CPU, with the reasons for it. The other picture
  of the frame (`Frame.Split`) uses the same textures (`vidframe.Whole`).
- **Without a copy** (`paint/share.go`): the system's decoders can leave a
  frame on the card (`decode.Options.KeepOnCard`). `internal/vidframe` has what
  other devices and processes need to open it, and a device that can is a
  `device.Sharer`. The painter keeps the textures by the memory's number, since
  a decoder fills a few by turns, and retains a frame until the card has drawn
  it. If it doesn't work, the frame is loaded and uploaded, and the painter
  doesn't try again.

| System | The decoder's memory | Goes to the driver as |
| --- | --- | --- |
| macOS | an IOSurface of VideoToolbox | a Mach port |
| Linux | an image for each plane, from the decoder's helper | a file descriptor for each |
| Windows | a texture of NV12 or P010, with a view for each plane | an NT handle |

On Linux and Windows both sides have to use the same card. `Info.Card` says
which one that is, and the decoder prefers the one that drew last
(`vidframe.DrawsWith`). A decoder gives a frame out when its card has written
it, so there is no fence between the two.

## HDR

While a window shows HDR video on a screen that is brighter than white, its
pictures are *wide*: floats of 16 bits. `hdr.go` decides when.

- **The canvas** (`paint/light.go`) then is a texture of RGBA16F that holds the
  same numbers as before, encoded as they always are, so blending and the
  edges of text come out the same. What is brighter than white has more than 1,
  colours outside of sRGB something below 0. Only the program `Video` writes
  such numbers, and only on the canvas itself: layers, filters and their results
  stay bytes. A program that reads what is below it clamps that first. The card
  would add up the blend mode `Plus` to more than white, so that one goes
  through the program `Composite`.
- **Tone mapping** is ours, with the curve of BT.2390 (`internal/yuv`), for the
  *headroom*: how many times as bright as white the screen can be. It works as
  for a screen without HDR, which is one with a headroom of 1. Light of 203
  cd/m² is white. So the compositor has nothing left to do, and all systems
  look alike.
- **The program `Encode`** turns the canvas and the border into the numbers that
  the screen gets, in one more texture of the size of the window, from which the
  chain's pictures are copied as ever. It is redrawn only where there is damage.
  On Wayland that is light itself with the primaries of sRGB, where a colour
  outside of them has numbers below 0. KWin makes all colours with these
  primaries more intense if the user has set that ("sRGB colour intensity",
  `sdrGamutWideness` in its source), and its protocol doesn't tell of it. With
  the primaries of BT.2020 the window would lose that when a film starts. Only a
  compositor that can't take light beyond white in this way gets PQ and BT.2020.
- **The curve.** These numbers say how much light is meant, so `Encode` has to know how
  much the usual numbers mean. KWin takes a surface without a description for
  one with a gamma of 2.2 and not for the curve of sRGB, which differs in the
  dark (`ColorDescription::sRGB` in its `core/colorspace.cpp`, seen in 6.7.5).
  The tests `TestEncodeKeepsColours` and `TestHDR` turn the numbers back in the
  same way and compare them to those of a usual window: greys are exact to half
  a step of 8 bits, and with PQ, whose primaries mix the three, every channel to
  a 170th of the brightest one.
- **On Wayland** (`present/color.go`) `color-management-v1` says what the screen
  can do, when a film first asks, and takes the description of our numbers. It
  is set or unset in the same commit as the first picture of the other kind, so
  no picture ever shows with the wrong one. Its luminance is no more than the
  screen's, so that the compositor leaves it alone.
- **On macOS** the pictures are IOSurfaces of floats, marked as having the
  numbers of sRGB that go on beyond white (`kCGColorSpaceExtendedSRGB`). Those
  are the canvas's own numbers, so nothing is encoded: the canvas is copied, as
  it is for usual windows. A Mac's screen has no light beyond white until some
  layer wants it (`render.Layer.SetBright`), and then gets there step by step,
  so the layer says so when a film asks for the headroom first, still with a
  usual picture, and no longer once the film is over (`wideChain.Rest`). The
  headroom is what the window's `NSScreen` says; it changes with the brightness
  that the user sets. The system maps no tones (`CAToneMapModeNever`).
- **On Windows** (`windowshdr.go`) only swap chains of the flip model have more
  than white, and GDI can never draw again on a window that has had one. So that
  chain is on a layer over the window (`d3d11.Layer`, DirectComposition), and
  the window below keeps its own. Windows lets only the window's own process
  make the layer, and the chain belongs in the helper: a handle of the layer's
  surface goes there. The layer is opaque, as what is below it is an old frame.
  So a translucent window has no HDR. It comes once it has a picture, and goes
  once the window below has the next frame, for which the window's thread waits,
  0.1 s at most. The numbers are light with the primaries of sRGB (scRGB), in
  which 1 is 80 cd/m². What the screen takes for white is the user's choice
  ("SDR content brightness"), and white in `Encode` is that, so the window stays
  as bright as the others. Windows tells nobody when it changes, so as long as
  there is a film another goroutine asks once a second (`lightNews`). Windows
  reads the numbers of usual windows with the curve of sRGB. Direct3D 12 has no
  HDR.
- **Changing** happens between two frames. The window shows the last picture
  until the first one of the other kind is there, and that one is drawn whole.
  The programs for targets of floats are made in the background before. Between
  two changes there is at least a second. Without the memory for it the window goes
  back to usual pictures.
- **The end of a film** shows in a frame that the app draws whole without one.
  Frames that draw a part don't say, so the app is asked for a whole one after a
  second of those, and then ever less often, down to one a minute, for a film
  that is paused.

`RADUI_HDR=off` turns it off.

## Programs of apps

Package `gfx/effect` has the card draw with programs that come from an app
(#709). It reaches the renderer through `internal/shade.Stage` and `Shop`, which
`paint.Canvas` and `paint.Painter` are (`paint/program.go`). Package shade has
read such a program and written it anew for the driver, so what gets here has an
end and stays inside its textures.

- `Device.NewProgram` comes back at once, and `Program.Done` says when the
  driver has made it. Nothing waits for that: an effect is drawn by the
  processor until then. `device.Run` draws a program over a whole texture.
- **Vulkan**: the driver is C code in the helper, which makes one call after the
  other. So a second helper, the maker, has the card open too and makes programs
  there. It hands them over as the data of a pipeline cache. If it crashes or
  doesn't get done, only the program is lost. It ends when it has nothing to do.
- **Direct3D 11**: `D3DCompile` of `d3dcompiler_47.dll`, a part of Windows, on a
  goroutine of the helper process. **Metal**: the system's compiler process.
- **Direct3D 12** has no programs; effects are the processor's work there.
- Programs are timed on the card, so that an effect gets smaller before it
  makes the desktop stutter. On Metal only a whole command buffer has a time,
  so a timed program gets its own.
- `Run.Ration` limits what a pixel may do; why is in `gfx/effect/DESIGN.md`. With
  it the card also counts the pixels that got done: an occlusion query on
  Vulkan and Direct3D, a visibility result on Metal. A Vulkan driver without
  exact counts gets no programs. `Run.Load` says what a pixel keeps that doesn't
  get done.
- **Blame**: when a card is lost, the programs that it may have been drawing or
  making are suspects, those of one effect together. On the next card suspects
  are on trial one after the other, while the rest are drawn by the processor,
  so the next loss says who it was. That one isn't given to a card again until
  the app ends. Five seconds without a loss end a trial. A suspect that isn't
  drawn for a second lets the next one have its turn. Who was there at three
  losses within five minutes is out too, trial or not. The Renderer gives a card
  up after four losses, so a bad effect doesn't cost a window its card.
- Where the helper is renewed (NVIDIA, see above), effects begin anew.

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

As on Wayland; for Windows see above, where the chain has one picture.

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
- On Wayland the card is the one the *compositor* uses. NVIDIA's takes no linear
  buffers, so drawing on another card is not possible there.
- A software driver (llvmpipe, WARP) is refused in windows, since the CPU
  renderer is faster. Tests allow it.

## Tests

`RADUI_GPU_TEST=need` makes the tests fail where there is no card or
software driver, instead of skipping; another value picks the card with that
in its name, `WARP` the software driver of Windows. With `VULKAN_HEADERS` set
to a copy of the Vulkan headers the struct layouts are checked against them.
Without Windows most of `d3d11` can be tried in Wine with DXVK and
Microsoft's `d3dcompiler_47.dll`. CI has only software drivers
(but for Apple's, which has no other) and no compositor that takes its pictures, so before a release run on a real
desktop, on each card:

    go test ./radui/gfx/gpu/...
    go run ./radui/gfx/gpu/internal/wintest
    go test -run xxx -bench . ./radui/gfx/gpu/internal/wintest

On a Mac set `MTL_DEBUG_LAYER=1` for the first two, and run
`RADUI_E2E=1 go test -run Cocoa ./radui/window` too. The last one draws
moving frames at 4K with the card and with the CPU. A 144 Hz screen leaves
6.9 ms for one.

The tests only pretend that a card is lost. To try the real thing, run

    go run ./radui/gfx/gpu/internal/losetest -out lose.txt

and meanwhile restart the driver (Win+Ctrl+Shift+B on Windows), turn the card
off and on in the Device Manager, lock the screen or let the computer sleep.
The windows have to stay, drawn by the CPU within about a second, and by the
card again after some seconds. The log says when that was, and why.
