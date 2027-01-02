# RadUI (radgo)

Versions: RadLib and RadUI have radgo's version. How the old repos' versions map to it: ../MIGRATING.md.

**RadUI** is a Go UI toolkit built on [RadLib](../radlib/README.md), a Go library that extends the standard library in directions that favor building all sorts of applications: formats, networking, crypto, system integration, text and media. RadUI shares its ideas.

**Promises**

- **Pure Go, no CGO.** `go build` is all you need. Native OS features are reached through Go-only bindings, never a C toolchain.
- **Stable APIs.** Semantic versioning, strictly kept: nothing breaks within a major version, and breaks are rare, batched and documented. The exceptions are packages and names marked Experimental, which say so in their documentation and may change in a minor release ([API.md](../API.md)).
- **Feels like the standard library.** Same naming, error handling and `io` interfaces, so it sits beside stdlib code without friction.
- **Cross-platform desktop.** Linux (Wayland, with X11 supported but untested), macOS and Windows, on amd64 and arm64, and on 32-bit x86 where FFI allows. RadUI supports macOS on Apple silicon as it does Linux; what on Windows is Experimental or untried is listed under [Windows](#windows).
- **Documented and tested.** Every package has docs, most have runnable examples, and tests run in CI on Linux, macOS and Windows.
- **Few dependencies.** RadUI uses only the Go standard library and RadLib. Builds stay small, auditable and reproducible.
- **MIT licensed.**

**Design: primitives, not a framework**

RadLib and RadUI aim to be the solid ground an app is built on, not the app's architecture. They cover what most applications reach for, plus plenty of nice-to-haves, but stop short of the kitchen sink: a feature gets in when it's broadly useful *and* composes with the rest. When something is a matter of taste, they give you the pieces and let you decide. RadUI's observable values and bindings (`widget.Value`, new in 0.3), for example, make MVVM straightforward without requiring it, so MVC, a single state store or plain callbacks work just as well ([docs/mvvm.md](docs/mvvm.md)). Interfaces stay small so you can supply your own parts, defaults are sensible, and where it costs nothing the APIs leave room for directions they don't take yet.

A native UI toolkit for Go, written from scratch: windows and input, a CPU
rasterizer, text, and a retained widget toolkit. It uses only the Go standard library and
[RadLib](../radlib/README.md), and every build is
`CGO_ENABLED=0`.

Nothing in it is specific to one application. It is layered so an app can
take as much as it needs: only the rasterizer (headless), a window with a
framebuffer, text on top of both, or the widgets.

Linux on Wayland works today: used on KDE Plasma, and tested without a
screen on GNOME's Mutter, sway and Weston. On sessions without Wayland, `window` falls back to a pure-Go X11 backend (input methods through IBus, drag and drop); by decision it is covered only by automated tests and is untested on real machines. macOS on Apple silicon is supported, like
Linux: it has run on macOS 27 with input methods and drag and drop, its
tests run on GitHub's Macs and passed on a real one before 0.7.0, the
clipboard test apart, and its accessibility adapter (NSAccessibility) is
tested in-process and with VoiceOver. What is not yet proven is named
under Known gaps. Intel Macs are compiled and vetted only.
Windows is **supported**: it is tested on GitHub's Windows
machines and on Windows 11 PCs; [Windows](#windows) lists the parts
that are not.
New to RadUI? [The tour](../docs/tour/README.md) builds a small app in nine
short steps. Looking for how to do something? The [cookbook](../docs/cookbook.md) maps
tasks to packages and examples; [docs/apps.md](../docs/apps.md) says how to
lay out an app.

```
go get git.radon.win/radon/radgo
```

The repository is private, so the Go tool has to be told not to use the
public proxy, and git needs credentials for git.radon.win:

```
go env -w GOPRIVATE=git.radon.win
```

API conventions for radgo (RadLib and RadUI) are in [API.md](../API.md).

## Requirements

The module's minimum is Go 1.24 (the `go` line in go.mod), but build and
release with Go 1.26.12 or newer: older standard libraries have known
vulnerabilities that govulncheck reports in code this module calls.
go.mod sets `toolchain go1.26.12`, so with the default `GOTOOLCHAIN=auto` an
older Go downloads and uses 1.26.12 for builds in this repository; CI runs
the same version. That line has no effect on modules that import this one,
so apps should set `toolchain go1.26.12` (or newer) in their own go.mod.

## Where to start

The packages form layers; take the highest one that fits and ignore
the rest.

| Area | Packages | Start here when |
|---|---|---|
| Widgets | `widget`, `widget/icon`, `widget/syntax`, `widget/spellcheck`, `widget/lspedit`, `widget/pdfexport`, `widget/print`, `widget/tray`, `widget/terminal`, `widget/terminal/keymap`, `widget/chart`, `widget/updateprompt`, `widget/emojipicker`, `widget/inspect`, `widget/dock`, `widget/videoview`, `widget/playerview`, `widget/effectview`, `widget/widgettest` | you are writing an application window: forms, lists, editors, dialogs. Read the `widget` package doc (its Threading and Zero values sections first), then run `go run ./examples/gallery`, which shows every widget with its code. [docs/mvvm.md](docs/mvvm.md) shows how to structure a screen as model, view-model and view. |
| Windows and input | `window` | you draw everything yourself (a canvas, a game, a terminal) and want a native window, input events and a framebuffer. |
| Drawing | `gfx`, `gfx/pdfcanvas` | you need 2D graphics without a screen: images, PDFs, tests. |
| Moving pictures | `gfx/effect` | small programs give each pixel its colour: music visualizers, animated backgrounds. `widget/effectview` shows them in a window; try `go run ./examples/visualizer`. |
| Graphics card | `gfx/gpu` | your windows animate large areas, pictures or blurs: one option has the graphics card draw them (Linux with Wayland, Windows, and Macs with Apple silicon). |
| Text | `text` | you measure and draw text yourself, on a `gfx` surface or in a custom widget. |
| Accessibility | `a11y` | you draw your own interface with `window` and must describe it to screen readers; `widget` users get it for free. |
| Platform | `platform/wayland`, `platform/wayland/staging`, `platform/wayland/xkb`, `platform/wayland/xkb/compose`, `platform/darwin` | you are working on a `window` backend. Apps never import these. |

[docs/desktop-tasks.md](../docs/desktop-tasks.md) lists by task what a
desktop app gets ready-made, such as `DocumentController` for opening,
saving and "Save changes?".

Every package's doc says what it is for, when not to use it, and has a
short quick start; `go doc` on it is the reference.

## Rules

- **Never cgo.** No C compiler, no linked C libraries. Wayland is spoken
  over its socket, keymaps are parsed by our own XKB reader, fonts by
  `radlib/font/sfnt`.
- **No external dependencies.** Go standard library and radlib only.
- **General-purpose code lives in radlib.** Font parsing, Unicode
  algorithms, memfd and the C-call bridge are there, and radui-go imports
  them. Only UI code belongs here.
- **No global state.** Everything hangs off an `App`, a `Window`, a `Face`
  or a `Renderer` the caller created.
- **The app owns the loop.** Events are pulled with `Poll`. A callback
  layer may be added on top later; it will not replace polling.
- **HiDPI is visible.** A window reports its scale, framebuffers are in
  device pixels, and the app chooses how to use the scale.
- **Drawing goes through `gfx.Canvas`**, so the CPU renderer, the graphics
  card (`gfx/gpu`) and PDF pages all take the same calls.
- **`window` does not leak platform types.** Apps never import
  `platform/...`.

## Packages

**Stable and experimental.** The Experimental packages are `platform/darwin`, `platform/wayland/staging`, `gfx/effect`, `widget/videoview` and `widget/playerview` (new in 1.3), `widget/effectview` and `gfx/gpu/gpuhelper` (new in 1.4) and, all new in 0.3, `widget/chart`, `widget/dock`, `widget/emojipicker`, `widget/inspect`, `widget/lspedit`, `widget/print`, `widget/terminal`, `widget/terminal/keymap` (new in 0.7), `widget/tray` and `widget/updateprompt`: they are outside the compatibility promise. Experimental packages may change in any release and graduate one at a time in a minor release (see [API.md](../API.md), "Stability and experimental packages"). Every other package is **Stable**: from 1.0.0 it changes only in compatible ways until the next breaking release. "Experimental" for a platform in the table below means its behaviour there is unverified, not that the API may change.

| Package | Status | What it is |
|---|---|---|
| `gfx` | Working | Aliases of radlib's `image/gfx` (radui's rasterizer, moved there so other radlib packages can draw), so the two packages share one set of types. CPU rasterizer into a premultiplied BGRA surface. Paths with lines, quadratic and cubic Béziers, arcs, ellipses and rounded rectangles; analytic anti-aliasing; non-zero and even-odd fills; strokes with miter, round and bevel joins and butt, round and square caps; a rectangular clip stack; affine transforms; image drawing with bilinear filtering; coverage masks for cached glyphs. Headless: it imports no window or platform code. |
| `text` | Working | Fonts (TrueType and CFF) with per-grapheme fallback, OpenType shaping through `radlib/font/shape` (ligatures, Arabic joining, mark positioning, kerning), line wrapping (UAX #14), bidi reordering (UAX #9), alignment, ellipsis truncation, caret positions and hit testing, and a renderer with a glyph cache at quarter-pixel positions. Headless like `gfx`. |
| `window` | Working on Wayland, macOS and Windows; X11 fallback on Linux (input methods through IBus, drag and drop; untested on real machines) | One window and event API for every platform: explicit poll loop, CPU framebuffer in shared memory, keyboard with layouts, compose sequences and repeat, pointer, scroll, cursors, HiDPI including fractional scale, clipboard and primary selection, drag and drop, IME, native file dialogs, the desktop's dark mode and accent colour, and `App.Post` for other goroutines. Server-side decorations where the desktop offers them, drawn decorations elsewhere. |
| `widget` | Working | Retained widget toolkit: flex rows and columns, grids and forms, split views, light and dark themes made from design tokens that follow the desktop, buttons, labels, checkboxes, switches, radios, sliders, spin boxes, progress bars and spinners, text fields and areas (selection, undo, IME, clipboard, dropped text and files), a code editor on `radlib/text/buffer` (line numbers, highlighting, indentation, large files), virtual lists, tables with sortable and resizable columns, trees, tabs, menus and menu bars, context menus, dialogs, dropdowns, tooltips, scroll views, images, timers and animations. Also date and colour pickers, rich text, a Markdown and document view, reorderable lists, toolbars, status bars, search fields, toasts and expanders. |
| `gfx/effect` | Experimental | Pictures that small programs draw anew for each frame, in the language of WebGL and Shadertoy (a part of GLSL ES 3.00), with layers that read their own last picture for trails and tunnels, uniforms, rows of data such as a spectrum, and pictures. radgo compiles the programs itself. The graphics card draws them in a window with a gpu renderer (Vulkan, Direct3D 11, Metal), and the processor on all its cores elsewhere, both in fewer pixels when a frame would take too long. |
| `gfx/pdfcanvas` | Working | A `gfx.Canvas` over a page of `radlib/doc/pdf`: vector paths, fills, strokes and clips, text as real text in embedded font subsets, images; gradients, shadows and colour emoji placed as sharp images. |
| `gfx/gpu` | New in 0.5: Linux with Wayland; 0.6: Windows, and macOS on Apple silicon; 0.7: the driver in a helper process there too; 1.4: also in Apple's App Sandbox | Draws windows with the graphics card without cgo: with Direct3D 11 on Windows, Metal on macOS and Vulkan 1.3 on Linux. The driver runs in a helper process, so the app survives when it crashes or hangs. Turned on by the app with `window.Options.Renderer`; on Linux popups use it too. The CPU renderer takes over where there is no fitting card or the driver fails. |
| `widget/pdfexport` | Working | Prints any widget tree to PDF across pages: breaks between lines and blocks (no widows or orphans, headings kept with what follows), DocView headings as bookmarks, clickable links, page numbers and custom page decorations. |
| `widget/spellcheck` | Working | Spell checking for `TextArea` and `RichEditor` (a `TextStyler`): wavy underlines from Hunspell dictionaries via `radlib/text/spell`, a context menu with fixes and "Add to Dictionary", URLs skipped, an `Ignore` hook for code. |
| `widget/syntax` | Working | Syntax highlighting for `TextArea` and `CodeEditor` (a `TextStyler`) and for `MarkdownView` code blocks, from TextMate grammars and VS Code themes via `radlib/text/highlight` (16 bundled languages). |
| `widget/lspedit` | **Experimental.** New in 0.3 | Language-server features for `CodeEditor` over `radlib/net/lsp`: diagnostics as gutter marks and wavy underlines, colours from semantic tokens, completion with imports and snippets, hover text, signature help, go to definition, find references, rename, formatting and quick fixes; from 0.6 also pulled diagnostics, folding, symbols of the file, and inlay hints and code lenses for an app that turns them on. A `Workspace` runs one server for many editors and restarts it after a crash. Checked against gopls. |
| `widget/tray` | Experimental | Opt-in tray glue over `radlib/sys/tray` and `sys/notify`: a tray icon whose menu shows `MenuItem`s and `Action`s and follows their state, callbacks and notification clicks on the UI goroutine, the macOS tray polling done for you, and `NewBadge`: a count, progress bar and urgent flag on the app's dock, task bar or launcher icon over `sys/launcher` (Unity LauncherEntry on Linux, tested on a private bus; on Windows and macOS run by test and not looked at). |
| `widget/terminal` | Experimental | Terminal widgets over `radlib/text/vt`: `View`, an interactive terminal on a `sys/pty` program or any stream (keys through `vt/keys`, mouse reports, IME, bracketed paste, OSC 52 set only through a callback), and `Output`, a read-only view of ANSI-coloured output (build logs, commands run without a pty) that follows new output with a scroll lock, takes writes from any goroutine with a bounded queue, and has selection, copy, OSC 8 links and FindBar search. Checked with headless tests and a real pty on Linux, on GitHub's Windows and macOS machines, and by hand on Windows 11 and macOS (0.3). |
| `widget/terminal/keymap` | Experimental | New in 0.7: `window`'s key events as the keys and modifiers of `radlib/text/vt/keys`, for terminals that take their keys from a window themselves |
| `widget/videoview` | Experimental | New in 1.3: `View` shows the picture of a `radlib/media/player` Player, or pictures that the app makes, at the pace of the display, with the player's subtitles over it, those of ASS scripts with all of their styling. |
| `widget/playerview` | Experimental | New in 1.3: `PlayerView` is a whole video player, `widget/videoview` with controls over the picture: seek bar with chapters, play, volume, subtitles, speed, sound track, full screen, and keys for all of it. They fade away while a video plays. Checked with headless tests and an X11 window; no real machine yet. |
| `widget/effectview` | Experimental | New in 1.4: `View` shows an effect of `gfx/effect` at the pace of the display. It rests while it can't be seen, and stands still when the user wants less motion. |
| `widget/chart` | Experimental | Charts for dashboards and monitors, drawn with the Painter: `LineChart` (lines or areas over a numeric or time axis, crosshair tooltip, keyboard stepping, live scrolling with `Axis.Span`, "Copy data"), `BarChart` (grouped or stacked, vertical or horizontal, thinned category labels), `Sparkline`, `Gauge` (dial or ring with threshold levels and words, read as a progress bar) and `Donut` (up to 8 slices, the rest folded into "Other"), over `Series`, a bounded buffer of points that several charts can show at once. Ticks fall on round numbers or calendar steps, labelled in the Root's locale (`intl/number`, `intl/datetime`); light and dark `Palette`. Checked with headless and golden tests only. |
| `widget/print` | Experimental | Prints a widget tree or a PDF through the system print dialog: the XDG Print portal on Linux (works in Flatpak), the chosen paper becoming the page size. On Windows `Widget` shows the common print dialog and draws the pages through GDI as images (not yet run on Windows), and `PDF` returns `ErrUnavailable`, as Windows cannot print a finished PDF. On macOS both show the system's print panel, with a preview of the pages, as a sheet on the window, and PDFKit prints; they need an open `window.App`. |
| `widget/updateprompt` | Experimental | The update prompt for `radlib/app/update`: a release offered as dialogs or as a `Banner`, with release notes, Skip, Later and Install, download progress with Cancel, Retry on failure and "Restart now"; a release with no download (`update.Forge`) gets "Open release page" instead of Install. Skipping and scheduling are left to the app. |
| `widget/dock` | Experimental | Dock panels for IDE-style editors and CAD apps: tab groups and splits around an optional central widget. The user drags a tab or a group's grip onto a tab strip, a group's side, the center's sides or the window's edge (a tinted area shows where), or uses the group's menu; F6 moves between groups. A panel dragged out of the window, or floated from the menu, gets a tool window of its own, which holds tab groups and splits as the dock does (splits new in 0.6), and docks again when dragged back; with `Options.Floating` set to `FloatWindowsOrInside` it floats inside the dock where the host has no windows (new in 0.6). The layout (`Layout`) is plain data for the app's settings, with floating windows' size and place, and is checked against depth, node and window limits when restored. With `Options.AutoHide`, panels can be unpinned to strips on the start, end and bottom sides, from which they slide out over the content and are pinned back (new in 0.6; checked with headless tests only). With `Options.Documents` the center area holds documents as panels that the app adds and removes while it runs, in tab groups the user can split (new in 0.6, checked with headless tests only). With one `Link` in the `Options` of several windows' docks, panels move between those windows (new in 0.6; `examples/dockwindows`; checked with headless tests and an X11 window test). Checked with headless tests and window tests; floating panels were tried by hand on Windows 11, macOS and Fedora KDE Plasma (Wayland) (0.3); other Linux desktops are untested. |
| `widget/emojipicker` | Experimental | An emoji picker panel: search in the app's locale, category bar, recently used emoji, a skin tone choice and keyboard use. It inserts at a text widget's caret or reports the pick. Emoji the installed fonts cannot draw are hidden. |
| `widget/inspect` | Experimental | A debugging overlay an app attaches to a Root and toggles with Ctrl+Shift+I: widget outlines, Tab order, the widget under the pointer with its type, constraints, margin, padding and accessibility node, repainted areas flashed, and frame times. Takes no input. |
| `widget/widgettest` | Working | A headless test harness for apps: a Root on an offscreen host with a fake clock and bundled fonts; find widgets by role and accessible name, click, drag, scroll, type, press keys and send input-method updates, run frames and timers, check text, focus, selection and pixels, and compare with golden PNGs within a tolerance. No display needed. |
| `widget/icon` | Working | 43 vector line icons (`icon.Search`, `icon.Delete`, ...) for buttons, menu items and toolbars, with `Lookup` by name. |
| `a11y` | Working on Linux and macOS; Windows experimental | Accessibility: a platform-neutral tree of nodes (roles, names, states, actions, values, text) and an AT-SPI adapter that serves it over D-Bus to screen readers such as Orca, sends change events, and passes their requests back. On macOS an NSAccessibility adapter serves the same tree (tested in-process; tried with VoiceOver on macOS 27), and on Windows a UI Automation adapter (tested against a fake UI Automation core and on GitHub's Windows machines; on Windows 11 Narrator has read a document and followed typing, NVDA has not been tried); elsewhere `Open` returns `ErrUnsupported`. `widget` builds the tree; `widget.Run` connects it. |
| `platform/wayland` | Working | Wayland client over the Unix socket: wire encoding, fd passing, object ids, and hand-written bindings for the core protocol, xdg-shell, seat, pointer, keyboard, output, data device, fractional-scale-v1, viewporter, xdg-decoration, cursor-shape-v1, primary selection, text-input-v3, xdg-foreign-v2, xdg-activation-v1, xdg-dialog-v1 and, Experimental, linux-dmabuf-v1, presentation-time and linux-drm-syncobj-v1. `ShmImage` and `Pointer.SetCursorImage` (Linux) put a still image, such as an XCursor frame from radlib's `image/xcursor`, in a wl_shm buffer and show it as the cursor. |
| `platform/wayland/staging` | Experimental | Hand-written bindings, on `platform/wayland`'s raw layer, for xdg-toplevel-icon-v1, ext-background-effect-v1, xdg-session-management-v1, KDE's org_kde_kwin_blur and wlr-layer-shell-unstable-v1. Wire-tested against the protocol XML. Session management and a window blur have run from radui against KWin (KDE Plasma 6.8); no other compositor has been tried. Layer surfaces have run on headless sway 1.9 and 1.12 and KWin 5.27 and 6.7. |
| `platform/wayland/xkb` | Working | XKB text keymap parser (keycodes, key types, groups, virtual modifiers) that maps keys to keysyms and characters, with the full keysym name and Unicode table. Came from RadTerm, where it is in daily use. |
| `platform/wayland/xkb/compose` | Working | X11 Compose tables: dead keys and the Compose key, locale lookup, `~/.XCompose` with includes. |
| `platform/darwin` | Experimental | Objective-C runtime bridge over `radlib/sys/ffi` (message sends with struct arguments and returns, autorelease pools), classes defined at run time whose methods `ffi.Stub` answers (`DefineClass`, `SetReply`, `Recorded`), IOSurface, and keyboard layout translation. Live tests pass on macOS 27 arm64 and on amd64 under Rosetta. |
| `internal/wltest` | Tests | Drives a wlroots compositor from tests: virtual pointer and a fake input method. |

Dependencies point one way: `text` uses `gfx`; `window` uses `gfx`, `text`
(for title bars) and `platform/*`; `widget` uses all of them. `gfx` and `text` never import `window`,
so they work in tests, servers and image generators.

## A window

```go
package main

import (
	"log"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	app := window.NewApp()
	defer app.Close()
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
- `FramebufferAge` says how old that frame is: 1 means the last one
  presented, 2 the one before, 0 unknown contents. An app that tracks
  what changed repaints the union of its last `age` changes and calls
  `PresentDamage(rect)`, so the compositor copies only that part. The
  widget layer does this for you.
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
| `ScrollEvent` | Scrolling in lines. `Precise` marks touchpad-style input, and `End` says when the fingers left the touchpad (not on Windows). |
| `TouchEvent` | A finger on a touchscreen went down, moved, up or was cancelled, with its `ID`. The first finger is also reported as the pointer and left button unless `Options.NoTouchEmulation` is set. |
| `PenEvent` | A pen came into range, moved, touched, lifted or left, with `Pressure`, `TiltX`, `TiltY`, `Eraser` and `BarrelButton`; also reported as the pointer unless `NoTouchEmulation`. |
| `GestureEvent` | A touchpad pinch (`Scale`, `Rotation`), swipe or hold. Package widget turns two touchscreen fingers into pinches itself. |
| `ResizeEvent` | New content size, in logical units and in device pixels. |
| `ScaleEvent` | New HiDPI scale. It may be fractional, such as 1.5. |
| `FocusEvent` | Keyboard focus gained or lost. |
| `CloseEvent` | The user asked to close the window. |
| `DropEvent` | Something is being dragged over the window (enter, motion, leave) or was dropped; the drop carries the data in the MIME type the app accepted with `AcceptDrop`. |
| `DragEndEvent` | A drag the app started with `StartDrag` ended. |
| `IMEEvent` | Input method composition: preedit text, a commit, or text around the caret to delete. Enable it with `EnableTextInput`. |
| `AppearanceEvent` | The desktop's dark or light preference, accent colour or contrast, soon after start and on every change. `Target` is nil. |
| `TitleButtonsEvent` | The buttons of the desktop's title bars changed (`App.TitleButtons`). `Target` is nil. |
| `FileDialogEvent` | The answer to `ShowFileDialog`. |

Events the app sends itself with `App.Post`, from any goroutine, come out
of `Poll` like the rest; `Post` wakes a waiting `Poll`.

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

### Window state

`Window.SetMaximized`, `SetFullscreen` and `Minimize` ask the desktop
for a state, and `Window.State` reports what it granted (maximized,
fullscreen, tiled, minimized on macOS). Each change arrives as a
`StateEvent`, followed by a `ResizeEvent` when the size changes. The
desktop may refuse: tiling compositors such as sway ignore maximize.
Wayland has no way to read back "minimized".

A `SuspendEvent`, and `Window.Suspended`, say when nothing of a window
can be seen (minimized, covered, on another workspace, screen locked),
so that an app can stop blinking and animating; on X11 and Windows that
is little more than minimized.

`Window.Hide` takes a window off the screen without closing it and
`Show` brings it back, so an app can close to the tray:
`root.OnClose = func() bool { root.Window().Hide(); return false }`.
`Window.Activate(token)` shows, restores and raises a window and asks
for the focus (xdg-activation on Wayland, `_NET_ACTIVE_WINDOW` on X11,
`SetForegroundWindow` on Windows, `activateIgnoringOtherApps:` on
macOS), and `SetKeepAbove` keeps it above other windows (not on
Wayland). `Window.RequestAttention` marks a window as wanting the
user's attention without taking the focus
(`_NET_WM_STATE_DEMANDS_ATTENTION` on X11, an xdg-activation token
with no input serial on Wayland, `FlashWindowEx` on Windows,
`requestUserAttention:` on macOS). `widget.AppOptions.SingleInstance` keeps an app to one copy:
a second launch hands its arguments to `OnOpen` in the first and the
window is raised with the launch's activation token. On Windows and
macOS only parts of this are tested (see the package documentation).

### Layer surfaces

`Options.Layer` (Experimental, new in 1.1) opens a launcher, a panel or another
part of the desktop instead of a window, on Wayland compositors with
`zwlr_layer_shell_v1`: KDE Plasma, sway and others, not GNOME. The app chooses
the layer, the screen edges it sticks to, the space other windows keep clear
and how it gets the keyboard. `NewWindow` returns `ErrNoLayerShell` where the
desktop has no layer surfaces, and the app chooses its own fallback.

### Popups

`Window.NewPopup` opens a borderless popup over a window (or over
another popup), placed next to an anchor rectangle on a side
(`PopupBelow`, `PopupRight`, ...). The desktop flips it to the other
side or slides it to keep it on screen, and reports where it went with
a `MoveEvent`. Popups may extend past the window's edges, can grab the
pointer and keyboard (menus; a click outside the app then dismisses
them with a `CloseEvent`) or let input fall through (tooltips), and
have a transparent margin for their shadow. On Wayland they are
xdg_popup surfaces; on macOS borderless child windows that the library
places itself. Weston ignores the flip and slide rules; sway, KDE and
GNOME apply them.

## Widgets

```go
app := window.NewApp()
defer app.Close()
w, _ := app.NewWindow(window.Options{Title: "hello", Width: 400, Height: 200})
theme, _ := widget.NewTheme(widget.Light) // loads the system UI fonts
root := widget.NewRoot(w, theme)

name := widget.NewTextField("Your name")
greeting := widget.NewLabel("")
root.SetContent(widget.Column(
	name,
	widget.NewPrimaryButton("Greet", func() { greeting.SetText("Hello, " + name.Text()) }),
	greeting,
).WithPadding(widget.Pad(16)))

widget.Run(app, root) // or drive Root.Handle and Root.Frame from your own loop
```

For one window, `widget.RunApp` does the same startup in one call and
returns the first error; `build` gets the `Root`, so a Quit button can
call `root.Close`:

```go
err := widget.RunApp(ctx, &widget.AppOptions{
	Window: window.Options{Title: "hello", Width: 400, Height: 200},
}, func(root *widget.Root) widget.Widget {
	return widget.Column(
		widget.NewLabel("Hello"),
		widget.NewButton("Quit", root.Close), // asks OnClose first
	).WithPadding(widget.Pad(16))
})
```

A window's content reaches its edges, so that toolbars, lists and
editors sit flush; give the rest room with `WithPadding`, as above, or
wrap a widget in `widget.Padded(widget.Pad(16), w)`.

`widget.MustTheme(widget.Dark)` is `NewTheme` for apps that cannot run
without the system UI font: it panics with the error instead.

A `Root` binds a widget tree to a window: it lays out, paints only when
something changed (and then only the damaged part of the window, using
the framebuffer's age), routes input (focus, hover, pointer capture, Tab
order), and shows layers above the content (menus, dialogs, tooltips).
Menus, submenus, dropdown lists and tooltips open in popup windows, so
they can extend past the window's edges and flip where the screen ends;
`Root.NativePopups = false` draws them inside the window instead, as
happens anyway where the platform has no popups. A
press that opens a menu can drag to an item and release to pick it.
A `MenuItem.Shortcut` such as `"Primary+S"` binds Command-S on macOS and
Control-S elsewhere, and the menu shows it the platform's way ("⌘S",
"Ctrl+S"); `"Ctrl+"` means Control everywhere. `window.ParseShortcut`
and `Shortcut.Match` give apps that bind keys without a menu the same
rules.
`Root.FollowSystem` (on by default) switches the theme between light and
dark and takes the accent colour as the desktop's settings change;
turning it back on after choosing a theme by hand applies the desktop's
current settings at the next frame, and `Root.SetFollowSystem(true)`
applies them at once. While it is on, the desktop's light or dark
preference wins over the scheme given to `NewTheme`; to keep a scheme
of your own, `SetFollowSystem(false)` (or `AppOptions.NoFollowSystem`) and
`SetTheme`.
`NewDialog(title, body)` makes a dialog with no buttons;
`Dialog.AddButton` and `Dialog.AddCancelButton` add its buttons, which
close the dialog themselves (Cancel also on Escape), so a dialog needs no
variable declared before its buttons.
`Theme.ScrimBlur` (off by default) blurs the window behind modal
dialogs; the blurred backdrop is cached while the dialog is open, so
typing in the dialog does not blur again.
`NewCommandPalette(cmds)` with `Root.ShowCommandPalette` is a searchable
list of commands (fuzzy matching, highlighted letters, shortcut labels;
Up, Down, Page Up and Down, Home, End, Enter and Escape); `MenuBar.Commands`
builds the commands from an app's menus.
`Root.ShowFileDialog` shows the desktop's file dialog and calls back with
the answer. `go run ./examples/gallery` shows every widget with the code that
makes it, with switches for theme, size and direction.
Widgets are not safe for concurrent use: change them on the goroutine
that runs the loop (every callback runs there), and hand results from
other goroutines back with `Root.Post`. Make widgets with their `New`
functions; the package doc lists the few whose zero value works.

`Calendar` and `DatePicker` pick a day. Month and weekday names, digits,
the first day of the week, the weekend and week numbers follow
`Root.Locale()`, which comes from LC_ALL, LC_TIME or LANG
(`radlib/intl/locale.FromEnv`) and can be set with `Root.SetLocale`;
right-to-left locales get a mirrored grid. Calendars take `Min`, `Max`
and a `DayDisabled` function, and `PaintDay` replaces or decorates the
day cells:

```go
due := widget.NewDatePicker(time.Now(), func(d time.Time) { fmt.Println("due", d) })
cal := due.Calendar()
cal.Min = time.Now()
cal.WeekNumbers = true
cal.PaintDay = func(p *widget.Painter, cell gfx.Rect, day time.Time, s widget.DayState) {
	cal.PaintDayDefault(p, cell, day, s)
	if hasEvents(day) {
		p.FillCircle(cell.X+cell.W/2, cell.Y+cell.H-5, 2, p.Theme.Accent)
	}
}
```

`DateField` is a date that is typed as well, in the locale's order of
numbers, with the same calendar behind a button. `Card` is a titled box,
`DocTabs` a tab bar that holds its pages and opens more with "+",
`Tabs.Side` puts tabs under or beside their pages, and a `Desk` holds
windows inside a window, to move, resize and maximize.

`ColorPicker` edits a colour with a saturation and brightness square,
hue and opacity sliders, a field that takes any CSS colour, and optional
swatches; `ColorButton` opens one in a popover. Colour models and CSS
parsing come from `radlib/image/colorspace`.

`SeekBar`, `VolumeControl` and `TransportControls` are a media player's
control bar: a seek bar with elapsed and remaining time, a buffered band
and the time under the pointer; a mute button with a volume slider; and
Previous, Play or Pause, and Next buttons. They show and report state;
the app drives its own player. Package `widget/icon` has the matching
media icons.

`RichText` is a wrapped paragraph of spans in several styles (bold,
italic (slanted from the upright letters where the system's font has no
italic), monospace, sizes, colours, backgrounds, underline, strikethrough
and links), selectable and copyable. It sits on `text.LayoutRich`, which
lays out styled spans with the same line breaking, bidi and hit testing
as plain text:

```go
p := widget.NewRichText(widget.Plain("Read the "), widget.Link("manual", manualURL),
	widget.Plain(", then press "), widget.Code("Ctrl+Q"), widget.Plain("."))
p.OnLink = func(target any) { openURL(target.(string)) }
p.Selectable = true
```

A `List` with `Reorderable` set lets the user drag rows (or the whole
selection) to another place, scrolling at the edges, or move them with
Alt+Up and Alt+Down. The application owns the data, so the list reports
the move and `MoveRows` applies it to a slice:

```go
list.Reorderable = true
list.OnMove = func(rows []int, to int) { widget.MoveRows(items, rows, to) }
```

A `TabBar` with `Reorderable` set lets the user drag tabs (a short press
is still a click; the bar scrolls near its ends and Escape cancels), or
move the selected tab with Ctrl+Shift+Page Up and Page Down. The bar
reorders its own tabs and keeps the selection, then calls `OnReorder`:

```go
tabs.Reorderable = true
tabs.OnReorder = func(from, to int) {
	d := docs[from] // read it before Delete shifts the slice
	docs = slices.Insert(slices.Delete(docs, from, from+1), to, d)
}
```

Unlike `List.OnMove`, whose `to` is a gap counted before the move (as
`MoveRows` takes it), `OnReorder`'s `to` is the tab's new index.

Toolbars, status bars, search fields, toasts and expanders cover the
rest of a typical app window. `NewIconButton` makes a flat, square
button whose label becomes its tooltip and accessible name; `Toolbar`
is a row of them (Left and Right move between items, separators stand
upright, `NewSpacer` pushes items to the far end); `StatusBar` is a
smaller-text row at the bottom with a message. `SearchField` is a
`TextField` with a magnifying glass and clear button that calls
`OnSearch` once typing pauses. `Root.ShowToast` stacks short messages
at the bottom of the window, with an optional action such as Undo,
without taking the keyboard. `Expander` is a titled section that opens
and closes. `TabBar` is a row of document tabs (close buttons, a dot for
unsaved changes, shrinking then scrolling) that holds no pages, so many
tabs can share one editor:

```go
toolbar := widget.NewToolbar(
	widget.NewIconButton(icon.NewFile, "New note", newNote),
	widget.NewSeparator(),
	widget.NewIconButton(icon.Bold, "Bold", bold),
	widget.NewSpacer(),
	widget.NewSearchField("Search notes", func(q string) { filter(q) }),
)
root.ShowToast(widget.Toast{Text: "Note deleted", Icon: icon.Delete,
	Action: "Undo", OnAction: restore})
tags := widget.NewExpander("Tags", tagList)
tags.SetTrailing(widget.NewIconButton(icon.Add, "New tag", addTag))
tabs := widget.NewTabBar()
tabs.Add("Shopping")
tabs.OnSelect = func(i int) { editor.SetText(docs[i]) }
```

`MarkdownView` shows Markdown (CommonMark and GitHub's extensions,
parsed by `radlib/doc/markdown`) as a formatted document: headings,
rich text and links, quotes, bulleted, numbered and task lists, code
blocks, tables, rules, images and footnotes. Ticking a task box edits
the source and reports it through `OnEdit`. It is a `DocView`, which
renders any markup converted to `Block`s, with hooks for loading images
(`LoadImage`, or `LoadImageAsync` to fetch them in the background,
with a context that is cancelled when the image's block goes away),
colouring code (`Highlight`) and replacing the widget for any block
(`Custom`). `HTMLBlocks` converts HTML parsed by `radlib/web/html`
(a safe, bounded subset, such as a feed item) into `Block`s; when one
of its limits cuts the content short it also returns an error wrapping
`widget.ErrTooLarge`, with the blocks converted so far.
`SourceBlock`, `SourceRect`, `BlockAt` and `SourceAt` map between source
offsets and the view; with `TextArea`'s `TextRect`, `TextAt`, `ScrollTo`
and the `OnScroll` hooks on `TextArea` and `ScrollView` they keep an
editor and its preview scrolled in step (`apps/notes` does this):

```go
preview := widget.NewMarkdownView(note)
preview.OnLink = func(target any) { openURL(target.(string)) }
preview.OnEdit = func(src string) { editor.SetText(src); save(src) }
preview.LoadImage = func(src any) image.Image { return loadImage(src.(string)) }
editor.OnChange = func(src string) { preview.SetMarkdown(src) }
```

`RichEditor` (new in 0.3) is the editing side: styled
text for a mail or chat composer, with bold, italic, strikethrough and
code, links and pictures, headings, bulleted, numbered and task lists,
quotes and code blocks. It reads and writes Markdown, `Block`s and HTML,
copies and pastes them (HTML through `FromHTML`, pictures through
`OnPasteImage`), keeps Markdown it cannot show as formats (a table, raw
HTML) as source, and gives its commands as `Action`s for a toolbar
(`FormatActions`). A `FindBar` finds and replaces in it. New in 0.4:
Markdown such as `**bold**`, `- ` or `# ` is formatted as it is typed
(`Autoformat`, on by default), `widget/spellcheck` marks its misspelled
words, and text pasted from Word and Google Docs keeps its formats and
lists. `go run ./examples/composer` is a small chat composer:

```go
ed := widget.NewRichEditor(nil)
ed.Lines, ed.MaxLines = 2, 8 // grows with its text, then scrolls
ed.OnSubmit = func() { send(ed.Markdown()); ed.SetMarkdown("") }
for _, a := range ed.FormatActions() {
	toolbar.Add(a.ToolButton())
}
```

`TextArea` lays text out a paragraph at a time, so typing stays quick in
long documents, and takes a `TextStyler` (`SetStyler`) that colours and
marks its text line by line: syntax highlighting (`widget/syntax`),
spelling marks (`TextStyle.Wavy`), search matches. The styler hears
every edit through `TextChanged` and can keep its own copy of the
text. `CombineStylers` layers several, such as highlighting and spelling;
`TextArea.EditMenu` gives the standard Undo/Cut/Copy/Paste items to put
after your own in a `ContextMenu`:

```go
hl := syntax.New(grammars.ForFile("note.md", ""), themes.ForMode(dark))
d, _ := spell.OpenLang("en_US")
sc := spellcheck.New(d)
sc.Ignore = func(line, start, end int) bool { return hl.HasScope(line, start, "markup.raw", "markup.inline.raw") }
editor.SetStyler(widget.CombineStylers(hl, sc))
editor.ContextMenu = func() []*widget.MenuItem { return append(sc.Menu(editor, saveWord), editor.EditMenu()...) }
preview.Highlight = syntax.CodeBlocks(nil, themes.ForMode(dark))
root.OnThemeChange = func(t *widget.Theme) { /* switch the syntax theme */ }
```

For source code, `CodeEditor` keeps its text in a `radlib/text/buffer`
piece table and lays out only the lines in view, so files of a hundred
thousand lines open and scroll at once. It has a line-number gutter,
monospace tab stops, Tab/Shift+Tab indenting, Enter that keeps the
indentation, undo, selection, the clipboard and input methods. A
`syntax.Highlighter` is a `LazyStyler`: the editor has it tokenize only
up to the lines in view, catching up between frames; it keeps its own
copy of the text. `Find` and `ReplaceAll` search the buffer with a
regexp without copying it, for a find bar over a large file (mark the
hits with a `MatchStyler`). It folds lines (`SetFoldRanges`) and has
multiple cursors: Ctrl+D adds the next match of the selection,
Ctrl+Shift+L all of them, Ctrl+Alt+Up and Ctrl+Alt+Down one on the next
line, Alt+click one anywhere, and dragging with Shift+Alt selects columns.
Language-server features come from `widget/lspedit`. It has no minimap.

```go
code := widget.NewCodeEditor()
code.UseTabs = true
code.SetText(src)
code.SetStyler(syntax.New(grammars.ForFile("main.go", ""), themes.ForMode(dark)))
code.OnChange = func() { dirty = true } // code.Buffer().WriteTo(f) to save
```

An `Icon` is any `func(p *Painter, r gfx.Rect, c gfx.Color)`, so the
`widget/icon` set, `ImageIcon` bitmaps, `TintIcon` recolourings and an
app's own drawings are interchangeable.

### Themes and design tokens

A `Theme` is made from `Tokens`: a few seed colours (accent, a neutral
tint for the greys, danger, warning, success, contrast) and base sizes
(font size, heading ratio, spacing unit, corner radius, density).
`Theme.WithTokens` derives the whole palette, for light and dark, and
every metric from them, so one change restyles all widgets, and
`WithScheme` (and following the desktop) keeps the restyle. The zero
`Tokens` are the built-in look.

```go
theme = theme.WithTokens(widget.Tokens{
	Accent:  gfx.RGB(0, 150, 136),   // teal
	Neutral: gfx.RGB(150, 110, 70),  // warm greys
	Radius:  8,
	Density: -1,                     // compact
})
root.SetTheme(theme)
```

Text sizes come from the theme's type scale: `Theme.Type[role]` gives
the size (a multiple of the body size) and style of each kind of text
(`TypeBody`, `TypeCaption`, `TypeSmall`, `TypeLabel`, `TypeTitle`,
`TypeCode`, `TypeH1` to `TypeH6`), `Theme.Font(role)` the face, and
`Label.Role` picks one. Markdown headings, table headers, tooltips and
status bars use it, so editing the scale restyles them. The Theme tab of
`go run ./examples/widgets` edits the tokens live and copies
them as Go or TOML.

Tokens also load from theme files: `gfx.Color` reads and writes CSS hex
text (`"#009688"`, `"#0096884d"`), keys are lower case with underscores,
and zero fields are left out, so a file holds only what it changes.

```go
var tk widget.Tokens
err := toml.Unmarshal([]byte("accent = \"#009688\"\nradius = 8\n"), &tk) // or encoding/json
root.SetTheme(theme.WithTokens(tk))
root.KeepAccent = true // keep this accent even if the desktop reports one
```

### Customising

Built-in widgets have no private hooks: a custom widget embeds `Base`
and implements the same methods they do (`Measure`, `Arrange`, `Paint`,
`Event`, and optionally `Access` for accessibility, `ThemeChanged` to
drop theme-derived caches, `Attached` to start work once in a tree).
Part of a tree can have its own theme: `SetTheme` fixes one, and
`SetThemeFunc` derives one from the inherited theme, so it still follows
light and dark switches:

```go
danger.SetThemeFunc(func(t *widget.Theme) *widget.Theme { return t.WithAccent(t.Danger) })
big := *root.Theme() // themes copy by value and share their fonts
big.FontSize = 20
heading.SetTheme(&big)
```

Menus, tooltips and popovers opened for a widget take its theme. Any
`Layer` can be placed by a `Place` function (it runs on every layout,
so the layer follows resizes) and made an `Overlay` that takes clicks
but leaves the keyboard alone, as toasts do.
`Base.ShowPopover` floats any widget next to another one (the date
picker's calendar is one), and `Painter.Canvas` is the full `gfx.Canvas`
for drawing that the painter helpers do not cover.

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

// Gradients, dashes and path clips.
sky := gfx.LinearGradient{Start: gfx.Pt(0, 0), End: gfx.Pt(0, 200),
	Stops: []gfx.Stop{{Offset: 0, Color: gfx.RGB(40, 90, 200)}, {Offset: 1, Color: gfx.RGB(250, 200, 120)}}}
s.Save()
s.ClipPath(gfx.NewPath().Ellipse(200, 100, 60, 60))
s.FillRect(gfx.Rect{W: 400, H: 200}, sky)
s.Restore()
s.Stroke(gfx.NewPath().Ellipse(200, 100, 64, 64),
	gfx.StrokeStyle{Width: 2, Dash: []float64{6, 4}}, gfx.Radial(gfx.Pt(200, 100), 64,
		gfx.Stop{Offset: 0, Color: gfx.RGB(255, 255, 255)}, gfx.Stop{Offset: 1, Color: gfx.RGB(20, 20, 20)}))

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
  so overlapping segments never cancel or leave seams. `Dash` and
  `DashOffset` follow the HTML canvas's `setLineDash` rules; each dash
  gets caps.
- **State.** `Save` and `Restore` keep the transform and the clip.
  `ClipRect` intersects the clip with a rectangle in the current transform;
  `ClipPath` with any path, anti-aliased. A path clip that covers whole
  pixels (a rectangle on pixel edges) costs no more than `ClipRect`.
- **`Canvas`** is the interface with all of the drawing calls. `*Surface`
  implements it. Code that draws through `Canvas` also draws on the
  graphics card, where package `gfx/gpu` is turned on.
- **Paint** is a `Color`, `LinearGradient`, `RadialGradient` (the
  canvas's two-circle gradient; `gfx.Radial` for the plain kind),
  `ConicGradient` or `Pattern` (an image, optionally tiled). Gradients
  live in user space, have pad, repeat and reflect spreads, and
  interpolate with premultiplied alpha as CSS does
  (`Unpremultiplied: true` for the canvas's behaviour). Linear and radial
  gradients match cairo within two levels per channel.
- **Compositing.** `SetAlpha` (the canvas's `globalAlpha`) and
  `SetBlendMode` (all of `globalCompositeOperation`: the Porter-Duff
  operators, `Plus`, and the separable and HSL blend modes) apply to
  every drawing call; `copy`, `source-in`, `source-out`,
  `destination-in` and `destination-atop` clear the rest of the clip as
  in the canvas. `SaveLayer(alpha, mode)` draws into an offscreen layer
  that `Restore` composites as one, for CSS `opacity` and
  `mix-blend-mode`. Every mode matches cairo.
- **Blur and shadows.** `Blur` blurs a device rectangle like CSS's
  `blur()` (three box blurs from σ = 2, a true Gaussian below), and
  `DrawShadow` paints a path's shadow with the canvas's `shadowBlur`
  and `shadowOffset`. σ is capped at 256 device pixels. From σ = 8 up,
  blurs run on a copy downsampled by 2, 4 or 8 and scaled back up, as
  browsers do; they stay within a few levels of a true Gaussian.
  Widget shadows use blurred masks cached by size.
- **Filters.** A `gfx.Filter` is a chain of CSS filter functions:
  `Blur`, `Brightness`, `Contrast`, `Grayscale`, `HueRotate`, `Invert`,
  `Opacity`, `Saturate`, `Sepia`, `DropShadow`, and SVG's
  `ColorMatrix`. `SaveFilterLayer(alpha, mode, filter)` runs one over a
  layer at `Restore` (CSS `filter`), drawing content just outside the
  clip so it can blur into view. `BackdropFilter(path, filter)` filters
  what is already drawn inside a path (CSS `backdrop-filter`, edges
  mirrored). Colour functions work on unpremultiplied sRGB and clamp
  after each step, as browsers do.
- **Dithering.** Gradients with `Dither` set add a 4×4 ordered dither,
  which hides the banding of slow ramps.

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
- Colour emoji come from radlib `font/color`: COLR versions 0 and 1
  (gradients, transforms, composite modes) are painted with `gfx`, and
  sbix and CBDT bitmaps (Noto Color Emoji, Apple Color Emoji) are scaled
  with an area filter. `SystemFonts` adds the installed emoji font to
  the fallbacks; clusters in emoji style (Emoji_Presentation, U+FE0F,
  skin tones, ZWJ sequences, flags) pick a colour font first and U+FE0E
  a text font. The renderer caches each colour glyph as an image per
  size. Checked against HarfBuzz's own renderer (`hb-view`).
- `Layout` breaks paragraphs at line separators, wraps at UAX #14
  opportunities, and reorders each line with the bidi algorithm. White
  space at a wrap hangs past the edge and never starts a line. A word wider
  than the line is split at grapheme boundaries. `Truncate` keeps one line
  and ends it with an ellipsis.
- Thai, Lao, Khmer and Myanmar, which have no spaces between words, wrap
  at word boundaries from radlib `unicode/linebreak/dict` (ICU's word
  lists and algorithm; Experimental, so where they wrap may change in any
  release). The word lists and their code add about 580 KB to every program that uses
  `text`. Double click, Ctrl+Left and Ctrl+Right and screen readers use the
  same words. Build with `-tags radui_nodict` to leave the lists out; these
  scripts then wrap only at spaces and punctuation, and each character is a
  word.
- `Options.Dir` sets the base direction. The default takes it from each
  paragraph's first strong character. `AlignStart` and `AlignEnd` follow
  that direction; `AlignLeft` and `AlignRight` do not.
- The `Renderer` caches glyph masks per font, size and quarter-pixel
  offset, so text at fractional positions stays sharp and repeated text is
  a blit. Under rotation or skew it fills the outlines instead. All sizes
  are logical; the canvas transform carries the HiDPI scale.
- A canvas that implements `text.GlyphDrawer` gets text as positioned
  glyphs instead of pixels: `gfx/pdfcanvas` does this, so exported text
  stays sharp, searchable and copyable. `gfx.Path.Walk` likewise hands a
  path's segments to other backends.

## Printing and PDF

`widget/pdfexport` prints a widget tree, such as a `MarkdownView`, to a
PDF. It lays the widget out at the page width and paints it across
pages with `Root.PaintContent` onto `gfx/pdfcanvas` canvases, choosing
breaks between lines and blocks:

```go
view := widget.NewMarkdownView(note)
view.Highlight = syntax.CodeBlocks(nil, themes.LightPlus())
view.Rebuild()
err := pdfexport.Write(f, view, &pdfexport.Options{
	Theme: theme, PageNumbers: true, Info: pdf.Info{Title: "Trip"},
})
```

Draw anything else on PDF pages with `pdfcanvas.NewDocument(w).NewCanvas(page, nil)`,
which takes the same drawing calls as the screen.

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

`apps/notes` is a real app on both libraries: a Markdown notes app with
a notes tree, search, an editor with live preview, autosave, file
watching, settings, a tray icon and a macOS bundle. See its README.


```
go run ./examples/gallery              # every widget, with its code
go run ./examples/widgets              # the same widgets packed into tabs, for trying by hand
go run ./examples/composer             # rich text chat composer
go run ./examples/player film.mkv      # video player
go run ./examples/visualizer song.flac # moving pictures for music
go run ./examples/demo                 # window, events and drawing
go run ./examples/gfxdemo -o demo.png  # headless drawing sample
go run ./examples/wlinfo               # list Wayland globals, outputs and seats
go run ./examples/wlsolid              # bare Wayland window without the window package
go run ./examples/desktop-smoke        # desktop hand-test app; steps in docs/desktop-testing.md
go run ./examples/lists                # long lists of text and of widgets, to try with a screen reader
go run ./examples/mvvm                 # model, view-model and view on Values and Actions; see docs/mvvm.md
go run ./examples/miniedit notes.txt   # a small text editor of ready-made parts: open, save, find, "Save changes?"
go run ./examples/lspedit file.go      # a code editor with language servers from a table (widget/lspedit)
go run ./examples/terminal             # a shell in a terminal View, and an Output pane (widget/terminal)
go run ./examples/charts               # a live dashboard of line, bar, gauge and donut charts (widget/chart)
go run ./examples/dock                 # IDE-style panels you can move, float and dock again (widget/dock)
go run ./examples/dockwindows          # two windows whose panels move between them (dock.Link)
```

`demo` and `wlsolid` take `-frames N` to exit after N frames, which is
useful under a headless compositor.

## Limits

- Text layout and hit testing are linear in the length of the text. A
  single 100,000-character word lays out in about 0.2 seconds.
- Rasterizer coordinates are clamped to about ±10⁹ device pixels, and
  non-finite coordinates are dropped, so hostile path data cannot index
  outside the surface.
- Fonts inherit the limits of `radlib/font/sfnt`: composite glyphs are
  capped in depth and total size.
- The glyph cache is an LRU with a byte budget (`Renderer.Budget`, 4 MiB
  by default). `Renderer.CacheSize` reports what it holds.

## Windows

Windows is supported on amd64, arm64 and 32-bit x86: the tests run on
GitHub's Windows machines on all three, and parts were tried on Windows
11 PCs, as the table says. A part that is Experimental may change in a minor release; a part
that is untried may work, and nobody has seen it work.

| Part | On Windows |
|---|---|
| Windows, title bars, window states, per-monitor DPI, cursors | Supported. Custom title bars were tested by script, not tried by hand |
| Keyboard and text, mouse and wheel | Supported |
| Drawing, text and widgets (`gfx`, `text`, `widget`) | Supported |
| Popups, file dialogs, dark mode and accent colour | Supported |
| Clipboard | Supported. The rich clipboard was tried by hand only in part |
| Drag and drop | Supported: tried with Edge, Chrome and the new Outlook; zip folders and a picture attached to a mail are untried. A drop is always a copy (files: a link where the source allows no copy) |
| Tray icon (`widget/tray`) | Supported. The count and progress bar on the task bar (`NewBadge`) were looked at on a PC |
| Graphics card drawing (`gfx/gpu`) | Supported, and off unless the app asks for it. Popups are drawn by the CPU. Direct3D 12 (`RADUI_GPU=d3d12`) is for trying out only |
| Terminal (`widget/terminal`) | Experimental, as on every system |
| Screen readers (`a11y`) | Experimental: Narrator was heard reading a document and following typing. In scripted checks it read buttons, checkboxes, radio buttons, a slider, text and password fields, a dropdown and a list (checkbox, password field and list much as Windows' own), and it says what a terminal prints, also after a switch to another program and back. Menus, tables, the other steps of a11y/NARRATOR_CHECKLIST.md, NVDA and Accessibility Insights are untried |
| Printing (`widget/print`) | Experimental, and untried on a PC |
| Input methods | Untried with a real input method; tested with stand-ins |
| Touch, pen and touchpad gestures | Untried with devices |
| Pointer lock | Experimental, as on every system: checked by script on a PC |
| Custom cursors | Experimental, as on every system: untried on a PC |
| Window icon, size limits | Supported: checked by script on a PC |
| The attention flash | Run on a PC by test; nobody has looked at it |
| Sleep and lock | Tried on a PC while the graphics card draws: the window went on moving after both |
| A second screen | Untried |

## Known gaps

- **macOS.** Windows, frames, keyboard, text, input methods (dead keys,
  composition, the Character Viewer), mouse, scrolling, the clipboard,
  drag and drop in and out, popups, appearance and file dialogs work.
  `sys/ffi` can't call into Go, so the content view's AppKit callbacks
  (NSTextInputClient, NSDraggingDestination/Source) are answered by
  `ffi.Stub` from replies set beforehand and recorded for the backend to
  turn into events after the AppKit call returns. Accessibility
  (NSAccessibility) is tested in-process and with VoiceOver (see
  Accessibility below). Content is redrawn while the user drags a
  window's border, but not while a window is moved.

  Not yet proven on a Mac, by name: Chinese input sources, and a
  Japanese keyboard (Japanese input with the Eisu and Kana keys passes by
  test); pinch and pen or tablet input on
  hardware; external and non-Retina screens, scales other than 2 and
  moving a window between screens; keeping a window above others, pointer
  lock, custom cursors and dragging by a custom title bar; a screen
  connected or taken away while the graphics card draws; a page from a printer;
  updating an installed app and restarting it; Intel Macs.
- **X11.** A fallback for sessions without Wayland, covered only by automated tests (fake X server, Xvfb, fake IBus daemon) and untested on real machines by decision (decided 2026-12-12). Keys come from the server's XKB map, or from the core mapping where it has none; only depth-24 TrueColor visuals; one global scale from `Xft.dpi`; input methods only through IBus or Fcitx5's IBus frontend (no XIM).
- **Windows.** [Windows](#windows) says what is supported. Windows,
  keyboard and text, mouse and wheel, per-monitor DPI, cursors, the
  clipboard, window states, dark mode and accent colour, and file
  dialogs work. Popups (menus, dropdown lists, tooltips) are native
  layered windows that may extend past the window; they were tried on
  Windows 11 with 0.3. Drag and drop (OLE) takes and offers the
  same types as the clipboard (files, links, text, HTML, PNG, RTF and
  MIME-named formats) and shows Explorer's drag image; it was tried on
  Windows 11 with 0.3, and with 0.4.1 drags from and to Edge and Chrome
  and mails from the new Outlook were tried. A picture from a browser should arrive as
  a picture (#65), and so should a single picture attached to a mail,
  which is untested. Other virtual files, dropped from a mail app
  or a zip folder, arrive as a `text/uri-list` of files written to a
  temporary folder (#65; a zip folder in Explorer is untried): copy what
  you keep before the App closes, which removes them. An image dragged
  out is offered as a file too (#119), in the same folder. Not yet: a
  drag image for drags out. Input methods
  compose inline at the caret in windows that called `EnableTextInput`
  (IMM32, issue #50), untested on real Windows. There is no primary
  selection outside the app. Accessibility (UI Automation) is
  experimental. [Windows](#windows) says what Narrator was checked with
  on Windows 11 (x64); NVDA and Accessibility Insights have not been
  tried. Native popups are served from their own windows (#36),
  checked against a fake UI Automation and on GitHub's Windows machines,
  not with a screen reader. Content is redrawn during a live resize or
  move (the windows run on their own UI thread); this was checked by
  hand on Windows 11 on Arm with 1.0.
- **Shaping.** Text is shaped with `radlib/font/shape`, a HarfBuzz
  port that covers the complex scripts too (Arabic, Indic, Khmer,
  Myanmar, the Universal Shaping Engine scripts). Wrapping costs about
  0.3 µs a character, 1.6x what plain cmap lookups and pair kerning
  cost. Line breaking measures text in blocks, so a
  ligature or kern across a block edge can move a break by a fraction
  of a pixel; each line is then shaped whole.
- **Fonts.** Variable fonts (TrueType gvar and CFF2) are drawn at the
  weight asked for; `text.Font.Instance` picks other axes (wdth, opsz,
  slnt), and a named style from `Font.Sfnt().NamedInstances()` draws
  through it. Between line-breaking blocks the width estimate kerns with
  the default instance's pairs. Colour glyphs ignore the text colour's
  alpha, as CSS does, except where they use the text colour.
- **Window.** Touch, pen and touchpad gesture input (`TouchEvent`,
  `PenEvent`, `GestureEvent`) are not delivered on X11, where the X
  server moves the mouse pointer for them instead (`App.TouchInput`
  says so); package widget does not zoom `DocView` by pinch yet (only a
  `Zoomable` `Image`). Touch, pens and gestures are checked on Wayland
  against a fake compositor only (no touchscreen, tablet or touchpad);
  the Windows and macOS input code has not been tried with real devices.
  On Windows and macOS the rich clipboard was tried by hand only in part,
  and `SetIcon` and `SetMaxSize` were checked on a Windows 11 PC, those and
  the monitor calls on a Mac (see the package doc). Dialogs are drawn inside the
  window unless the app calls `Root.ShowDialogWindow` or sets
  `Root.DialogWindows`, which open them in windows of their own (new in
  0.3, tried by hand on Windows 11 and macOS only). Popups on macOS are dismissed
  only when the app loses focus, not on a click in another of its
  windows.
- **Damage.** The widget root tracks up to eight damaged rectangles
  per frame, merging those whose bounding box wastes little. Scrolling
  copies the still-visible pixels from the last frame
  (`Window.PreviousFrame`) and repaints only the strip scrolled into
  view; it repaints the view when the move is not whole device pixels
  (odd offsets at 1.5x), or under a layer drawn in the window. Widgets
  that paint their hover state implement `widget.HoverPainter`; the root
  repaints only those when the pointer moves. macOS presents whole
  frames.
- **Partial repaints.** A partial repaint matches a full one pixel for
  pixel at every scale. This needs radlib with the image/gfx
  clip-invariant rasterizer (every radgo has it; the old radlib-go v0.5.0 gave a pixel
  one colour level more or less depending on where the clip cut the
  shape, so at fractional scales a repaint's edge could leave faint
  seams across a button).
- **Fractional scales.** Fractional-scale buffers and keyboard focus
  are tested in-process. On real machines fractional scales have had
  only a short look by hand, with 0.2: at 125% and 150% on
  KDE Plasma and on Windows 11 on Arm. An Apple silicon Mac's Retina display
  (scale 2) showed frames pixel for pixel at four window sizes, odd ones
  included. Pixel checks of 0.7 on KDE
  Plasma 6.8.4, on a virtual screen with no monitor, passed at 150% and
  200%, and at 125% in pictures of the whole screen (pictures of a single
  window came out resampled).
- **Accessibility.** AT-SPI on Linux and NSAccessibility on macOS
  (tested in-process). On macOS 27, before 0.7.0, a run with VoiceOver
  read controls, text fields, tables, tabs, headings, links, a picture in
  a rich editor and a Markdown preview; in a terminal typing was read. Whole lines of new
  output went unsaid in that run; they are read since (#544, tried on
  macOS 27). Trees, calendar days
  and long lists were checked earlier, by a script that read VoiceOver's
  caption panel. Text exposes characters, words, sentences and visual lines
  (soft wraps included), with character extents and offset-at-point
  from the layout; password fields expose neither. While an assistive
  technology listens, the tree is updated after each painted frame,
  incrementally: only widgets invalidated since the last update describe
  themselves again, and the adapter compares only the nodes that changed
  (a one-label change in a 3,000-node tree costs a seventh of a full
  rebuild). A widget whose `Label` or `Tooltip` changes after it is
  shown should call `Invalidate`. On macOS, Expand and Collapse reach
  tree rows only, through VoiceOver's disclosure command (VO-\, which
  sets the row's AXDisclosing); an expander's header is pressed. With
  VoiceOver on macOS 27 a `Tree` row was expanded and collapsed this way
  (0.4); an expander has not been tried (issue #9). Scroll positions and
  table row and column numbers are served on Windows (new in 0.4, untried
  with Narrator and NVDA); the macOS adapter counts rows and columns by
  them and says which column a cell of a row is in, and AT-SPI ignores
  them. On Windows a table cell scrolled out of
  view is not offered until it is scrolled into view, rows drawn with
  their own widgets (`List.Row`) get no cells, and there are no row
  headers.
- **Desktop portal.** File dialogs and appearance need
  xdg-desktop-portal on the session bus (standard on KDE and GNOME).
  Without it, dialogs answer `ErrNoFileDialogs` and the theme stays as
  set.
- **Right to left.** Text is bidirectional, and layouts mirror in a
  right-to-left subtree (`widget.DirRTL`; `Base.SetDirection` lists
  what flips). `DocView` list markers still sit left of the item text.
- **gfx.** `gfx.Filter` covers the CSS shorthand functions plus a colour
  matrix. SVG's other filter primitives (lighting, turbulence,
  displacement, convolution and the rest) are in radlib's
  Experimental `image/gfx/filtergraph`, which runs a filter graph on a
  `gfx.Surface` and is what `image/svg` uses; they are not part of
  `gfx.Filter` or `SaveFilterLayer`.
  Text gamma correction and stem darkening (text package, "Text
  rendering") cover text in one colour, not rotated or skewed, under 1024
  device pixels; gradient-filled, rotated and very large text is blended
  without them.

## Testing

```
go test ./...
go vet ./... && GOOS=darwin go vet ./...
```

The tests need no display. `window` is tested against a fake backend, the
client-side decoration tests render into a surface, and `widget` renders
offscreen (`RADUI_SNAP=dir` writes the frames as PNGs).

The end-to-end tests need a compositor with a seat, which headless Weston
lacks, so they use sway's headless backend and are switched on with
`RADUI_E2E=1`:

```
WLR_BACKENDS=headless WLR_LIBINPUT_NO_DEVICES=1 WLR_RENDERER=pixman sway -c /dev/null &
RADUI_E2E=1 WAYLAND_DISPLAY=wayland-1 go test ./window ./widget
```

`a11y` has a hermetic D-Bus test against a fake registry, and
`TestPyatspi`, which runs the real AT-SPI registry and reads the app
through libatspi as Orca does (it needs at-spi2-core and
python3-pyatspi; point `RADUI_PYATSPI` at a Python that has pyatspi; it
skips when no registry can be started).

Tests never reach the desktop session. Every package whose tests can
reach D-Bus runs them under `internal/testutil.IsolatedMain` (no
session or system bus, display, accessibility bus or IBus daemon of the
user's; `RADUI_E2E` keeps `DISPLAY` and `WAYLAND_DISPLAY` for the
end-to-end tests, a relative `WAYLAND_DISPLAY` turned into the socket's
path in the old `XDG_RUNTIME_DIR`; tests that behave differently under
sway ask the process behind that socket which compositor it is), and tests that need a bus start a private one with
`testutil.StartBus`, which activates no services. A guard test in
`internal/testutil` checks both.

Widget, app and example tests use the fonts bundled in
`internal/testfont` (subsets of Inter and DejaVu), never the
machine's, so sizes, positions and pixels are the same everywhere.

The `gfx/pdfcanvas` text tests skip when the machine lacks a font they
need (any system font, or a fallback font for CJK or Hebrew). Set
`RADUI_REQUIRE_FONTS=1` (any `strconv.ParseBool` true value) where the
fonts should be present, and those tests fail, naming the missing font,
instead of skipping.

The end-to-end window tests cover the clipboard and primary selection between two apps, IME
through a fake input method, and the desktop portal (appearance, file
dialogs, the xdg-foreign parent handle) against a fake portal on a
private `dbus-daemon`. `widget.TestDamageE2E` captures the screen with
wlr-screencopy after each partial repaint and compares it with a full
repaint.

| Area | Checked against |
|---|---|
| `gfx` | Tested in radlib `image/gfx`, where the code now lives: exact coverage for known shapes, fill rules, stroke joins, caps and dashes, clipping and transforms; linear and radial gradients and all 26 blend modes against cairo goldens (`image/gfx/testdata/gradients.py`, `blend.py`); group opacity, blur spread and shadows; filter functions against the spec's matrices, drop shadows against `DrawShadow`, downsampled blurs against a true Gaussian; `FuzzDraw` for arbitrary path data, paints, dashes and path clips.; here, a test checks the aliases match radlib's exports. |
| `platform/wayland/xkb` | A golden suite of about 16,000 key, modifier and group results from libxkbcommon for the us, de, fr and us+ru layouts; fuzzed. |
| `xkb/compose` | The system Compose tables when present; fuzzed. |
| `text` | Glyph ids, clusters, advances and mark offsets match HarfBuzz for Latin ligatures, Arabic joining and lam-alef, pointed Hebrew and stacked marks (`testdata/shape.py`); carets step evenly through ligatures. In review, 4,000 random layouts and 32,000 hit tests were compared between the fast paths and the straightforward ones. |
| `window` | The poll loop and `Post` through a fake backend, keysym-to-key mapping, decoration hit testing and drawing, pointer capture and drag-leave releases. Run end to end under headless Weston at scale 1 and scale 2, and under sway for clipboard, IME and portal. On macOS 27 (`RADUI_E2E=1`), frames through IOSurface layer contents, synthesized keys and text, Command-W, mouse, the close button, title, resize, the clipboard (saved and restored), appearance, nested popups, an aborted open panel, input method calls (marked text, commits, the caret rectangle) and a drop through a stand-in NSDraggingInfo; `RADUI_E2E_DIALOG=1` adds a save panel a person accepts. Typing with dead keys and the Character Viewer, and real drags, were checked by hand. X11: a fake X server (internal/x11/x11test at the module root) and, with `RADUI_E2E=1 DISPLAY=…`, Xvfb end to end; IBus against a fake daemon. |
| `widget` | Every widget driven by synthetic input offscreen: editing, undo, selection, IME, drag and drop, menus, dialogs, focus order, layout, and the accessibility tree and requests. Partial repaints match a full repaint pixel for pixel with one, two and three rotating buffers at scales 1, 1.25, 1.5, 1.75 and 2, for scripted steps and for random changes and random regions, and on screen under sway. |
| `widget/tray` | A fake StatusNotifierWatcher and menu host on a private bus and a stand-in tray on Linux, and the stand-in on macOS; on Windows 11 by test only. `Badge` against a listener on a private bus. |
| `a11y` | A fake AT-SPI registry on a private bus (every interface, events for each kind of change), and the real at-spi2 registry read through pyatspi. The widget gallery was walked and driven with pyatspi too. |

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

The bundled test fonts in `text/testdata` and `internal/testfont/testdata`
are small subsets of DejaVu Sans and Inter, with their licences beside
them. `internal/termscene` adds two of Noto Color Emoji; it draws what a
terminal draws (dense text, emoji, box drawing, images, a translucent
window, panels with shadows) on any `gfx.Canvas`, for tests that compare
two canvases. `go test ./radui/internal/termscene -out folder` writes its
pictures.

## Regenerating data

`platform/wayland/xkb/keysyms.go` is generated from the X.Org keysym
headers (`xorg-x11-proto-devel` on Fedora):

```
go generate ./platform/wayland/xkb
```

The xkb golden files are made by
`platform/wayland/xkb/testdata/golden/gen_golden.py`, which needs
libxkbcommon. Neither is needed to build or test.

## Working on RadUI (radgo)

- Run `gofmt`, `go vet ./...`, `GOOS=darwin go vet ./...` and
  `go test ./...` from the radgo root before pushing. `-race` needs cgo and
  is not used.
- Work goes on a short-lived branch off `main`; see
  [.agent/PROJECT.md](../.agent/PROJECT.md).
- New general-purpose code goes in `radlib/` in the same module. There is
  no go.mod bump or re-pin.
- An exported API change that breaks code built against the last tag is
  listed in [api-breaks.txt](../api-breaks.txt). Check from the radgo root
  with `go run ./radlib/internal/apicompat -only-breaks` (CI runs the same).
  A new name of a Stable package also fails it unless its doc comment says
  `Experimental:` or [api-new.txt](../api-new.txt) lists it.

## Support and security

- [SUPPORT.md](../SUPPORT.md): supported Go versions, platforms and versions.
- [SECURITY.md](../SECURITY.md): how to report a vulnerability privately.

## License

MIT, see [LICENSE](../LICENSE). Third-party notices are in [NOTICE](../NOTICE). Text hinting follows FreeType's rules under the FreeType License, so a program built with RadUI must say in its documentation or About window that it is based in part on the work of the FreeType Team (NOTICE, section U6).
