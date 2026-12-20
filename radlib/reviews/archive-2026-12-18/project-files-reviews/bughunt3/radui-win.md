# Bug hunt 3: radui-go, area WIN (window package and platform/darwin)

Base: main 6da7588 (reference clone ~/work/radui-go, untouched). Work copy with the repro tests: ~/work/w-win, file `window/zz_win_hunt_test.go`.
Model: Claude Opus 5.5 (claude-opus-5-5).

Linux tests ran against Xvfb (`Xvfb :117`, `RADUI_E2E=1 DISPLAY=:117`). There is no Wayland compositor on this machine, so Wayland, macOS and Windows findings are confirmed by tracing the code (file:line given). `GOOS=darwin` and `GOOS=windows` `go vet ./window ./platform/darwin` are clean.

Summary

| ID | Sev | Labels | Title |
|---|---|---|---|
| WIN-1 | Medium | bug | window (X11, Wayland, macOS): drawing into a Framebuffer after Close (or after a resize) crashes the process with SIGSEGV |
| WIN-2 | Medium | bug, security | window (Windows): password fields don't keep the input method out (TextInputSpec.Password ignored), contrary to the README |
| WIN-3 | Medium | bug | window (X11): popups taller or wider than the monitor are not shrunk, so the menu runs off screen and can't scroll (#56 behaviour missing on X11) |
| WIN-4 | Low | bug | window (Windows): NewWindow after App.Close returns a Window around a nil backend; FramePending, FramebufferAge and Native then panic |
| WIN-5 | Low | bug | window (Wayland): closing a window doesn't clear drag-and-drop state; drops and drag ends are reported for the closed window |
| WIN-6 | Low | bug | window (Wayland): clipboard and drop data over 64 MiB are silently cut to 64 MiB and reported as a success |
| WIN-7 | Low | bug | platform/darwin: GoString stops at the first NUL, so macOS clipboard and input-method text is cut there |
| WIN-8 | Low | bug | window (macOS): Close of a window that is composing leaves the process-wide hasMarkedText/markedRange replies set |
| WIN-9 | Low (suspected) | bug | window (Windows): the global `creating` handler is shared by the UI threads of different Apps without a lock |

---

## WIN-1: window (X11, Wayland, macOS): drawing into a Framebuffer after Close (or after a resize) crashes the process with SIGSEGV
Severity: Medium. Labels: bug.

