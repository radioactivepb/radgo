# radui-go v1.2 bug hunt: platform, window, a11y, text, gfx, apps, examples (not widget/)

Reviewer: engineer-reviewer + engineer-qa, Opus 5.5, worktree ~/work/wt/bh-ui-b (detached at origin/main 77f22a2).
Scope: `git diff v1.1.0..origin/main -- . ':!widget'` (66 files): native macOS menu bar (#94: window/menu.go, menuplan.go, menu_darwin.go, cocoa_darwin.go, desktop_darwin.go), RTL popup sides (window/popup*.go), AT-SPI and IBus peer uid (#107: a11y/atspi_linux.go, internal/ibus/client.go), RoleTerminal (#45), Wayland ext-proxy / staging protocols / touch / ShmImage+xcursor / zombie fds (RadTerm PRs #41 #42 #44 #46 #66), text inline boxes, superscript and the #112 wrap, plus the Wayland backend code these call.
Open issues were checked (radui-go, state=open): none of the findings below is already filed.

**Result: 0 high, 0 medium, 4 low.** The new code is in good shape; nothing found crashes or misbehaves on normal use. All four findings are in the Wayland layer or docs.

Platform caveat: the macOS menu bar code (menu_darwin.go, cocoa_darwin.go, desktop_darwin.go) can't be run here. I reviewed it from file:line only and cross-built it (`GOOS=darwin GOARCH=arm64 go vet`). The cross-platform planner (menuplan.go) was reviewed and its tests were run. Wayland was tested with socketpair probes only; no compositor was run. Windows UIA was reviewed for RoleTerminal only.

| id | sev | package | file:line | bug | proof | fix |
|----|-----|---------|-----------|-----|-------|-----|
| P1 | low | window (Wayland) | window/wayland_linux.go:1073-1080, 240-242, 729-732 | `fallbackCursor` destroys `b.cursorBuf` and then, if `newShmBuffer` fails, returns with the dead buffer still in `b.cursorBuf` and `cursorScale` unchanged. The next call destroys it again, and so does `close()`. A second `wl_buffer.destroy` goes to whatever new object has since taken the id. A second `memfd.File.Close` closes an fd number that may belong to something else by then. | probe `TestProbeDoubleDestroyHitsReusedID` (a second Destroy after delete_id turns the live object that reused the id into a zombie); `memfd.File.Close` is not idempotent (radlib sys/memfd/memfd.go:115-121) | S: set `b.cursorBuf = nil` right after `destroy()` (and/or make `shmBuffer.destroy` idempotent) |
| P2 | low | platform/wayland | platform/wayland/input.go:66-73 (Seat.Release), 195-201 (Pointer.Release), 357-363 (Keyboard.Release); output.go:89-95; data.go:196-201 (DataDevice.Release) | These `Release` methods send the destructor with plain `Send`, not `destroy`/`SendDestructor`, so the object is never zombified. Events already in flight still run its handlers after Release. `Keyboard.eventFDs` (added by #66) is therefore dead code: a released keyboard is never a zombie, so its fd signature is never used. The fd itself is safe today only because OnKeymap still runs and takes it. Touch.Release (new) does use `destroy` and documents "events still on their way are dropped", so the two are inconsistent. | probe `TestProbeKeyboardReleaseLateEvent`: after `kb.Release()` (v3) a server key event still calls OnKey; `objects[id]` is still `*wayland.Keyboard` | S: `return k.destroy(0)` etc. in each Release |
| P3 | low | window (Wayland) | window/wayland_linux.go:195-198 | When the seat loses its keyboard capability, `seatCaps` clears `kbFocus` and `repeatCode` but does not release `b.keysDown`, reset `b.mods` or send `FocusEvent{false}`, as `OnLeave` (lines 765-777) does. If the compositor makes the old wl_keyboard inert without sending leave (wlroots-style, when the last keyboard is unplugged), the app keeps keys or modifiers stuck down and believes the window is still focused. | code reading only. The compositor behaviour on capability loss is **untested** (pre-existing since before v1.1) | S: run the OnLeave cleanup for `b.kbFocus` before dropping the keyboard |
| D1 | low (docs) | window | window/menu.go:13-21 (MenuItem.Shortcut), 87-96 (SetMenu doc) vs window/cocoa_darwin.go:276-292 | The public docs say an item's Shortcut "does not choose the item: [it arrives] as a KeyEvent". On macOS, while no window is key (for example all windows minimised and the app active), Command shortcuts go to `performKeyEquivalent:` and choose the item as a MenuEvent sent to the menu owner. The behaviour is sensible, but only an internal comment describes it. | code reading (`appKey` is only consulted `if b.kbFocus != nil`) | S: one sentence in MenuItem.Shortcut / SetMenu docs |

## Details

### P1: double destroy of the fallback cursor buffer (window/wayland_linux.go)

```go
if b.cursorBuf != nil {
    b.cursorBuf.destroy()          // 1074: buf.Destroy + file.Close
}
size := 24 * scale
sb, err := newShmBuffer(b.shm, size, size)
if err != nil {
    return                          // cursorBuf still points at the destroyed buffer; cursorScale unchanged
}
```

`b.cursorScale != scale` is still true on the next pointer enter or cursor change, so line 1074 runs again on the same `shmBuffer`. `backend.close` (line 241) does the same once more. Each repeat:

- sends `wl_buffer.destroy` for an id that delete_id may already have freed and `Register` may have handed to a new buffer or callback. The compositor then destroys the wrong object, or the client errors on it later. `SendDestructor` also overwrites the live object's map entry with a zombie, which the probe shows.
- calls `syscall.Close(f.FD)` again, which closes whatever fd now has that number. The memfd that `newShmBuffer` was creating is a likely candidate.

Trigger: `newShmBuffer` fails. That happens when memfd_create or mmap fails (fd exhaustion is plausible in a terminal app with many ptys), or when a send fails on a broken connection. This is rare, so the severity is low, but the damage is to unrelated objects. The bug predates v1.1 and was found while reviewing the zombie/#46 changes. The new `SendDestructor` doc says "Call it once per object", and this call site breaks that rule.

### P2: Release methods bypass the zombie (platform/wayland)

`Keyboard.Release`, `Pointer.Release`, `Seat.Release`, `Output.Release` and `DataDevice.Release` all `return x.Send(op, nil)`. #66 added `eventFDs` to Keyboard so that "a zombie ... takes the file descriptors", but Keyboard never becomes a zombie. The window backend releases pointer and keyboard on capability loss (`seatCaps`, window/wayland_linux.go:187, 196). Late `enter`/`key`/`motion` events then still reach the backend's handlers. For example, a late `wl_keyboard.enter` sets `b.kbFocus` again after `seatCaps` cleared it. The probe:

```
--- FAIL: TestProbeKeyboardReleaseLateEvent
    OnKey ran for a key event that arrived after Keyboard.Release; objects[2] is *wayland.Keyboard
```

### P3: keyboard capability loss leaves keys down (window/wayland_linux.go:195)

`OnLeave` releases `keysDown`, zeroes `mods`, clears `focused` and pushes `FocusEvent{false}`. `seatCaps` only sets `b.keyboard, b.kbFocus = nil, nil; b.repeatCode = 0`. This is pre-existing and found by reading the code; real-compositor behaviour on capability loss is **untested**.

### D1: native menu shortcuts with no key window (macOS)

See the table row. Not run on a Mac.

## Checked, nothing found

- **menuplan.go**:
  - role extraction, separator tidy, `used` key give-up, Settings Cmd-, and Quit Cmd-Q defaults
  - Edit/Window/Help placement by role and by title
  - `sameShape`/patch versus rebuild, `appKey` (Shortcut.Match and the charactersIgnoringModifiers path)
  - `keyEquivalent` mapping, `modsKey` precedence
  - Go 1.22+ loop-variable capture (`about = &it`) is safe with go 1.24.
- **menu_darwin.go** (from reading only):
  - `walk`/`fill`/`patch` visit `m.items` in the same depth-first order
  - sender routing in `chosen` (closed-owner check), and `update` after senders in `pollState`
  - `setModal` around `runModal` (the only modal loop)
  - autorelease pools cover `setMenu`, `init` and `pollState`; `Send` with bool, int and uint64 arguments is supported.
- **Popup sides**: `PlacePopup` align-right, the Wayland positioner anchor/gravity for BelowAlignRight/AboveAlignRight, the `anchorRect` empty-axis direction, and the X11 dropdown type all match.
- **#107**:
  - `checkBusPeer` refuses on any error, compares uids and closes the conn
  - the ibus check moved onto the D-Bus conn; the non-Linux ErrUnsupported allowance is limited to file-system sockets.
- **RoleTerminal**: the AT-SPI role 60 table, the nsax AXTextArea mapping and the UIA patterns are complete. No role-indexed array is short.
- **Wayland**:
  - zombie fd taking; Touch opcodes and arguments versus wl_touch v6
  - Seat.GetTouch opcode 2; NullString; NewChild version inheritance
  - ShmImage size guard (division-based, int64 Pix check, OK on 386); idempotent Destroy
  - SetCursorImage scale/damage rules
  - staging opcodes for xdg-activation, xdg-toplevel-icon, ext-background-effect and org_kde_kwin_blur. These match my reading of the protocols; I couldn't fetch the XML here, because gitlab.freedesktop.org is blocked by the proxy.
- **text**:
  - OS/2 script metric offsets (12/16/20/24) are correct
  - inline box sanitising (NaN/Inf/negative); box rectangle maths.
  - A probe fuzz (`FuzzProbeRich`, 90 s, 255k execs, no failures) covered LayoutRich with inline boxes, Position, forced RTL, Caret/Index/SpanAt/InlineRect/LineCarets/LineEnd and line cover.

## Evidence

```
CGO_ENABLED=0 go build ./...                                   -> ok
go vet ./window/... ./platform/... ./a11y/... ./internal/... ./text/... ./gfx/... ./examples/... ./apps/...   -> clean
go test -race -count=1 (same pkgs)                             -> all ok (text 160.9s)
GOARCH=386 CGO_ENABLED=0 go test -short -count=1 ./window/... ./platform/... ./text/... ./a11y/... ./internal/...  -> all ok
GOOS=darwin GOARCH=arm64 go vet ./window/ ./a11y/ ./platform/...; GOOS=windows go vet ./window/ ./a11y/   -> clean
go test -run XXX -fuzz FuzzProbeRich -fuzztime 90s ./text/     -> PASS, 255756 execs
go test -count=1 -run Probe ./platform/wayland/                -> 2 FAIL (P1, P2 probes, as expected)
```

The probes are untracked files in the worktree (text/zz_probe_bh_test.go, platform/wayland/zz_probe_bh_test.go) and were not committed.
