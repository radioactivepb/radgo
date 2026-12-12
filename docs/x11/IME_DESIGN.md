# X11 input methods: design note

Status: EXPERIMENTAL design, not built. Issue #47, last open slice ("IME (XIM or none)").
Author: engineer-senior (Fable 5.2), 2026-12-12. Needs the lead's decision before any
code (section 11).

## 1. Goal

On the X11 backend, people who type Chinese, Japanese or Korean can compose text in
radui text fields with the candidate window at the caret, as on Wayland and macOS (and
Windows once `desk/win-ime` lands). Dead keys and the Compose key keep working with no
input method running. No exported API changes.

## 2. What exists today

The model is the same on every backend (`window/events.go`, `window/window.go`):
`EnableTextInput(TextInputSpec)` while a text field has the focus (caret rectangle,
`Surrounding` with `Cursor` and `Anchor` in bytes, `Multiline`, `Password`),
`DisableTextInput()` when it loses it, and `IMEEvent` back: delete `DeleteBefore` and
`DeleteAfter` bytes, insert `Commit`, show `Preedit` with a cursor. Keys the input
method does not take arrive as `KeyEvent` and `TextEvent`.

| Backend | Mechanism | Password field |
|---|---|---|
| Wayland (`ime_linux.go`) | text-input-v3. The compositor's input method takes the keys; one `done` is one `IMEEvent`; events are dropped while no spec is set. | Stays enabled, marked sensitive, hidden, purpose password. The compositor decides. |
| macOS (`ime_darwin.go`) | `NSTextInputClient`; `setMarkedText:` and `insertText:` are recorded and become one `IMEEvent`. | Input method kept out: presses skip the input context, Roman sources only, secure event input on (`secureinput.go`). A composition carried in is dropped with an empty `IMEEvent`. |
| Windows (`desk/win-ime`) | IMM32, inline composition. The context is detached unless a field called `EnableTextInput`, so an input method cannot swallow shortcuts. | Context stays detached, as `ES_PASSWORD` does. |
| X11 (`x11_linux.go`) | None: `textInput` is empty. Keys use the core keymap and `platform/wayland/xkb/compose`, so dead keys and Compose already work. | Nothing. |

When a field loses the focus mid-composition, `widget.Root` commits the preedit the
field shows (DECISIONS.md, 2026-12-12, `desk/fix-62`). A backend must not commit it a
second time.

## 3. Options

### (a) XIM in pure Go

The 1990s X Consortium protocol [1]. The client finds a server through the
`XIM_SERVERS` root property and the `@server=NAME` selection (`XMODIFIERS`), then
exchanges `_XIM_PROTOCOL` ClientMessages, with a property for messages over 20 bytes.

For:
- Every X11 framework has an XIM server: IBus (`ibus-x11`), Fcitx5 (xcb-imdkit), and
  the older ones that have nothing else (uim, SCIM, Hime, gcin, kinput2).
- It uses the X connection we already have. A non-Xlib client is possible: the Rust
  `xim` crate is one [6].

Against:
- Size. About 60 message types, typed attribute lists for the input method and each
  context, encoding negotiation, forwarded keys with sync replies, two transports. My
  estimate is 2,500 to 3,500 lines of Go, and a fake XIM server for tests nearly as
  large again: four or five review sittings.
- Commits are COMPOUND_TEXT. `ibus-x11` registers only that encoding [3], so we need an
  ISO 2022 decoder over the JIS X 0208, GB 2312 and KS C 5601 tables (radlib-go
  `text/textenc` has the tables, not the framing).
- Weak fit. Preedit inside the field needs the on-the-spot style (`XIMPreeditCallbacks`:
  the server sends `XIM_PREEDIT_DRAW`, the client draws). `ibus-x11` offers it beside
  over-the-spot (`XIMPreeditPosition`: the server draws the preedit in its own window at
  a spot we report) and root style [3]; old servers such as kinput2 are normally used
  over-the-spot, which gives no preedit in the field. XIM has no content type, so a
  server cannot be told "this is a password".
- The toolkits have left: Qt 5 dropped XIM with the move to XCB, GTK 4 removed it, and
  Fcitx's own wiki describes the protocol as a 1990s design with usability problems [5].

### (b) The IBus D-Bus protocol