Where:
- X11: `window/x11_linux.go:769-779` (`freeBuffer` calls `syscall.Munmap(ww.buf.data)`, but `ww.buf.surf` still points at the unmapped memory). It is reached from `close()` (x11_linux.go:1025) and from `framebuffer()` on a resize.
- Wayland: `window/wayland_linux.go:733-740` (`shmBuffer.destroy` calls `memfd.File.Close`, which unmaps `Data`; `sb.surf` and `sb.view` keep aliasing it). It is reached from `wlWindow.close()` (wayland_linux.go:642) and from `framebuffer()`, which drops idle buffers of the wrong size.
- macOS: `window/cocoa_darwin.go:954-977` (`close` unlocks and `Release`s the IOSurfaces while `cw.curView` / the app's Surface still aliases the locked base address).

What is wrong: the gfx.Surface handed to the app is not emptied before its memory is unmapped. The Windows backend guards against exactly this (`win32_windows.go:756-768`, `freeDIB`: "Empty it so that a caller still holding it from before a resize or Close draws nothing instead of writing to freed memory"). The other three backends don't. So any app or widget that still holds a Surface from `Framebuffer()` when the window closes (for example, it closes on a CloseEvent between fetching the framebuffer and painting) gets an unrecoverable `fatal error: fault`, not a recoverable panic.

Trigger and evidence (X11 with MIT-SHM, run):
```go
func TestHuntX11FramebufferAfterClose(t *testing.T) {
	needX11E2E(t)
	a := NewApp(); defer a.Close()
	w, _ := a.NewWindow(Options{Width: 200, Height: 150})
	fb := w.Framebuffer()
	w.Close()
	fb.Clear(gfx.RGB(255, 0, 0)) // the munmapped memory
}
```
```
$ RADUI_E2E=1 DISPLAY=:117 go test -count=1 -run TestHuntX11FramebufferAfterClose -v ./window
    zz_win_hunt_test.go:76: framebuffer 200x150, 120000 bytes
    zz_win_hunt_test.go:78: after Close the app's Surface still says 200x150, 120000 bytes; drawing into it now
unexpected fault address 0x7ff6f42ad000
fatal error: fault
[signal SIGSEGV: segmentation violation code=0x1 addr=0x7ff6f42ad000 pc=0x62af4b]
...gfx.(*Surface).Clear ... zz_win_hunt_test.go:79
```

Impact: the whole process dies with no chance to recover, and it only takes a held Surface plus Close (or a resize, for an app that keeps its Surface across frames). The same API works safely on Windows.

Fix: before unmapping, empty every Surface that aliases the buffer (`Pix, W, H = nil, 0, 0`), as `freeDIB` does: in x11 `freeBuffer` (buf.surf), Wayland `shmBuffer.destroy` (sb.surf, sb.view) and Cocoa `close`/`framebuffer` (cw.curView).

## WIN-2: window (Windows): password fields don't keep the input method out (TextInputSpec.Password ignored), contrary to the README
Severity: Medium. Labels: bug, security.

Where: `window/win32_windows.go:847` `func (ww *winWindow) textInput(*TextInputSpec) {}` (also `winapp_windows.go:76`). Text comes from `WM_CHAR` (`win32_windows.go` `char`), and `VK_PROCESSKEY` presses are left to the IME (`keyMessage`).

What is wrong: `window/README.md:1712` says: "With spec.Password set, macOS, Windows and X11 keep the input method out (keys are typed with the keyboard layout and never reach it)". DECISIONS.md:162 also calls it "the macOS and Windows rule". On Windows, though, `EnableTextInput` is a no-op. The thread's default IMM/TSF context stays associated with the window, so in a focused password field a Japanese, Chinese or Korean IME (or any TSF text service) composes the password. It shows the password in clear text in its own composition window and can learn it into its user dictionary or prediction history. Nothing calls `ImmAssociateContext(hwnd, 0)` / `ImmAssociateContextEx`, which radlib already wraps (radlib `sys/win32/imm_dwm_windows.go`), and nothing else does what `ES_PASSWORD` does.

Trigger: on Windows, with an IME active (e.g. Microsoft IME, Japanese), focus a widget.TextField that has Password set and type: the IME's composition window shows the typed characters, and the commit arrives as TextEvents.

Impact: the same class as #61 (macOS, labelled bug and security): password disclosure on screen and persistence in the IME's learning data. The behaviour the README promises is not there.

Evidence: traced. There is no Imm* or TSF call anywhere in `window/*windows*.go` (`grep -i imm` matches only DWMWA_USE_IMMERSIVE_DARK_MODE).

Fix: in `winWindow.textInput`, detach the input context while `spec != nil && spec.Password` (`ImmAssociateContextEx(hwnd, 0, 0)`, or keep the old HIMC and `ImmAssociateContext(hwnd, 0)`), and restore it otherwise.

## WIN-3: window (X11): popups taller or wider than the monitor are not shrunk, so the menu runs off screen and can't scroll (#56 behaviour missing on X11)
Severity: Medium. Labels: bug.

Where: `window/x11popup_linux.go:171-200` (`place`). `w.width, w.height = o.Width+2*o.Margin, o.Height+2*o.Margin` (line 193) is never capped to the monitor. `PlacePopup` then pins a too-tall popup to the top of the screen, and it runs past the bottom.

What is wrong: the #56 fix relies on the backend reporting a smaller size: Wayland adds `AdjustResizeY` (popup_linux.go:131-137), and macOS cuts the popup to the screen (popup_darwin.go:79-82). widget/popup.go:149-156 then takes the smaller `Size()` and the menu scrolls. The X11 backend, added after #56, does neither, so the widget lays out the full height and the bottom items can't be reached.

Evidence (run, Xvfb 1280x1024):
```go
p, _ := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 50, H: 20}, Side: PopupBelow, Width: 200, Height: 3000, Margin: 4})
pw, ph := p.Size()   // expect ph-8 <= monitor height
```
```
$ RADUI_E2E=1 DISPLAY=:117 go test -count=1 -run TestHuntX11TallPopup -v ./window
    zz_win_hunt_test.go:55: monitor {X:0 Y:0 W:1280 H:1024 ...}, popup size 208x3008 at 6,-4 (top-level content)
    zz_win_hunt_test.go:57: popup of height 3008 (content 3000) is taller than the 1024 px monitor: its bottom is off screen and no ResizeEvent shrank it
--- FAIL: TestHuntX11TallPopup
```

Impact: on X11-only sessions, long menus, combo lists and submenus are cut off with no way to reach the hidden items, which is the #56 bug again on this backend.

Fix: in `place`, clamp `o.Width`/`o.Height` to `floor(screen.W)`/`floor(screen.H)` before `x11PopupPos` and the size assignment, as popup_darwin.go:82 does. `reposition` already reports the size change.

## WIN-4: window (Windows): NewWindow after App.Close returns a Window around a nil backend; FramePending, FramebufferAge and Native then panic
Severity: Low. Labels: bug.

Where: `window/winapp_windows.go:19-27` together with `uithread.go:163-166`. After `App.Close`, `ui.stopped` is true, so `a.b.ui.call(...)` returns without running. `ww` and `err` stay nil, and `newWindow` returns `winWin{nil}, nil`. `App.NewWindow` (window.go:115) checks `a.err` but not `a.closed`, so it returns a live-looking `*Window` and appends it to `a.windows`. The methods that don't go through `call` dereference the nil `*winWindow`: `winWin.pending` (winapp_windows.go:74, read by `Window.FramePending`), `framebufferAge` (:58), `native` (:79), `previousFrame`, `reposition`.

Trigger: `a.Close(); w, err := a.NewWindow(Options{}); w.FramePending()` gives a nil pointer dereference panic on Windows. On X11 the same sequence returns `err = "x11: connection closed"` (checked: `TestHuntNewWindowAfterClose` logs `NewWindow after Close: w=false err=x11: connection closed`).

Impact: a panic instead of an error, and only on Windows.

Fix: return an error from `App.NewWindow` (and `NewPopup`) when `a.closed`, and/or have `winApp.newWindow` return an error when `ww == nil`.

## WIN-5: window (Wayland): closing a window doesn't clear drag-and-drop state; drops and drag ends are reported for the closed window
Severity: Low. Labels: bug.

Where: `window/wayland_linux.go:642-675` (`wlWindow.close`) clears `kbFocus` and `ptrFocus` but not `b.clip.dnd.win`, `dnd.srcWin` or `dnd.src`. `window/dnd_linux.go:40-75` (OnMotion, OnDrop) and :113-129 (`end`) then push `DropEvent` / `DragEndEvent` with `Window: d.win.w` / `ww.w` for the closed window. OnDrop also receives the data and calls `Finish` for it. The X11 backend handles this (`x11dnd_linux.go:828-838`, `dndClosed`: clears the drop, cancels the app's own drag, "dragEnd sends nothing for a closed window"), and so does Cocoa (`cocoa_darwin.go` close clears `b.dnd.win` and `b.dnd.srcWin`).

Trigger: start a drag out of a window (or hover a drag over a popup or window) and close that window before the drag ends, for example a menu popup that closes while a drag passes over it. Events whose Target is a closed Window come out of Poll, and the app's own wl_data_source stays alive until the compositor cancels it.

Impact: events for a closed window. A drop can be delivered to a Root for coordinates of a surface that is gone. The behaviour differs between backends.

Fix: in `wlWindow.close`, if `d.win == ww`, destroy `d.offer` (unless it is the selection) and nil `d.win`. If `d.srcWin == ww`, destroy `d.src`, nil it and push nothing.

## WIN-6: window (Wayland): clipboard and drop data over 64 MiB are silently cut to 64 MiB and reported as a success
Severity: Low. Labels: bug.

Where: `window/clipboard_linux.go:185` (`receive`): `return io.ReadAll(io.LimitReader(f, 64<<20))`. `LimitReader` returns EOF at the limit, so `ReadAll` returns the first 64 MiB with a nil error. `clipboard()` then reports `ok == true` and OnDrop pushes a `DropDrop` with the truncated data. The X11 path (internal/x11/selection.go:569, 609) returns an error, "x11: selection too large", for the same case.

Trigger: paste, or drop, more than 64 MiB from another Wayland client (a large text/uri-list or text). The app gets a truncated string, which may also end in the middle of a UTF-8 sequence, as if it were complete.

Impact: silent data loss presented as success. X11 and Wayland disagree.

Fix: read through `io.LimitReader(f, 64<<20+1)` and return an error when more than 64 MiB arrive.

## WIN-7: platform/darwin: GoString stops at the first NUL, so macOS clipboard and input-method text is cut there
Severity: Low. Labels: bug.

Where: `platform/darwin/objc_darwin.go:326-331`. `GoString` is `ffi.GoString(UTF8String)`, a C-string scan that stops at the first 0 byte (radlib `sys/ffi/ffi_darwin.go:211-220`). It is used by `cocoa_darwin.go:1014` (`clipboard`), `class_darwin.go:216-224` (`Text`, for insertText:/setMarkedText: in ime_darwin.go) and dnd `readDrop` file URLs. `String()` (objc_darwin.go:312-323) deliberately accepts NUL bytes ("unlike stringWithUTF8String: it accepts NUL bytes inside s"), so the round trip isn't symmetric.

Trigger: on macOS, `a.SetClipboard("a\x00b"); a.Clipboard()` returns `"a", true`. Text copied from another app that contains U+0000 is also cut at that point, with no error. Linux and Windows return the whole string.

Impact: silent truncation of clipboard and IME text on macOS only.

Fix: read the bytes with `lengthOfBytesUsingEncoding:` plus `getBytes:maxLength:usedLength:encoding:options:range:remainingRange:` (or `dataUsingEncoding:` with `length`/`bytes`) instead of `UTF8String`.

## WIN-8: window (macOS): Close of a window that is composing leaves the process-wide hasMarkedText/markedRange replies set
Severity: Low. Labels: bug.

Where: `window/cocoa_darwin.go:935-952` (`close`) sets `cw.text = nil` directly. Unlike `textInput(nil)` (`ime_darwin.go:117-140`), it neither discards the marked text through the input context nor calls `setMarked("")`. The stub replies are shared by every content view (`ime_darwin.go:22-23`: "The replies are shared by every view"), so after closing a window with an active composition, every other window's view keeps answering `hasMarkedText` = YES and a non-empty `markedRange`, while its own `cw.marked` is "".

Trigger: on macOS, start a composition (e.g. Japanese kana not yet committed) in a text field of window A, then close A from the app (e.g. on a shortcut or a timer). Focus a field in window B: AppKit and the input method see marked text that doesn't exist (wrong `markedRange` answers to the IME, and possibly a stray `unmarkText`/replacement range on the next composition).

Impact: input-method misbehaviour in other windows after a close in the middle of a composition. It is confirmed by tracing; the visible effect depends on the input method.

Fix: in `close`, if `cw.marked != ""`, call the same path as `textInput(nil)` (discardMarkedText, `cw.marked = ""`, `setMarked("")`) before dropping the spec.

## WIN-9 (suspected): window (Windows): the global `creating` handler is shared by the UI threads of different Apps without a lock
Severity: Low. Labels: bug.

Where: `window/win32_windows.go:72` (`creating msgHandler`, a package variable), written at :164-166 (setupWin32) and :310-313 (newWindow) and read in `globalProc` (:84) on WM_NCCREATE. Each App has its own UI thread (the doc.go:63 design), so two Apps that create windows at the same time from different goroutines race on `creating`. App B's handler can be bound to App A's HWND in `hwndTable`, so A's window messages go to B's backend.

Trigger: two Apps on two goroutines calling NewApp/NewWindow at the same moment, which `go test -race` would flag. It is suspected because whether several Apps at once are supported is not stated explicitly (each App must be used from one goroutine).

Fix: guard creation with a mutex held across CreateWindowEx, or pass the handler through `lpParam` (CREATESTRUCT.lpCreateParams) instead of a global.

---

Checked and found sound (no finding): uiThread hand-off, yield and stop (including Close from inside a modal-loop yield); shortcut parse/format round trip (fuzzed 490k inputs on both the mac and non-mac paths, no mismatch); secureInput balance and its macOS call sites (close, runModal); X11 XDND type-list bounds and atom cache; X11 IME password gating; portal file-dialog cancel/close races; Wayland keymap fd handling; X11 Xft.dpi parsing.
