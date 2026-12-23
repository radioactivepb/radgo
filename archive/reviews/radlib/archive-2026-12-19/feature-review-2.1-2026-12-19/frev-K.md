# Feature review 2.1: frev-K (radui-go #51, #186, #187, #188)

Reviewer: frev-K, engineer-reviewer, Fable 5.2, high effort. Date: 2026-12-19.
Base: radui-go origin/v2.1 at f59ad23, in a detached worktree (removed afterwards). No code pushed.
Merges read: #51 = 7f7fac6, #186 = aef63f9, #187 = 610f0ff, #188 = 2b1f2c5.

Overall verdict: **Changes required** before 2.1.0 (7 MEDIUM issues filed, no HIGH).
None of the Win32/COM or Cocoa code could be run here; those parts are reviewed by reading, `go vet` and cross builds only.

## Issues filed (all radui-go, label bug, milestone v2.1.0)

| Issue | Feature | Severity | Size | One line |
|---|---|---|---|---|
| #301 | #188 | MEDIUM | S | `imdtTouchpad` is 8 (IMDT_PEN) and not 0x10: a precision touchpad's pinch never becomes a GestureEvent on Windows (window/winpointer_windows.go:62, :319) |
| #302 | #188 | MEDIUM | M | A TouchDown with no TouchUp (popup or window closing under a finger) leaves widget.Root dropping every later left click and pointer move (widget/touch.go:101-132, root.go:2079-2081, window/wltouch_linux.go:151-168, winpointer_windows.go:162-166) |
| #303 | #186 | MEDIUM | S | Wayland rich clipboard serves paste targets with `serveBytes`, without the #264 bounds: stalled readers pin a goroutine, a thread and an fd each (window/wlclipdata_linux.go:16-23) |
| #304 | #187 | MEDIUM (386 only) | S | `x11WorkArea` index overflow: Monitors panics on 32-bit when _NET_CURRENT_DESKTOP is large (window/x11size_linux.go:171-183) |
| #305 | #51 | MEDIUM | S | Two UIA text ranges compared from two threads in opposite order deadlock: `endpoints` locks the other range under its own lock (a11y/uiatext.go:346-353) |
| #306 | #188 | MEDIUM (cosmetic) | S | After a touch pan the widget under the first touch stays hovered: the emulated PointerLeave is dropped (widget/touch.go:116-120, :213-215) |
| #307 | all four | MEDIUM (release rule) | S | Docs do not say which platforms are untested for clipboard, size/icon/monitors and touch; README a11y row is stale; one per-symbol status marker |

Already filed by another reviewer and not duplicated: #299 (a11y: Adapter.Announce missing on Windows, UIA does not serve Invalid or Busy).

## #51 windows: accessibility, UI Automation provider