The protocol the GTK, Qt, SDL and GLFW input modules speak. The client creates an input
context and offers each key with `ProcessKeyEvent(keyval, keycode, state)`, which
answers whether the input method took it. The daemon sends `UpdatePreeditText`,
`HidePreeditText`, `CommitText` and `ForwardKeyEvent` signals, and draws the candidate
window itself at the rectangle given with `SetCursorLocation` [2][4].

For:
- Small: thirteen methods and a few signals on one interface [4]; SDL's whole client is
  one C file [2]. My estimate is 500 to 700 lines in an internal package plus about 300
  lines of glue in `window`.
- It maps one to one onto text-input-v3 and `IMEEvent` (section 7).
- Fcitx5 speaks it too: its wiki lists the IBus D-Bus protocol among those Fcitx 5
  supports and names kitty on X11 (`GLFW_IM_MODULE=ibus`) as a user [5]. One client
  should reach both maintained frameworks. Slice 1 must prove this on a real Fcitx5.
- No new dependency. radlib-go has a pure-Go D-Bus client, `sys/dbus`, marked Stable,
  with `DialAddr` (private bus addresses), `Call`, `Subscribe` and `Export`. radui
  already requires radlib-go v0.5.1 and `a11y/atspi_linux.go` already imports it.
- The fake daemon for tests is a plain D-Bus object (section 8).

Against:
- Frameworks with only XIM (uim, SCIM, Hime, gcin, nimf, kinput2) are not reached.
- Keys become asynchronous: a key waits for the daemon's answer (section 5).
- A second connection to keep alive (restarts, hangs, sandboxes).
- New for `window`: it imports `sys/dbus` on Linux and holds a D-Bus connection.

Fcitx5 also has its own small D-Bus frontend on the session bus [7]. It is kept in
reserve (slice 5), built only if Fcitx5's IBus emulation fails check 101.

### (c) None

Keep today's behaviour and document the gap. Latin-script users are served by the
keymap and Compose. CJK users cannot type in radui apps on X11 sessions, where GTK, Qt,
SDL and Electron apps all can. Cost: zero.

## 4. Recommendation

Build (b), on the X11 backend only, with (c) as the fallback that is always there: with
no daemon reachable, behaviour is exactly today's. Do not build (a) now; leave a seam.

1. Fit: (b) gives preedit in the field, a candidate window at the caret and a testable
   password rule on both maintained frameworks. (a) gives that only for servers and
   styles with callbacks, and has no password rule.
2. Cost: about a quarter of the code of (a) and a far smaller test fake.
3. Risk: (b) is the path the daemons' own toolkit modules use every day; (a) is the
   path they keep for old clients.

The cost of the choice: XIM-only frameworks are left out, and it goes beyond the
issue's wording by adding D-Bus use to `window`. Hence Needs decision.

## 5. Design

New files, nothing exported: `internal/ibus` (discovery, connection, input context,
`IBusText` encoding; no X11 knowledge), `internal/ibus/ibustest` (fake daemon),
`window/x11ime_linux.go` (glue). The glue talks to one unexported interface, `x11IME`
(`focus`, `key`, `reset`, `close`), so an XIM or Fcitx client is later a second
implementation and not a rewrite.

Connecting:
- Nothing in `NewApp`. The first `EnableTextInput` with a non-password spec connects on
  its own goroutine with a 1 second limit and wakes the loop with `Conn.Wake`. Until
  then keys take today's path. Start-up never waits on D-Bus.
- Order, as in SDL [2]: `org.freedesktop.portal.IBus` on the session bus (works in
  Flatpak), then the private bus from `IBUS_ADDRESS`, else from the file
  `$XDG_CONFIG_HOME/ibus/bus/<machine-id>-<host>-<display number>`.
- `CreateInputContext`, then `SetCapabilities(PREEDIT_TEXT | FOCUS)`. Without
  `PREEDIT_TEXT` the daemon draws the preedit in its own panel [4].
- One context per app, moved between windows with `FocusIn` and `FocusOut`.
- `RADUI_X11_NOIME=1` turns it off (a testing switch, like `RADUI_X11_NOXI2`).

Keys:
- A key is offered only when the focused window has a non-password spec and the
  context is up. Otherwise today's path, unchanged. As on Windows: no text field, no
  input method, so shortcuts are never swallowed.
- While an answer is outstanding, later keys of that window wait in a FIFO, so keys
  and text keep their order. Pointer events are not held.
- "Handled": no `KeyEvent`, no `TextEvent`, and the release is swallowed too, as on
  Wayland where the input method grabs such keys.
