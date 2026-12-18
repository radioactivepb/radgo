# Review 2: radui-go Windows branches (2.1), 2026-12-17

Reviewer: engineer-reviewer (Opus 5.5). The author model was also Opus 5.5, so this is a same-strength review.

Branches, compared with origin/v2:

| Branch | Head | Issue | Verdict |
|---|---|---|---|
| v2-49-windows-popups | 04d0c53 | #49 | **Approve with nits** |
| v2-52-windows-dnd | 5158a17 | #52 | **Approve with nits** (1 Should fix) |
| v2-51-windows-uia | c41c665 | #51 | **Changes required** (1 Blocker) |

All three merge together with small conflicts that are easy to resolve (recipe below). Nothing has run on real Windows. This review read the code against the Win32, OLE and UIA contracts. It found no fault in the COM vtables, IIDs, reference counting or calling conventions.

## What was run (Linux host, go1.26.12)

Scratch worktree `/root/work/wt-rev2-merge`, detached at origin/v2. I merged popups, then dnd, then uia, resolved the conflicts by hand and nothing was pushed. Each branch tip was also checked alone in its own detached worktree.

- `GOOS=windows GOARCH={amd64,386,arm64} go vet ./window/ ./a11y/ ./internal/...` on each branch tip: clean (9 of 9).
- The same vet on the merge, plus `./widget/ ./examples/widgets/`: clean for amd64, 386 and arm64.
- `go build ./...` for linux and for windows amd64, arm64 and 386 on the merge: OK.
- `go vet ./...` (linux) on the merge: clean.
- `go test -short ./window/ ./a11y/ ./internal/winhook/ ./widget/` on the merge: all ok.
- `go test -short -race ./window/ ./a11y/ ./internal/winhook/` on the merge: ok.
- `GOARCH=386 go test -short ./window/ ./a11y/` on the merge: ok.
- `GOOS=windows GOARCH=amd64 go test -c` for window and a11y on the merge: compiles.
- Not run: anything on real Windows, Wine, or the RADUI_E2E UIA test.

## Merging the three together

Merge order popups → dnd → uia. These files conflict:

- **popups + dnd:** PLAN.md, README.md, window/doc.go, window/win32_windows.go, window/winapp_windows.go.
- **+ uia:** window/win32_windows.go.

Resolution, which builds, vets and passes the tests above:

1. **window/winapp_windows.go.** Keep popups' `reposition` through `h.call`, and keep dnd's `acceptDrop` through `h.call`. Each branch has one of the two on the UI thread; dropping either one is a data race on backend state.
2. **winWindow struct.** Keep both `popup *popupState` and `drop *dropTarget`. Delete the stub `reposition` that dnd still carries, because popups defines the real one.
3. **globalProc.** Call `watchPopups(mh, msg, wp)` first, then uia's `if _, ok := mh.(*winWindow); ok { uiaHook(...) }`.
   - Popups are `*popupProc`, not `*winWindow`. So `watchPopups` keeps ignoring them, and the UIA hook stays on top-level windows only. See U2 for what that means.
   - Run gofmt afterwards: the resolution leaves a stray blank line.
4. **Docs.** The dnd and uia branches still describe Windows popups as "NewPopup returns ErrNoPopups". Take popups' wording, then add the DnD and UIA sentences.

Semantic interactions I checked:

- **DnD on popups.** dnd registers every window's IDropTarget in WM_CREATE, and `popupProc.handle` passes WM_CREATE on to `winWindow.handle`. So popups become drop targets, as dnd's DECISIONS entry intends.
- **COM apartments.** The UIA adapter thread is its own LockOSThread'd MTA thread. It never touches the UI thread, so it does not conflict with comInit (STA) or OleInitialize on the UI thread.

## v2-49-windows-popups (04d0c53): Approve with nits

The design follows the Win32 rules for owned popups:

