# Bug hunt 4: radui-go, area WIN (window package, platform/darwin)

Base: main 812973c. Worktree /root/w/wt-win (branch hunt4-win, not pushed).
Model: Claude Opus 5.5 (claude-opus-5-5).

Linux tests ran against Xvfb (`Xvfb :147 -screen 0 1280x1024x24`, `RADUI_E2E=1 DISPLAY=:147`). There is no Wayland compositor here, so the Wayland, macOS and Windows checks are by tracing the code. `GOOS=darwin go vet ./window ./platform/darwin` and `GOOS=windows go vet ./window` are clean.

## Hunt-3 fix verification

| Hunt-3 | Issue | Result | Evidence |
|---|---|---|---|
| WIN-1 framebuffer after Close SIGSEGV | #158 | HOLDS | X11 repro run: `TestHuntX11FramebufferAfterClose` now logs "after Close the app's Surface still says 0x0, 0 bytes ... no crash", PASS. Wayland: `shmBuffer.destroy` empties `sb.view`/`sb.surf` before `file.Close` (wayland_linux.go:743-750), and `setView` re-points the single view object, so the one the app holds is the one emptied. Cocoa: `releaseView` empties the per-IOSurface view before every `s.Release()` (cocoa_darwin.go framebuffer keep-loop and close). `TestEmptySurfaceDrawsNothing` PASS. |
| WIN-2 Windows password IME | #159 | HOLDS (trace; needs-josh for a real IME) | `winWin.textInput` -> `imeGate.set` -> `detachIME` on the UI thread: cancels the composition (`ImmNotifyIME CPS_CANCEL`) and `ImmAssociateContextEx(hwnd,0,0)`; non-password field restores with `IACE_DEFAULT` (win32_windows.go:850-874, winapp_windows.go:79-86). Whether TSF-only text services honour the NULL association can only be seen on Windows. |
| WIN-3 X11 tall popup | #160 | HOLDS | Repro run: `TestHuntX11TallPopup` PASS, popup 208x1032 for 3000 asked (content 1024 = monitor, plus 2x4 margin). Clamp at x11popup_linux.go:192-197. |
| WIN-4 Windows NewWindow after Close | #161 | HOLDS | `App.NewWindow` returns `errAppClosed` when `a.closed` (window.go:119-123); `winApp.newWindow` also returns it when `ww == nil`. Repro `TestHuntNewWindowAfterClose` logs `err=window: app is closed`. `NewPopup` after Close fails on the closed parent (popup.go:107). |
| WIN-5 Wayland DnD after close | #162 | HOLDS (trace) | `wlWindow.close` calls `dndClosed` (wayland_linux.go:650, dnd_linux.go:78-97): drops the offer and win, destroys the own source; OnMotion/OnDrop/OnLeave all check `d.win == nil`. `TestWaylandDnDClosedWindow` PASS. |
| WIN-6 Wayland 64 MiB cut | #163 | HOLDS | `readAtMost` reads limit+1 and returns `errReceiveTooLarge` (clipboard_linux.go:190-203). `TestReadAtMost` PASS. |
| WIN-7 darwin GoString NUL | #164 | HOLDS (trace) | `GoString` now copies `dataUsingEncoding:NSUTF8StringEncoding` `bytes`/`length` (objc_darwin.go:325-345), falling back to `UTF8String` only for a non-convertible string. |
| WIN-8 macOS close while composing | #165 | HOLDS (trace) | `close` captures `composing`, sets `cw.text = nil`, then `discardMarked()` (discardMarkedText through the input context, `cw.marked = ""`, `setMarked("")`) while the view still exists (cocoa_darwin.go:967-974, ime_darwin.go:142-162). |
| WIN-9 (suspected) Windows `creating` global | unfiled | CONFIRMED by trace, filed below as WIN-1 | see below |

## Findings

| ID | Sev | Labels | Title |
|---|---|---|---|
| WIN-1 | Low | bug, needs-josh | window (Windows): the global `creating` handler is shared by the UI threads of different Apps without a lock, so a window can be bound to another App's handler or to none |