- "Not handled", or a `ForwardKeyEvent` signal: the key runs through the existing
  `x11Backend.key` path, Compose included.
- Timeout 500 ms per key. Then that key and all queued keys take the local path and
  the connection is marked down, so a hung daemon costs one delay, not one per key. A
  closed connection does the same at once. Reconnect is tried on a later
  `EnableTextInput`, at most once every 5 seconds.

Composition:
- `UpdatePreeditText(text, cursor, visible)` becomes `IMEEvent{Preedit, CursorBegin,
  CursorEnd}`; IBus counts the cursor in characters, we convert to bytes. Not visible,
  or `HidePreeditText`, is an empty preedit. `CommitText` becomes `IMEEvent{Commit}`.
- Text attributes are ignored: the widget underlines the whole preedit, as on Wayland.
- Each `EnableTextInput` sends `SetCursorLocation` with the caret in root pixels.
- `DisableTextInput` sends `Reset`, then `FocusOut`, and every signal that arrives
  before the `FocusOut` reply is dropped, even if another field was enabled meanwhile.
  D-Bus keeps one sender's messages in order, so no stale commit reaches the next
  field, and `Root`'s own commit of the visible preedit is never doubled.

Failure cases: no daemon, daemon dies mid-key, hangs or restarts, malformed `IBusText`
(ignored), preedit cursor past the end (clamped), window closed or focus moved with a
key outstanding (the answer goes to the window that got the key, or is dropped).

## 6. Password fields

The macOS and Windows rule: with `TextInputSpec.Password` the input method is kept out.

- No key of a password field is sent to the daemon. Keys take the local path, so the
  layout, dead keys and Compose still work.
- A password spec sends `Reset` and `FocusOut`. A composition carried in is dropped and
  the app gets an empty `IMEEvent`, as on macOS. Signals are dropped while it is set.
- Surrounding text is never sent for a password field.

Sending purpose `password` and trusting the engine (what text-input-v3 forces on
Wayland) depends on each engine. Not sending the keys is the only rule we can test.
`secureInput` is not used: X11 has no counterpart to macOS secure event input.

## 7. How the semantics map

| Model | text-input-v3 | macOS | IBus on X11 |
|---|---|---|---|
| Enable, disable | `enable`, `disable` | spec kept; presses go to the context | `FocusIn`, `FocusOut`; keys offered only when enabled |
| Caret rectangle | `set_cursor_rectangle` (surface) | `firstRectForCharacterRange:` (screen) | `SetCursorLocation` (root pixels) |
| Preedit, cursor | `preedit_string` (bytes) | `setMarkedText:` (UTF-16) | `UpdatePreeditText` (characters) |
| Commit | `commit_string` | `insertText:` | `CommitText` |
| Delete, surrounding | `delete_surrounding_text`, `set_surrounding_text` | replacement range; none | slice 4; before it never sent |
| Password | hint and purpose | kept out | kept out |
| Keys not taken | plain key events | plain keys | "not handled" or `ForwardKeyEvent` |

A commit followed by a new preedit is one event on Wayland and two on X11; the field
ends up the same. `Multiline` is unused on X11, as on macOS.

## 8. Tests

No real input method server is needed in the suite.

- Unit: address file name and parsing, `IBusText` encode and decode against captured
  bytes, character to byte offsets, modifier mapping, the key FIFO driven by a fake
  `x11IME` (handled, not handled, timeout, connection lost, release after a handled
  press).
- `ibustest`: a fake daemon exported with `dbus.Client.Export` on a private
  `dbus-daemon`, started as `a11y/atspi_linux_test.go` and `window/desktop_e2e_test.go`
  already do (skipped without `dbus-daemon`; the worker image has it). It records
  calls and scripts preedit, commit, forward, late answer, no answer and going away.
  Both discovery paths are covered: the portal name, and `IBUS_ADDRESS` pointing at
  the same bus.
- E2E on Xvfb, `TestX11IMEE2E` (`RADUI_E2E=1`, also with `RADUI_X11_NOXI2=1`), keys
  played with XTEST. It follows the Wayland `TestIMEE2E`: preedit "かな", commit "仮名",
  caret rectangle at scale 1 and 2, password field (the fake sees no key and a
  `FocusOut`), disable. X11-only cases: a key not handled gives `KeyEvent` then
  `TextEvent`; Compose still works; shortcuts with no field focused never reach the
  fake; the fake dies mid-key.
