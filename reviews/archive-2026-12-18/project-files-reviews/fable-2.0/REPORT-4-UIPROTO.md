# 2.0 confirming hunt, pass 4: UIPROTO (radui-go v2 a5f43427)

Reviewer and security auditor: Claude Fable 5.2 (claude-fable-5-2). Read-only; worktree removed. 2026-12-17.

**Verdict: Changes required** (1 medium, 3 low). Overall risk: Low. The wire parsers in scope are well bounded; nothing found that a hostile X server, X client, compositor or AT client can use to crash or exhaust the process.

Details, repro tests and failing output: `findings/FABLE-4-UIPROTO.json`. Tests: `repro-tests/radui-go/internal/x11/zz_p4_uiproto_test.go`, `repro-tests/radui-go/platform/wayland/xkb/zz_p4_uiproto_test.go`.

## Findings

### UIPROTO-1 (medium, bug): Wayland: a window title, app id or mime type over 4 KiB is sent whole and the compositor disconnects the app
- Where: `window/wayland_linux.go:349,352,631`; `platform/wayland/xdg.go` `Toplevel.SetTitle`/`SetAppID`; `platform/wayland/conn.go` `send` (limit 0xffff only); `DataSource.Offer` callers.
- Wrong: libwayland-server takes requests of at most 4096 bytes (fixed buffer to 1.22, default maximum from 1.23); a longer one makes the compositor destroy the client. The title is not cut. `window/ime_linux.go:83` already cuts surrounding text to 4000 for this reason; GTK cuts titles to 4083 bytes.
- Trigger: `w.SetTitle(s)` with `len(s)` from 4084 to 65527, such as a title taken from a document.
- Impact: connection closed by the compositor; the app's windows are gone.
- Evidence: **trace only** (no compositor on the review machine). Severity is medium because a legal API call with content-derived data ends the app; the likelihood is low.
- Fix: cut the title and app id to 4083 bytes on a UTF-8 boundary in the Wayland backend; consider refusing requests over 4096 bytes in `Conn.send`.

