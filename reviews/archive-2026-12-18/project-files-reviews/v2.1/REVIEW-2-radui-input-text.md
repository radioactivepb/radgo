# Review 2: radui-go input and text (2.1 branches)

Reviewer: engineer-reviewer (Opus 5.5), 2026-12-17. Read-only: own detached worktrees (`/root/work/wt-rev2-*`, removed afterwards). Nothing was pushed. Diffs were read in full against `origin/v2` (811d39c).

| Branch | Head | Verdict |
|---|---|---|
| v2-188-touch-pen-gestures | 36eadf5 | **Changes required** (1 Blocker) |
| v2-189-variable-fonts | 8bd326d (pins radlib 71d5478) | **Approve with nits** (2 Should fix; merge-order gate) |
| v2-192-text-gamma | 6fab9df | **Approve with nits** (1 Should fix) |

## Gates run (this container, linux/amd64, 4 shared cores)

On each branch, for the packages it touches: `go test -short`, `-race`, `GOARCH=386 go test -short`, and `go vet` for linux/amd64, linux/386, darwin/arm64, windows/amd64 and windows/arm64. Then `go build ./...` for linux/amd64, linux/arm64, darwin/arm64, windows/amd64 and windows/arm64, `gofmt -l`, and apicompat (radlib's `internal/apicompat -dir <radui> -old origin/v2 -new HEAD`).

- 188 (`./window/ ./widget/ ./platform/wayland/`): all pass. That includes the Wayland fake-compositor test `TestWaylandFakeTouchPenGestures` (in `./window/`) and `platform/wayland` `TestPointerGestures` / `TestTabletSeat`. widget race took 589 s and passed. The X11 e2e under `Xvfb :97 -noreset`, `RADUI_E2E=1 go test -run X11 ./window/`, passes in 41.8 s. apicompat: 0 failing, 57 compatible.
- 189 (`./text/`): all pass. `./widget/... ./gfx/...` also pass. radlib 71d5478 `./font/...` tests, `vet` and 386 tests on `font/sfnt` pass. apicompat: radui 0 failing, 1 compatible; radlib 0 failing, 2 compatible.
- 192 (`./text/ ./widget/`): all pass, widget race 501 s. apicompat: 0 failing, 4 compatible.
- Logs: `/root/work/rev2-out/g188.log`, `g189.log`, `g192.log`, `bench-text-*.txt`.
- Not tested: Windows and macOS code was only vetted and built. Touch, pen and gesture input were not tested on any real Wayland compositor or hardware. The fake compositor covers the protocol only.

## Merge check (local merge commits in a scratch worktree, never pushed)

- **188 + 187** (`v2-187-window-size-icon-monitors`): conflicts in `DECISIONS.md` and `window/cocoa_darwin.go`. The cocoa conflict is two struct fields added on the same line, `screenNote` from 187 and `pen` from 188; keep both. `window/wlfake_linux_test.go` is identical on both branches and merges cleanly. After resolving, `go vet` for linux/amd64, linux/386, darwin/arm64, windows/amd64 and windows/arm64 on `./window/ ./widget/ ./platform/wayland/` is clean, and `go test -short ./window/ ./platform/wayland/...` passes.
- **188 + 186** (`v2-186-rich-clipboard`): only `DECISIONS.md` conflicts. Separately, **187 + 186 conflict with each other** in `window/doc.go` and `window/winapp_windows.go`. That is outside this review, but whoever merges second has to resolve it.
- **188 + 189** and **188 + 192**: only `DECISIONS.md` conflicts. 188 and 192 both edit `widget/root.go` and merge cleanly.
- **189 + 192**: conflicts in `DECISIONS.md`, `text/testdata/README.md`, `text/example_test.go` (two new examples next to each other) and `text/font.go` (both add fields at the end of `Font`). All four are easy to resolve. **After the merge, `TestVariableWeightGolden` fails**: `wght300.png` has 163 differing pixels with mean 3.04, wght400 126 / 2.56, wght700 125 / 2.61. 189's goldens were drawn without 192's gamma and stem darkening. Whichever branch lands second must either regenerate `text/testdata/variable/*.png` or draw `drawVF` with `NoGamma` and `NoStemDarkening` set. Stem width is measured per `*Font`, so each instance measures its own stems, which is correct.
- **go.mod**: 189 pins radlib `v2.0.0-20261217192234-71d5478c3440`, a commit that is only on radlib branch `v2-189-radlib-support` and not on radlib v2. 188 and 192 pin 744cd8f, which is on v2. So radlib `v2-189-radlib-support` must merge first, and radui 189 must then be re-pinned to the merged radlib commit.

---

## v2-188-touch-pen-gestures: Changes required

Checked against the protocols. pointer-gestures-unstable-v1: request opcodes swipe 0, pinch 1, release 2 (v2+), hold 3 (v3+). Begin, update and end argument order is correct. Pinch scale is relative to the start and rotation is relative to the previous event; `wltouch_linux.go:293` accumulates rotation correctly. tablet-unstable-v2: manager, seat, tablet, tool and pad request and event opcodes all match the XML (tool events 0 to 18, `set_cursor` 0, `destroy` 1; pad `destroy` 1). Pressure is 0 to 65535 and tilt is in degrees. `Registry.Bind` clamps to the advertised version. Events for the pad, which is destroyed at once, and for its child objects go to unknown ids and are dropped by `Conn.Dispatch` (conn.go:530), so nothing is decoded wrongly.

Checked against Win32. The `POINTER_INFO` offsets: `ptPixelLocation` is at 16+2p, and the size, 96 on 64-bit and 88 on 32-bit, matches MSVC layout. `POINTER_PEN_INFO` field offsets, the `PEN_FLAG_*` and `PEN_MASK_*` values, `POINTER_FLAG_INCONTACT`/`CANCELED`, the `WM_POINTER*` ids and `PT_TOUCH`/`PT_PEN` all match. `pinchTimer` 0x188 does not collide with `modalTimer` (1).

Checked against AppKit. NSEventType 18, 23, 24, 30 and 31, subtype 1, phases 1, 8 and 16, `NSPointingDeviceTypeEraser` 3, `pressure` and `rotation` as float (`sendFloat32`), and pen button mask bits 2 and 4 all match.

### B1. Blocker: a cancelled touch clicks
`window/touch.go:213-221`: `TouchCancel` emulates the same left-button **release** as `TouchUp`. `widget/touch.go:197-215`: the Root only drops that release when the finger had been "claimed" (pan, pinch or long press). So a finger resting on a button that the system cancels activates the button. The system cancels touches through `wl_touch.cancel` when the compositor takes over for a three- or four-finger gesture or an edge swipe, and through `WM_POINTERCAPTURECHANGED` or `POINTER_FLAG_CANCELED` on Windows.

Reproduced with a test added to a scratch copy (`/root/work/rev2-out/s188/widget/zrev_cancel_test.go`): TouchDown, then TouchCancel, then the emulated release and leave. It fails with "a cancelled touch clicked the button 1 times". `window/touch_test.go:62` encodes the current behaviour (`touch3 3 1,2; btn1 false 1,2`).

Fix: in `Root.touchEvent`, on `TouchCancel` of the primary emulating finger, call `r.claimTouch()`. That sends `PointerCancel` to the capture. Then set `afterUp, upPos = 2, p` so the window's emulated release and leave are dropped. For apps that use `window` directly, document on `TouchCancel` that the emulated release follows a cancel and that a raw-window app should treat it as a cancel. Better: add a field or kind to the emulated `ButtonEvent`, but that is an API addition and needs the lead. Add the scratch test as a regression test.

### S1. Should fix: the Wayland pen cursor is set only at proximity-in
`window/wltouch_linux.go:365-379`: the tablet tool's cursor (`SetShape` or `SetCursor`) is set once, when the pen comes into range. `wlWindow.setCursor` (`wayland_linux.go:638`) only updates the wl_pointer. A pen hovering from a button onto a text field keeps the arrow, and `CursorHidden` set after proximity-in is ignored. Fix: store the proximity-in serial on `wlTool` and re-apply the shape from `setCursor`/`applyCursor` for each tool whose `ww` is the window.

### S2. Should fix: the Windows pinch heuristic also catches high-resolution mice
`window/winpointer_windows.go:279`: any Control+wheel message whose delta is not a whole number of notches starts a pinch. Free-spinning or high-resolution mouse wheels (Logitech MX and others) send such deltas, so Ctrl+wheel on them becomes a `GestureEvent` instead of a `ScrollEvent` with Control. DECISIONS mentions only touchpads. At a minimum, document it in DECISIONS and on `GestureEvent`. Put it in the real-machine check list for a hi-res mouse.

### N1. Nit: TouchCancel ends a pinch with the remaining finger's positions
`widget/touch.go:203`: when 3 fingers drop to 2, the pinch carries on with `pts[0]` and `pts[1]`, which may be a different pair, so scale and centre can jump. It is acceptable, but a pinch should re-baseline (`pinch0`, `angle0`, `centre`) whenever the two tracked fingers change.

### N2. Nit: Tablet objects are never destroyed
`OnTabletAdded` is never set (`wltouch_linux.go:83-91`), so `zwp_tablet_v2` objects are not destroyed on `removed` or at close. This leaks one compositor resource per tablet hotplug.

### N3. Nit: pen emulation while a touch emulates
`window/touch.go:235`: when a touch holds the emulated pointer at the pen's `PenEnter`, no `PointerEnter` is sent, but a `PointerLeave` is sent at `PenLeave` if the touch has lifted by then. It is harmless with widget.Root but asymmetric for raw-window apps.

### N4. Nit: `GetPointerType` and friends belong in radlib
`window/winpointer_windows.go:28`: the `NewLazyDLL("user32.dll")` procs belong in radlib `sys/win32` with the other user32 bindings. It is not urgent.

### N5. Nit: `widget.MaxZoom` is a broad name
`widget/image.go:44` adds an exported package-level `MaxZoom` that applies only to `Image`. `ImageMaxZoom`, or an `Image.MaxZoom` field with zero meaning 8 (per API.md's zero rule), would read better.

Real-machine checks to add (Windows and macOS are vet-only):
- Windows: a touch tap, a pan with glide, a long press for the context menu, and a system edge-swipe cancel over a button (B1).
- Windows: pen pressure and tilt values, and the barrel button giving a right press.
- Windows: a precision-touchpad pinch, and Ctrl+wheel on a hi-res mouse (S2).
- macOS: pen pressure, the tilt sign (`tilt.y` is negated at `cocoatouch_darwin.go:149`; check that leaning toward the user gives positive `TiltY`), and the eraser end.
- macOS: magnify plus rotate merged into one pinch, and a three-finger swipe.
- Wayland: GNOME and KDE touchscreens, a tablet hover cursor (S1), and a three-finger compositor gesture over a button (B1).

---

## v2-189-variable-fonts: Approve with nits

Correct: `Font.Instance` keys on radlib's `NormalizedCoords`. These are exact F2Dot14 values after avar, so the key is exact and matches the precision the variation stores evaluate at. A default or non-variable instance returns the default `Font` itself (nil coords). Instances of instances resolve against `def`. The map is guarded by `instMu`, and `TestFontInstanceConcurrent` passes under `-race`. `Catalog.open` now gives TrueType gvar fonts their weight and shares the Font with `Instance`. Renderer glyph memory stays bounded by the existing byte-budget LRU, keyed by `*Font`. radlib `NamedInstances` caps at 1024 records, stops at the end of the table, and reads coordinates only within `size >= 4+4*nAxes`. Axis indices line up because `axes()` returns nil rather than truncating past `maxAxes`.

Measured with a scratch test, `/root/work/rev2-out/s189/text/zrev_mem_test.go`: after 1000 distinct wght values the instance map holds 64, heap growth is about 0.4 to 0.7 MiB, and the glyph cache holds 9000 glyphs and 1.3 MiB, within budget. Memory is bounded.

### S1. Should fix: the instance cache pins its first 64 entries forever, and the path past the cap is 17x slower
`text/font.go:89-94`: past 64, `Instance` builds a fresh `Font` on every call, without eviction. So an app that animates an axis pays `newFont` on every call (128 cmap and HVAR lookups, `fontcolor.New`, OS/2) plus a full re-rasterization per frame. The glyphs it caches under throw-away `*Font` keys push live glyphs out of the Renderer's 4 MiB LRU. Meanwhile the first 64 instances, possibly transient ones, stay pinned for the life of the default Font.

Measured on the `wght` sweep: `BenchmarkReviewInstanceAnimate` 205 µs/op, 182 allocs, against `BenchmarkReviewInstanceCached` 12 µs/op, 31 allocs.

Fix: make `insts` a small LRU (container/list plus map, as `bitmapCache` does) so recent instances survive and old ones are evicted. Optionally, document on `Instance` that an animation should quantize its axis values.

### S2. Should fix: merge-order gate
See "Merge check". radlib `v2-189-radlib-support` has to merge first and go.mod has to be re-pinned to the merged commit. The goldens also have to be regenerated or set to NoGamma once 192 lands.

### N1. Nit: each instance has its own bitmap cache
Each instance gets its own `bitmapCache` (up to 16 MiB each) and `fontcolor.Font`. Bitmap colour glyphs (sbix, CBDT) do not vary with the instance, so instances could share the default's cache. This is rare in practice, because variable bitmap fonts are uncommon.

### N2. Nit: duplicate golden helpers
`writeGray`/`readGray` (189) duplicate `saveGray`/`loadGray` (192) in the same package. Keep one pair when merging.

### N3. Nit: README text depends on 188
README "Fonts" now says TrueType and CFF2 vary, which is good. The "Window. No touch or tablet input." line is left for 188, which replaces it.

---

## v2-192-text-gamma: Approve with nits

The maths is correct. With Ls=0 and Ld=1 the table gives a' = 1-(1-a)^(1/1.8) before the contrast boost: dark-on-light coverage thins, as linear blending implies. With Ls=1 and Ld=0 it gives a' = a^(1/1.8): light-on-dark thickens. Levels 0 to 8 map to LUT indices `lv-1` with `lv` in 1 to 9, which fits the 4-bit `adj` field. The emboldening offset is `h/(1+cos)` along the summed unit tangents' normal: h on straight edges, h·√2 at right angles, capped at 2s, with cusps skipped. Contour orientation is taken from the total signed area, so holes shrink as they should. Stem width is measured once per Font.

Test sensitivity: in a scratch run the gamma goldens (tolerance 24 per channel, at most 0.5% bad pixels, mean ≤ 1.5) fail for each of NoGamma alone, NoStemDarkening alone and both off. 277 to 1070 pixels differ in each case, so the tolerance does not hide the feature. `TestGammaStemsMatch` (light/dark ink 1 ± 0.02 with gamma, < 0.8 without) is a meaningful check.

Performance (`-count=5`, origin/v2 against 6fab9df):
- `BenchmarkDrawString` (warm): about 32.7 µs against 32.4 µs, within noise.
- `BenchmarkRootPaint/1` 11.3 against 11.4 ms, `/2` 40.3 against 40.1 ms, `BenchmarkTextAreaType` 12.0 against 12.1 ms: within noise.
- Cold cache (scratch `BenchmarkReviewDrawCold`, a new Renderer each iteration with 54 glyphs at 13 px): 310 µs against **430 µs (+38%)**, and 117 KB against 144 KB. This comes from emboldening and the LUT on every miss.
- Masks are now keyed by luminance level, so text drawn in k colours from distinct levels (at most 9) uses up to k times the glyph-cache entries in the same 4 MiB budget.

These costs are acceptable for 2.1, but they belong in DECISIONS.

### S1. Should fix: gradient and pattern text is darkened, contrary to the docs
`text/render.go:124`: `adj |= adjDarken` does not depend on `solid`. `doc.go`, README and DECISIONS all say gradient and pattern text gets neither adjustment. Reproduced in a scratch test: gradient text drawn with the defaults differs from the same text with both switches off in 3684 bytes.

Fix: `if solid && !r.NoStemDarkening && stemDarkenDefault`, plus a regression test. Alternatively, change the docs to say darkening applies to all paints, which is arguably fine, but code and docs must agree.

### N1. Nit: default rendering changes for every 2.0 app
The default-on gamma and darkening is a visible change for every 2.0 app on upgrade. The opt-out exists (`Theme.NoTextGamma`/`NoStemDarkening`, zero value = on, per API.md) and the change is recorded in DECISIONS. Confirm with the lead that a default visual change is acceptable in a minor release, and say so in the 2.1 release notes.

### N2. Nit: `textRenderer()` writes Renderer fields on every paint
`widget/root.go:1548`: `textRenderer()` writes `r.text.NoGamma` and `NoStemDarkening` on every paint. That is harmless because the Root owns its Renderer, but a comment saying the Renderer must never be shared across goroutines or Roots would stop a later refactor from turning it into a race.

### N3. Nit: colour-glyph cache keys include `adj`
The colour-glyph keys carry `adj` as well as `fg`. `adj` is derived from `fg` (except for the darkening bit), so it is redundant but harmless.

Real-machine checks:
- Windows and Linux: dark and light themes side by side at 11 to 14 px, comparing stem weight with native apps.
- macOS: confirm darkening is off and gamma alone looks right on Retina and non-Retina displays.

---

## Next
- 188 goes back to engineer-senior: fix B1 and add its regression test; then S1, S2 and the nits as they choose.
- 189 goes to engineer-senior: S1 (LRU). Then after radlib 189 merges, re-pin go.mod and fix the goldens against 192.
- 192 goes to engineer-senior: S1 (one line plus a test). Lead: decide N1.
- Merge order suggestion: 192 before 189, so 189 regenerates its goldens once. 187 and 186 have to resolve `window/doc.go` and `winapp_windows.go` with each other before 188 lands on top.