Verdict: **findings** (#305, plus #299 by others, plus the LOWs below).

Checked and found right by reading: interface IDs, property/pattern/event IDs, vtable method order of every provider interface (a11y/uia.go, uiacom.go); refcounting on QueryInterface, GetPatternProvider and Navigate returns; dead objects after window destroy; the float trampolines (amd64, arm64); VARIANT and SAFEARRAY building; the window-proc hook (WM_GETOBJECT, WM_DESTROY) and the adapter thread.
Mutations that the tests caught: AddRef removal in getPatternProvider, retire order, GetText length limit, retireAll changed to markDead, password value read.

LOW / NIT:
- a11y/uiatree.go:77-101 (`exposedChildren`): a RoleNone node that lists itself as a child twice hangs `newSnap` (depth cap 64 but no visited set, so 2^64 calls); probe hung over 5 s. RoleNone nesting deeper than 64 drops children without a word. Fix: a visited set or a node budget.
- a11y/uiaadapter.go:453-486 against :381-413: a `hookDestroyed` job posted after Close's last job is never run, so that window's elements and root are never released (a leak in a shutdown race). Fix: run or drain pending jobs in Close, or release in the hook when the adapter is closed.
- a11y/uiatext.go: text ranges keep answering from the last snapshot after Remove or Close (`resolve` does not check removed/closed). Fix: return UIA_E_ELEMENTNOTAVAILABLE.
- a11y/uiatree.go:105-120 and a11y/uiaevents.go:166-177: `sibling()` and the children diff are quadratic in the child count (a 10,000 row list under a screen reader). Fix: index map per snapshot.
- a11y/uia_open_windows.go:18-20: per-symbol "Experimental" marker on `Adapter` (in #307).

## #186 window, widget: clipboard with images, HTML and file lists

Verdict: **findings** (#303, plus LOWs).

Checked: 64 MiB read cap on every backend; CF_HTML offsets, CF_HDROP and DIB decoders (window/clipcodec.go) against hostile input, with a 25 s fuzz of dibDecode, cfHTMLDecode and dropFilesDecode (1.6M runs, no panic) and the unit tests on GOARCH=386; X11 TARGETS and INCR paths; `safeHref` in widget (javascript:, data:, vbscript:, file: refused).
Mutations caught: CF_HTML offsets, DIB bounds check, Wayland OnSend mime.

LOW / NIT:
- window/winclip_windows.go:79-96, :108-117: empty data is stored as one uninitialised byte (GlobalAlloc without GMEM_ZEROINIT, size max(len,1)) and reads back as one or more bytes; GlobalSize can be larger than what was asked for, so custom formats and "PNG" can gain trailing bytes. Fix: zero-init, and store the length or skip empty formats.
- window/winclip_windows.go:177-179: SetClipboardData decodes any PNG the app passes and builds a CF_DIBV5 with no pixel cap (a small PNG can expand to gigabytes). Fix: skip the DIB when width x height x 4 is above the 64 MiB cap the reader already uses.
- Not verified, needs a real Windows machine: a CF_DIBV5 that Windows synthesises with BI_BITFIELDS may carry 12 mask bytes after the V5 header; window/clipcodec.go:440-455 would then shift the picture by 3 pixels. Smoke test: PrintScreen, then paste. Fix if seen: read CF_DIB first, or detect the 12 spare bytes.
- window/cocoaclip_darwin.go:21-24: stale comment about a missing TIFF decoder (radlib v2.1 has image/tiff; in #307). Also non-file URIs are written as public.url, but ClipboardData(MimeURIList) reads only public.file-url, so a copied web link list does not round-trip on macOS.
- window/clipboard_linux.go (`receive`): one 2 s deadline covers up to 64 MiB, so a slow owner of a big image fails. Fix: extend the deadline while bytes arrive.
- window/x11clipdata_linux.go:104: the `maxClipTargets` cap has no test (mutation survived).
- examples/widgets/clipboard.go:30: `png.Decode` of clipboard bytes with no size check; a bad pattern to show. Fix: DecodeConfig first.

## #187 window: set size from code, window icon, monitor list

Verdict: **findings** (#304 only; otherwise OK by reading).

Checked: DEVMODE, ICONINFO and DISPLAY_DEVICE struct layouts (window/winmonitor_windows.go); xdg-output and xdg-toplevel-icon opcodes (platform/wayland/outputicon.go). Read in full with no fault found: window/monitor.go, wlmonitor_linux.go, x11size_linux.go (apart from #304), cocoamonitor_darwin.go.
Mutation caught: keepSetSize.
Not verified: the alpha convention of CreateIconIndirect icons on a real Windows machine.

## #188 window: touch, pen and touchpad gesture input

Verdict: **findings** (#301, #302, #306, plus LOWs).

Checked: wl_touch, tablet-v2 and pointer-gestures-v1 opcodes and argument order; WM_POINTER flags and PT_ and PEN_ constants (all match winuser.h except IMDT_TOUCHPAD, #301); NSEvent subtype and phase constants; pointer emulation in App.pushTouch and pushPen; Options.NoTouchEmulation.
Mutation caught: pushTouch emulation condition.

LOW / NIT:
- window/wltouch_linux.go:409-437: a pen over client-side decorations is not routed to them (touch is): a pen cannot move or close a window with our title bar, and the app gets pen and pointer events with negative Y. Fix: route like touch, or say so in the docs.
- widget/touch.go: a third finger, or lifting the first of three, makes the pinch scale jump (the pair that is measured changes with no rebase). Fix: rebase the start distance when the pair changes.
- platform/wayland/tablet.go: Tablet objects are never destroyed when the tablet is removed (window sets no OnRemoved). Small leak per unplug.
- widget/image.go: exported const `widget.MaxZoom` is specific to Image but has a general name; 2.1.0 freezes it. Rename (ImageMaxZoom) or unexport before the release.
- window/winpointer_windows.go:33: user32 is loaded with syscall.NewLazyDLL and not win32.NewDLL as elsewhere (NIT). Not verified: if GetPointerInfo fails on WM_POINTERCAPTURECHANGED a touch end would be lost (same effect as #302).

## Checks run

- `go vet` with GOOS=windows (amd64, arm64, 386) and GOOS=darwin (amd64, arm64) on ./a11y ./window ./internal/winhook ./platform/wayland/... ./widget: clean. `GOARCH=386 go build` of a11y, window, widget, platform: ok.
- Existing targeted tests on linux/amd64 pass: a11y `-run 'UIA|Uia|Hook|Tramp'`, internal/winhook, platform/wayland, window `-run 'Clip|DIB|CFHTML|DropFiles|Monitor|Icon|SetSize|Touch|Pen|Gesture|WaylandFake|Issue264|UIAHook|Size'`, widget `-run 'Touch|Clip|Pinch|Image'`; window clipboard codec tests also on GOARCH=386.
- apicompat against 2.0 (`go run ./internal/apicompat -only-breaks`): 0 failing, 779 compatible.
- Probe tests (inline in the issues): 6 fail as described; each probe was kept outside the repo.
- Win32 constants checked against github.com/zzl/go-win32api v2.1.0 (IMDT_TOUCHPAD = 16, IMDT_PEN = 8), because the Microsoft docs site was not reachable.

## Not covered

- Nothing was run on real Windows, macOS, a touchscreen, a pen tablet or a precision touchpad.
- The Windows UIA end-to-end tests (RADUI_E2E) and the X11 Xvfb end-to-end tests were not run.
- `-race` was not run on these packages (shared box); the full test suite was not run.
- UIA_DESIGN.md was not read in full; the HTML copy of widget RichText and Markdown was only skimmed.