### UIPROTO-2 (low, bug): X11 selection time stamps compared without the 32-bit wrap
- Where: `internal/x11/selection.go` `Handle` (SelectionClear: `t >= own.time`) and `serve` (`r.Time < o.time`).
- Trigger: the app holds CLIPBOARD, PRIMARY or a drag selection when the server time wraps (every 49.7 days of uptime).
- Impact: every paste from it is refused, and the loss of the selection is ignored (the app's `Get` returns its own stale text), until the app copies again.
- Evidence: `go test -count=1 -run TestP4UIProtoSelectionTimeWrap ./internal/x11` fails (2 errors).
- Fix: `int32(a-b)` comparisons.

### UIPROTO-3 (low, bug): xkb.Parse: `interpret.field = value;` swallows the next interpret block
- Where: `platform/wayland/xkb/xkb.go` `Parse`, `xkb_compatibility` branch.
- Impact: the first interpret block after the defaults loses its `virtualModifier`; wrong level (wrong characters) when that modifier is not mapped as in `defaultVMods`. libxkbcommon-serialized keymaps of xkeyboard-config are not hit (their first block is `ISO_Level2_Latch`, with no virtual modifier).
- Evidence: `go test -count=1 -run TestP4UIProtoInterpretDefault ./platform/wayland/xkb` fails.
- Fix: skip the statement when `.` follows `interpret`.

### UIPROTO-4 (low, bug): `wayland.ContentHintSensitive` (0x40) and `ContentHintHidden` (0x80) are swapped
- Where: `platform/wayland/textinput.go:13-14`. Protocol: hidden_text 0x40, sensitive_data 0x80.
- Impact: none inside radui (the one caller sets both); wrong request for outside users of the exported constants.
- Evidence: trace, values from memory of the protocol XML (the host was not reachable): check the XML before fixing.

## Suspected, not confirmed
- `platform/wayland/conn.go` `send`: a partial `WriteMsgUnix` (socket buffer full because the compositor stopped reading) returns "short write" after part of a message is on the wire, and `Conn.err` is not set, so later requests follow a torn message. libwayland clients die in the same situation; not reproduced.
- `platform/wayland/xkb/compose` `loadFile`: include depth is capped at 8 but not the fan-out, so a user's own XCompose that includes itself several times per file loads exponentially. The file is the user's own; not counted.
- `platform/wayland/data.go`: `DataOffer.Mimes` / `PrimaryOffer.Mimes` grow without a cap for as many mime types as another client offers (each costs that client a request too).
- `a11y/atspi_linux.go` `GetRangeExtents`: per-character `charBox` walks `TextLine.X`; a line whose X is mostly NaN makes a long range quadratic. Needs a widget that produces such lines; not seen.
- `internal/x11/proto.go` `GetKeyboardMapping`: `hi - lo + 1` wraps to 0 for a setup with keycodes 0..255 (hostile server only; the server answers BadValue).

## Pass-3 fixes
Pass 3's UI findings (#179 to #204) are in widget, window and apps, outside this scope; their regression tests were not re-run here. Existing tests of the scoped packages pass at a5f43427 (amd64; x11 and xkb also on 386), `go vet` clean (linux, and `GOOS=windows` for a11y).

## Coverage

| Package | Depth |
|---|---|
| `internal/x11` wire.go, conn.go, proto.go, proto_popup.go, events.go, selection.go, xdnd.go, xinput.go, randr.go, auth.go, display.go, fd_unix.go | read fully, line by line |
| `internal/x11/x11test`, randr_testing.go | not read (test support) |
| `internal/peercred` | read fully |
| `internal/ibus` address.go, text.go | read fully; client.go: types and `signal` read, the rest (read by pass 3) not re-read |
| `platform/wayland` wire.go, conn.go, core.go, data.go, input.go, xdg.go, ext.go, output.go, popup.go, textinput.go, shmimage_linux.go | read fully; every request and event opcode and enum checked against the protocols from memory |
| `platform/wayland/staging` | first 150 lines read (activation, icon, background effect start); rest not read |
| `platform/wayland/xkb` xkb.go, keysym_case.go | read fully; keysyms.go (generated table) and gen_keysyms.go not read |
| `platform/wayland/xkb/compose` | read fully |
| `a11y` uia.go, uiacom.go, uiavariant.go, uiavtbl_windows.go, uiamem_*.go, focus.go, nsaxactions.go, env.go, open_other.go | read fully. UIA has no caller outside a11y (not wired, issue #51); ABI word counts checked for 386, amd64 and arm64 by reading |
| `a11y` atspi_linux.go | Text and EditableText handlers, offsets and line geometry (lines 720-750, 1341-1672) re-read; the rest relied on pass 3; a11y.go only outlined |
| `internal/wltest`, `ibustest`, `testutil`, `testfont`, `docgen` | not read (test support, no wire code used by apps) |
| `window` | only the Wayland title, app id, clipboard and text-input call sites |

Not done: no fuzzing (targets were run in passes 2 and 3), no `-race`, no run against a real X server or compositor (Xvfb is installed but the e2e tests were not run; no Wayland compositor), nothing run on Windows or macOS.

## Handoff
- **Status:** Done.
- **Role and task:** engineer-reviewer and security auditor, Claude Fable 5.2; pass 4 confirming hunt, area UIPROTO.
- **Result:** 4 confirmed findings (1 medium by trace, 3 low; 2 with failing tests). So this pass does not meet the bar "no confirmed high or medium" unless the lead grades UIPROTO-1 low.
- **Evidence:** the two `go test` commands above, run at a5f43427 in a worktree (linux/amd64 container).
- **Not done or not verified:** UIPROTO-1 not run against a compositor; UIPROTO-4 not checked against the XML.
- **Next:** engineer-senior fixes UIPROTO-1 to 4 (each a few lines) with the repro tests as regression tests; a wltest test for the title length.