- A real `ibus-daemon` under Xvfb needs only a session bus and a display, but it is
  not proposed as a gate: the result depends on installed engines, it is not in the
  worker image, and I did not try it. Real daemons are covered by check 101.

## 9. docs/desktop-testing.md

Add check 101 to section 9 and replace the "IME (check 13) does not work yet" line.

> 101. Input methods on X11 (check 13; numbered after the XDND check 100). On a real
> X11 login with IBus (GNOME on Xorg with Anthy, Mozc or Libpinyin), and again with
> Fcitx5 (for example Plasma X11): run check 13. Expected: the uncommitted text is
> underlined in the field, the candidate window sits at the caret (also at `Xft.dpi`
> 192), Enter commits `日本`. With the input method in Japanese mode and no text field
> focused, Primary+Q and menu shortcuts still work. In a password field type `abc`:
> three dots, no candidate window. Run check 12 (accents, dead keys, Compose) with the
> input method off and on. Run `ibus restart` (or restart Fcitx5) with the app open:
> typing keeps working, and composition returns after the next click into a field.
> Note the framework and version (`ibus version` or `fcitx5 --version`).

New gap line: "Frameworks that only offer XIM (uim, SCIM, Hime, gcin, nimf, kinput2)
are not supported on X11: dead keys and Compose work, composition does not."

## 10. Slices

One review sitting each. Slice 1 has no effect on apps; 3 and 4 are independent.

1. `internal/ibus` and `ibustest`: discovery, connect, context calls, signal decoding,
   unit tests. Ends with a throwaway command (not merged) that Josh or QA runs against
   real IBus and real Fcitx5 and that prints the preedit and commit for `nihon`. If
   Fcitx5 fails, stop and decide on slice 5 before slice 2.
2. `window/x11ime_linux.go`: lazy connect, focus, caret, key FIFO and timeout,
   `IMEEvent`s, the password rule (IME never ships without it), `RADUI_X11_NOIME`,
   `TestX11IMEE2E`, the `window` package doc, check 101, a DECISIONS.md line.
3. Hardening: daemon loss and reconnect, the stale signal rule, broken-daemon e2e
   tests in the style of `x11dnd_broken_e2e_test.go`.
4. Surrounding text: `SetSurroundingText` and the delete signal mapped to
   `DeleteBefore` and `DeleteAfter`.
5. Only if needed: the Fcitx5 native frontend behind `x11IME`.

For engineer-junior: the `IBusText` table tests (slice 1) and the docs (slice 2).

## 11. Decisions asked of the lead

1. Accept (b) over the issue's "XIM or none"? It adds a `sys/dbus` import to `window`
   on Linux (no new module) and a D-Bus connection once a text field is focused.
2. Accept XIM-only frameworks as a documented gap?
3. Password rule: keep the input method out (recommended), or send the password
   purpose as on Wayland?

Exported API: no change in any option. `TextInputSpec`, `IMEEvent`, `EnableTextInput`
and `DisableTextInput` are enough; only doc comments change.

## 12. Not verified

- That Fcitx5's IBus emulation is on by default and answers on the portal name or the
  address file. The source is Fcitx's wiki [5]; slice 1 checks it on a real machine.
- The name and arguments of IBus's delete surrounding text signal: the source I read
  [4] did not show it. Slice 4 reads the daemon's introspection data first.
- Line counts are estimates. No code was written for this note.

## Sources

1. The Input Method Protocol 1.0 (X Consortium):
   https://xorg.freedesktop.org/archive/X11R7.7/doc/libX11/XIM/xim.html
2. SDL's IBus client (names, address file, portal, key state):
   https://docs.rs/crate/sdl3-src/3.4.4/source/SDL/src/core/linux/SDL_ibus.c
3. `ibus-x11` (input styles, COMPOUND_TEXT commit, sync mode):
   https://git.stg.centos.org/source-git/ibus/blob/c8/f/client/x11/main.c
4. IBus daemon input context (interface, capabilities, content type):
   https://git.stg.centos.org/source-git/ibus/blob/c8/f/bus/inputcontext.c
5. Fcitx wiki, "How does an application talk to Fcitx":
   https://fcitx-im.org/wiki/How_does_an_application_talk_to_Fcitx
6. The `xim` crate, a non-Xlib XIM client and server: https://docs.rs/xim/latest/xim/
7. Fcitx5 D-Bus frontend overview: https://deepwiki.com/fcitx/fcitx5/4.3-dbus-frontend