- WS_POPUP, layered, NOACTIVATE and TOOLWINDOW, not TOPMOST.
- Created on the owner's thread through `ui.call`.
- UpdateLayeredWindow with premultiplied per-pixel alpha (AC_SRC_ALPHA).
- MA_NOACTIVATE, so the keyboard stays with the top-level.
- WM_SHOWWINDOW(SW_PARENTOPENING) is swallowed, so a dismissed popup stays hidden when the owner is restored.
- `Window.Close` closes children first, so Windows never destroys an owned popup behind the app's back.

DPI and multiple monitors are handled correctly under PER_MONITOR_AWARE_V2:

- ClientToScreen and MonitorFromPoint work in physical pixels.
- GetDpiForMonitor gives the scale of the monitor under the anchor.
- The framebuffer size (`scaled(o.Width+2m, scale)`) equals `placeDevice`'s W and H, so the UpdateLayeredWindow size matches the DIB.
- A submenu maps its anchor through its parent popup's own scale (`anchorThroughPopup`).
- `popupDismissal` and the placement arithmetic are platform-free and tested.

Findings:

- **P1 Nit**, window/winapp_windows.go:39: `newPopup` lacks the `ww == nil` check that `newWindow` has (#161). If the UI thread has stopped, `ui.call` runs nothing and `winWin{nil}` is returned. That is not reachable today, because `App.Close` closes the windows and `NewPopup` checks `w.closed`. Fix: return `errAppClosed` when `ww == nil`, as `newWindow` does.
- **P2 Nit**, window/popup_windows.go `placement`: `LX`/`LY` (Position) are converted with the top-level's scale even when the popup sits on a monitor with another scale. This is consistent with how `widget` and `anchorThroughPopup` use Position, so it is not a bug. Add one comment so nobody "fixes" it.
- **P3 Nit**, window/popup_windows.go `presentPopup`: a popup whose window Windows has already destroyed would return an UpdateLayeredWindow error on every frame. This is unreachable while children are closed first; no action.

Real-machine checks (add to the 2.1 smoke kit):

- A menu and a submenu across two monitors with different scales.
- A menu near the task bar.
- Alt+Tab away, and a click on the desktop, while a menu is open.
- Minimize then restore with a menu open; the menu must stay closed.
- Tooltip click-through (Passive).

## v2-52-windows-dnd (5158a17): Approve with nits

Checked against the OLE contracts:

- **IIDs.** IUnknown, IDropTarget 00000122, IDropSource 00000121 and IDataObject 0000010e are correct.
- **Vtable order.** IDropTarget's 7 slots, IDropSource's 5, and the IDataObject slots used (Release 2, GetData 3, QueryGetData 5, SetData 7) are correct.
- **QueryInterface.** It answers only IUnknown and the object's own IID, zeroes `*ppv`, and AddRefs before returning.
- **Reference counting.** Our object reference plus OLE's from RegisterDragDrop; RevokeDragDrop then Release. A failed Register releases the object. The target holds a reference across the yield, and `targetOf` catches a window the app closed during the yield.
- **Calling conventions.**
  - The POINTL is passed by value: one register on amd64 and arm64 (AAPCS64 composite of 8 bytes or less), two stdcall slots on 386. The argument counts match exactly, so the 386 stack is popped correctly.
  - DWORD arguments are truncated to 32 bits.
- **Struct layouts.** FORMATETC and STGMEDIUM are correct on 32 and 64 bit. DROPFILES has `pFiles` at 0 and `fWide` at 16.
- **GC safety.** COM objects live in CoTaskMemAlloc memory that holds only a pointer to a global vtable. Every pointer argument goes through `//go:uintptrescapes`: `comCall`, and radlib `Proc.Call`. That includes `&effect` across DoDragDrop's modal loop, during which Go callbacks run and the stack may move.
- **Thread affinity.** OleInitialize, RegisterDragDrop and DoDragDrop all run on the UI thread, which is a locked OS thread and an STA. OleInitialize nests over #86's CoInitializeEx, and RPC_E_CHANGED_MODE turns DnD off.
- **Untrusted data.**
  - GlobalSize is capped at 64 MiB before `unsafe.Slice`.
  - `parseDropFiles` never reads past the end.
  - Every result is a copy, so nothing keeps the locked HGLOBAL.
  - Link URLs are capped at 64 KiB and control characters are rejected.
  - Files are never answered as a move.

Findings:

- **D1 Should fix**, window/dnd_windows.go:462-471 (`readDrop` text/uri-list) and dnd_win.go:218. The 64 MiB cap bounds the *input* HGLOBAL, not the decoded *output*.
  - Each UTF-16 unit of 2 bytes can become a 3-byte UTF-8 character, and `pathFileURI` percent-escapes it to 9 bytes. So a 64 MiB CF_HDROP can produce a DropEvent.Data of roughly 290 MiB, plus intermediate copies.
  - API.md "Limits and budgets" asks for the decoded size to be bounded.
  - Fix: track the output length while building `uris` and refuse (DropLeave) past `maxDropMem`, or cap the name count. Add a test with a large wide CF_HDROP of non-ASCII names.
- **D2 Nit**, window/win32_windows.go:237-240 (`close`): when the app closes during an OLE callback (oleDepth > 0), `comUninit` runs before the deferred OleUninitialize.
  - This is harmless in practice: the apartment's count is still more than zero, and OleUninitialize does the final CoUninitialize.
  - MSDN asks for OLE to be uninitialized before the last CoUninitialize. Fix: defer `comUninit` together with `oleDone` when `oleDepth > 0`.
- **D3 Nit**, window/dnd_win.go `dropEffect`: it ignores grfKeyState, so Ctrl or Shift never changes the cursor (always copy). That is fine for 2.1. State it in the doc so smoke testers don't file it as a bug.
- **D4 Nit**, DECISIONS (2026-12-17 line): duplicate helpers with v2-186-rich-clipboard (`clipcodec.go`) are flagged for de-duplication after merge. Track that in an issue so it is not forgotten.

Real-machine checks:

- Drop files from Explorer: same drive with Shift held (must not move), and a UNC path.
- Drop a link from Edge's address bar.
- Drop ANSI-only text (an old app).
- Drag text, files and a link out to Notepad, Explorer and the desktop.
- Drag between two radui windows, and onto a popup.
- Close the app during a drag hover.
- Repeat on arm64 and on 386 (WoW64), because of the POINTL ABI.

## v2-51-windows-uia (c41c665): Changes required

Checked:

- **Trampolines (uiatramp_windows_amd64.s, uiatramp_windows_arm64.s).**
  - amd64 moves X1/X2 into DX/R8. ElementProviderFromPoint's `out` stays in R9. ITextProvider::RangeFromPoint's 16-byte UiaPoint arrives by reference in RDX and needs no trampoline.
  - arm64 moves D0/D1 into X1/X2 after saving `out` from X1 to X3. UiaPoint is an HFA (two doubles in D0/D1). Only R16 (IP0) is clobbered; R27/REGTMP is avoided.
  - 386 passes doubles and UiaPoint as stack words, and the thunk arities match `wordsOf`.
- **VARIANT by value.** Four words on 386; a pointer on 64-bit (more than 16 bytes, so by reference on arm64 too).
- **Thunks and dispatch.** About 100 NewCallback thunks are made once and never freed. `dispatch` recovers panics, checks the arity, and NULL-checks and zeroes out parameters before any work.
- **Object blocks.** Blocks live outside the Go heap. The live map keeps the Go side alive. `incRef` refuses an object already at zero, and `free` is guarded against a double free.
- **Threads.**
  - Providers run on UIA's threads and read an atomic snapshot.
  - Actions are queued to `OnRequest` and never run app code on the UIA or UI thread.
  - Events and disconnects run on the adapter's own locked MTA thread.
  - The WM_GETOBJECT hook calls out with no lock held and recovers panics.
  - Geometry uses ClientToScreen plus GetDpiForWindow, which matches the backend's w.scale.
  - A password's Value is refused.
  - Client strings are capped at 1 Mi units.

Findings:

- **U1 Blocker**, a11y/uiatext.go:157 (`enclosing`), 208 (`moveBy`) and 40 (`maxMoves = 1<<20`). `enclosing` re-segments from the start of the *line* on every call, so each Character or Word step costs O(line length).
  - Move and MoveEndpointByUnit take the step count from the client, capped at 1<<20, and run under `r.mu`.
  - Measured on Linux, using this package's own `moveBy`: a 200 KB text of one line takes 4.4 s for 2000 Character steps from the middle of the line, and 128 ms for 2000 Word steps from the start.
  - A count of 1<<20 is about 40 minutes with the range locked. Normal screen-reader reading of a long one-line text is O(L²) overall.
  - This breaks API.md "Limits and budgets" (no quadratic algorithms on untrusted input; the count comes from another process) and can hang Narrator or NVDA on a large text field.
  - Fix:
    - Segment forward from `b` for nextBoundary. For prevBoundary, segment back from a bounded window, or cache the segment boundaries of the line per snapshot.
    - Bound the total work of one call: a byte budget, returning the steps made so far.
    - Add a test that times a Move of 1<<20 steps on a 1 MB line.
- **U2 Should fix (merge with #49)**, window/win32_windows.go:117 on the merge. The UIA hook serves top-level HWNDs only, and native popups (`*popupProc`) answer WM_GETOBJECT with DefWindowProc.
  - Menu items stay in the top-level's tree (widget run.go: "popups belong to their window's root"), and their BoundingRectangles are correct through the top-level's mapping.
  - However, ElementProviderFromPoint is never asked for points over a popup HWND. Mouse-mode hit testing (Narrator mouse, Inspect hover) therefore finds an empty pane, and every open popup shows up in the UIA desktop tree as an extra empty window.
  - Fix:
    - Either forward WM_GETOBJECT for popups to the owner's root, e.g. via a host provider that reports the popup as a fragment of the root, as UIA_DESIGN allows.
    - Or, at minimum, document it as a known gap in README "Known gaps" and the a11y docs, and put it on the smoke list.
- **U3 Should fix**, a11y/uiatext.go:554 (`rangeFindText`, case-insensitive path): EqualFold is tried at every rune start, so it is O(len(hay) × len(needle)), and the needle comes from the client (up to 1 Mi units). Fix: return early when `len(needle) > len(hay)`, and bound the work with a budget, or do a case-folded index on a folded copy for ASCII.
- **U4 Nit**, a11y/uia_open_windows.go:28: CoInitializeEx's result is ignored, but `adapterThreadExit` (CoUninitialize) always runs. If the thread were already in an STA (it can't be: it is a fresh locked thread), the counts would not balance. Check `hr >= 0` before deferring the exit.
- **U5 Nit**, widget/accessconn.go:74-75: the re-wrapped doc comment line is longer than the surrounding lines. Reflow it.

Real-machine checks:

- Narrator and NVDA on a long single-line TextField (after U1): word and character navigation, and "read all".
- Inspect and Accessibility Insights: tree, properties and patterns.
- Hover over an open menu (U2).
- Focus events when a menu opens.
- RangeValue SetValue and ElementFromPoint on arm64 and on 386 (trampolines and stack words).
- A window closing while Narrator is attached (WM_DESTROY cleanup).

## Rules

- No cgo and no outside dependencies in any branch: stdlib and radlib only.
- Assembly is limited to the UIA trampolines, which DECISIONS and UIA_DESIGN justify.
- API changes are additive only; the window and widget exports are unchanged apart from docs.
- I did not run apicompat.

## Cleanup

I removed the scratch worktrees afterwards and pushed nothing.