No other new bugs found in the code changed since hunt 3 (cocoa_darwin.go, ime_darwin.go, win32_windows.go, winapp_windows.go, window.go, wayland_linux.go, dnd_linux.go, clipboard_linux.go, x11_linux.go, x11popup_linux.go, objc_darwin.go).

---

## WIN-1: window (Windows): the global `creating` handler is shared by the UI threads of different Apps without a lock, so a window can be bound to another App's handler or to none
Severity: Low. Labels: bug, needs-josh (to observe; the code path is confirmed by tracing).

Where: `window/win32_windows.go:72` (`creating msgHandler`, package variable), written at :164/:166 (`setupWin32`, message window) and :314/:317 (`newWindow`), read in `globalProc` :84-86 on `WM_NCCREATE`.

What is wrong: each App runs its Windows code on its own locked OS thread (doc.go:63, README.md:51: "Each App's windows live on an OS thread of their own"), so two Apps used from two goroutines create windows on two threads at once. `WM_NCCREATE` is sent synchronously inside `CreateWindowEx` on the creating thread, and `globalProc` takes whatever `creating` holds at that moment. Interleaving:
1. App A's thread: `creating = wwA` (:314)
2. App B's thread: `creating = wwB` (:314)
3. A's `CreateWindowEx` -> `WM_NCCREATE` -> `hwndTable.Store(hA, wwB)` (:85-86)
4. A's thread: `creating = nil` (:317)
5. B's `CreateWindowEx` -> `WM_NCCREATE` with `creating == nil` -> no handler stored; every message of hB goes to `DefWindowProc`.
Result: A's window messages (input, WM_SIZE, WM_PAINT, WM_CLOSE) are handled by B's `winWindow` and pushed to B's App queue (B's handler runs on A's thread, racing B's own goroutine); B's window has no handler at all, so its close button destroys it natively with no CloseEvent and its `ww.destroyed` never flips. The same applies to `setupWin32`'s message window (`NewApp`). It is also a plain data race (`go test -race` on Windows would flag it). It was not filed in hunt 3 because it was only suspected; the docs state that several Apps with their own threads are a supported shape, so it is confirmed.

Trigger: on Windows, two goroutines each calling `NewApp()` + `NewWindow()` at the same time (for example parallel tests, or a tool window run by a second App).

Impact: cross-App event delivery and a handler-less window, rarely (needs exact interleaving). Low.

Fix: hold a package mutex across `creating = h; CreateWindowEx; creating = nil` in both places, or pass the handler through `lpParam` (CREATESTRUCT.lpCreateParams) and read it in `WM_NCCREATE`.

Duplicate check: no issue in existing-issues.txt mentions `creating`, CreateWindowEx or several Apps on Windows; #161 (NewWindow after Close) is unrelated.

---

Checked and found sound (no finding): the #158 re-pointing scheme on Wayland (`setView`) and Cocoa (`views` map) keeps exactly one Surface object per buffer so the held one is the one emptied; previousFrame on both still checks size/view position; Cocoa `close` ordering (discardMarked before the view is released, releaseView before IOSurface Release); `discardMarked` during close drops this view's recorded calls since `cw.text` is nil first, and `RADUI_COCOA_DEBUG` only prints a count for them (no text); `imeDebugText` hides password text; Windows `imeGate` only calls Win32 on a change and `detachIME` skips destroyed windows; Wayland `dndClosed` vs later leave/drop events; `readAtMost` boundary; X11 popup clamp is in logical units; App clipboard calls after App.Close (X11 run: no hang or panic).

Repro tests: none new (the one finding is confirmed by tracing). The hunt-3 repro file was rerun from /mnt/project-files/reviews/bughunt3/radui-repro-tests/window/zz_win_hunt_test.go:
```
$ RADUI_E2E=1 DISPLAY=:147 go test -count=1 -run 'TestHunt|TestEmptySurface|TestReadAtMost|TestWaylandDnDClosed' -v ./window
--- PASS: TestHuntNewWindowAfterClose   (err=window: app is closed)
--- PASS: TestHuntX11TallPopup          (popup size 208x1032 for 3000 asked)
--- PASS: TestHuntX11FramebufferAfterClose (Surface 0x0 after Close, no crash)
--- PASS: TestWaylandDnDClosedWindow / TestEmptySurfaceDrawsNothing / TestReadAtMost
```
