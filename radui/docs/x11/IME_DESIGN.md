# X11 input methods: design note

Status: EXPERIMENTAL. Direction decided by Josh (issue #47, comment 6490): IBus over
D-Bus through radlib-go `sys/dbus`, no XIM, password fields kept away from the input
method. Slice 1 (`internal/ibus` and its fake daemon) is on main (dd5aa89); slice 2
(`window/x11ime_linux.go`) is built on `desk/x11-ibus-2`; slices 3 to 5 are not.
Authors: engineer-senior (Fable 5.2), 2026-12-12, first version (comment 6462);
engineer-senior (Opus 5.5), 2026-12-12, revised for the review in comment 6519 (the
finding each change answers is named in brackets, for example [B1]); engineer-senior
(Opus 5.5), 2026-12-13, slice 2 and review 6532's S4 to S6 and N4 (marked [6532 S4]),
then review 6544's B1, S1 to S3, N1 to N3 and N5 (marked [6544 B1]); engineer-senior
(Fable 5.2), 2026-12-13, review 6585's B1, S1, S2, N1 and N3 (marked [6585 B1]).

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
`DeleteAfter` bytes, insert `Commit`, show `Preedit` with a cursor. An `IMEEvent` is the
whole state, as one `done` is on text-input-v3: an empty `Preedit` ends the
composition. Keys the input method does not take arrive as `KeyEvent` and `TextEvent`.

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
  context, encoding negotiation, forwarded keys with sync replies, two transports. The
  estimate was 2,500 to 3,500 lines of Go, and a fake XIM server for tests nearly as
  large again.
- Commits are COMPOUND_TEXT. `ibus-x11` registers only that encoding [3], so we would
  need an ISO 2022 decoder over the JIS X 0208, GB 2312 and KS C 5601 tables.
- Weak fit. Preedit inside the field needs the on-the-spot style; old servers such as
  kinput2 are normally used over-the-spot, which gives no preedit in the field. XIM has
  no content type, so a server cannot be told "this is a password".
- The toolkits have left: Qt 5 dropped XIM with the move to XCB, GTK 4 removed it, and
  Fcitx's own wiki describes the protocol as a 1990s design with usability problems [5].

### (b) The IBus D-Bus protocol (chosen)

The protocol the GTK, Qt, SDL and GLFW input modules speak. The client creates an input
context and offers each key with `ProcessKeyEvent(keyval, keycode, state)`, which
answers whether the input method took it. The daemon sends `UpdatePreeditText`,
`HidePreeditText`, `ShowPreeditText`, `CommitText` and `ForwardKeyEvent` signals, and
draws the candidate window itself at the rectangle given with `SetCursorLocation`
[2][4].

For:
- Small: thirteen methods and a few signals on one interface [4]. Slice 1, the whole
  client with discovery, limits and comments, is about 1,000 lines of Go, plus 300 for
  the fake daemon.
- It maps onto text-input-v3 and `IMEEvent` (section 7).
- Fcitx5 speaks it too. Its IBus frontend owns `org.freedesktop.portal.IBus` and
  `org.freedesktop.IBus` on the session bus and writes the IBus address files itself,
  with the session bus address in them, and has the same methods and signals [8]. One
  client reaches both maintained frameworks; check 101 confirms it on a real Fcitx5.
- No new dependency: radlib-go `sys/dbus` (Stable in radlib-go v1.0.0, which radui
  requires). The client uses its lower layer, `dbus.Conn`; the fake daemon uses
  `dbus.Client.Export`.

Against:
- Frameworks with only XIM (uim, SCIM, Hime, gcin, nimf, kinput2) are not reached.
- Keys become asynchronous: a key waits for the daemon's answer (section 5.4).
- A second connection to keep alive (restarts, hangs, sandboxes).
- New for `window`: it imports `internal/ibus` on Linux and holds a D-Bus connection.

Fcitx5 also has its own small D-Bus frontend on the session bus [7]. It is kept in
reserve (slice 5), built only if Fcitx5's IBus frontend fails check 101.

### (c) None

Keep today's behaviour and document the gap. Cost: zero, but CJK users cannot type in
radui apps on X11 sessions, where GTK, Qt, SDL and Electron apps all can.

## 4. Decision

Build (b), on the X11 backend only, with (c) as the fallback that is always there: with
no daemon reachable, behaviour is exactly today's. Do not build (a); the `x11IME` seam
(section 5.1) leaves room for it. Reasons: (b) gives preedit in the field, a candidate
window at the caret and a testable password rule on both maintained frameworks, for
about a quarter of the code of (a), on the path the daemons' own toolkit modules use
every day. Section 11 records the decision.

## 5. Design

### 5.1 Pieces

Nothing exported. `internal/ibus` (discovery, connection, input context, `IBusText`
decoding; no X11 knowledge), `internal/ibus/ibustest` (fake daemon), and in slice 2
`window/x11ime_linux.go` (glue). The glue talks to one unexported interface, `x11IME`
(`focus`, `key`, `reset`, `close`), so an XIM or Fcitx client is later a second
implementation and not a rewrite.

### 5.2 One reader, one ordered inbox [B1, S6]

D-Bus keeps one sender's messages in order on the wire, and IBus sends a key's
`CommitText` (and preedit signals) before the answer to that key's `ProcessKeyEvent`.
`sys/dbus.Client` does not keep that order for its caller: its reader hands a reply
straight to the waiting `Call`, while signals go to a separate handler goroutine. The
review reproduced a reply overtaking an earlier signal 1985 times in 2000. So
`internal/ibus` does not use `Client`, `Call` or `Subscribe`:

- It owns one `dbus.Conn`. One reader goroutine calls `Conn.Read` and puts replies,
  error replies and signals into one inbox, in the order read. The X11 loop takes them
  with `Client.Events` after `x11.Conn.Wake`, which the client calls (through
  `Options.Wake`) when the inbox goes from empty to non-empty.
- Every call is handed to one writer goroutine through a queue of 64 and returns a
  `Token` at once; its answer is a `Reply` event with that token. The app's goroutine
  never writes to the D-Bus socket, so a daemon that stops reading blocks only the
  writer.
- The writer notes each call's serial (`Conn.CallValues` returns it) after the send. A
  reply can be read in the moment between the send and the note, so the reader, on a
  reply it cannot match while a send is in progress, waits for that send to finish
  before giving up on it.
- Timeouts are the client's own, not contexts: every call, of any kind, must be
  answered within `CallTimeout` (500 ms) of being made. One timer watches the oldest
  unanswered call. When it runs out the client closes the connection itself, so no late
  answer or signal can arrive for a key that already went the local way [S5], and the
  inbox ends with a `Closed` event.
- Limits. Three end the connection with a `Closed` event: 64 calls waiting for the
  writer, 256 calls unanswered, 1024 events not yet taken. Two do not: a message over
  64 KiB is skipped by `Conn` and the connection stays (a reply that is too large
  answers its call with an error), and a preedit or commit text over 16 KiB is dropped
  and the connection stays [N4].
- Nothing else reads or writes the connection: no second reader, no `Subscribe`.

The ordering test of section 8 fails when replies are delivered apart from signals.
radlib-go is unchanged; an ordered delivery mode in `sys/dbus.Client` was the other
route, and would have needed a radlib release.

### 5.3 Connecting [S6, S7, N1, N4]

- Nothing in `NewApp`. The first `EnableTextInput` with a non-password spec calls
  `ibus.Start(1 s, ...)`, which runs `Connect` on its own goroutine and calls back there;
  the glue then wakes the loop with `Conn.Wake`. Until then keys take today's path.
  Start-up never waits on D-Bus.
- The 1 s limit holds for every step: `dbus.DialContext` takes the context (radlib-go
  v1.0.0; v0.5.1's `DialAddr` had a fixed 2 s), and the steps after it are ended by
  closing the connection when the context runs out (`context.AfterFunc`). A connection
  that completes just as the limit passes is closed, never handed over.
- Targets, in this order:
  1. `IBUS_ADDRESS`, else the address file. Its path follows libibus's
     `ibus_get_socket_path`: `IBUS_ADDRESS_FILE` if set; otherwise
     `$XDG_CONFIG_HOME/ibus/bus/<machine-id>-<host>-<display>` (`~/.config` when
     `XDG_CONFIG_HOME` is unset). With `WAYLAND_DISPLAY` set, host is `unix` and display
     is `WAYLAND_DISPLAY` (this happens with `RADUI_BACKEND=x11` under Xwayland, or when
     Wayland failed to connect). Otherwise both come from `DISPLAY`
     (`host:display.screen`, the screen cut off, host `unix` when empty). The machine
     id is the first of `/var/lib/dbus/machine-id` and `/etc/machine-id` that can be
     read. The file holds `#` comments and the lines `IBUS_ADDRESS=` and
     `IBUS_DAEMON_PID=`; only the address is used (a dead daemon's socket refuses the
     connection, and the next target is tried). Reads are capped at 16 KiB, addresses
     at 4 KiB.
  2. The portal: `org.freedesktop.portal.IBus` on the session bus. Outside a sandbox
     it is called only if `NameHasOwner` says the name has an owner.
  Address first, because GTK and Qt use the portal only inside a sandbox, because the
  portal adds a hop per key on IBus, and because calling the portal name on a machine
  with IBus installed but not running starts `ibus-portal` by D-Bus activation on every
  app's first text field (it exits again at once) [N1]. Inside Flatpak
  (`/.flatpak-info` exists) the portal is called without the owner check, since there
  activation is how it starts.
- Names [S7]. Private bus: destination and interface `org.freedesktop.IBus`, path
  `/org/freedesktop/IBus`, `CreateInputContext(s name) -> o`. Portal: destination
  `org.freedesktop.portal.IBus`, same path, interface `org.freedesktop.IBus.Portal`,
  same method. The context: interface `org.freedesktop.IBus.InputContext` at the
  returned path, called on the same destination.
- Then `SetCapabilities(PREEDIT_TEXT | FOCUS)` (1<<0 | 1<<3), waited for. Without
  `PREEDIT_TEXT` the daemon draws the preedit in its own panel [4]. The daemon also does
  that when the user has turned "embed preedit text" off (`PREEDIT_CONDITION` in IBus);
  that is the user's choice, not a bug, and check 102 says so [N3].
- Which bus. When the target is the portal, or the address equals the session bus
  address (Fcitx5 writes the session bus into the address file), the connection is on
  a `dbus-daemon`: signals are taken only from the unique name that answered
  `CreateInputContext` and only on the context's path [N4], and a `NameOwnerChanged`
  match on the destination name ends the connection when its owner leaves. Otherwise it
  is ibus-daemon's own bus [S8]: signals carry the fixed sender `org.freedesktop.IBus`
  and come straight to the context's connection, so the signal match has no `Sender`
  and the sender is not checked; only the path and interface are.
- One context per app, moved between windows with `FocusIn` and `FocusOut`.
- `RADUI_X11_NOIME=1` turns it off (a testing switch, like `RADUI_X11_NOXI2`).

### 5.4 Keys [S2, S3, S5, N5]

- A key is offered only when the focused window has a non-password spec and the
  context is up. Otherwise today's path, unchanged. As on Windows: no text field, no
  input method, so shortcuts are never swallowed.
- The drag's Escape rule in `x11Backend.key` runs first: an Escape that cancels a drag
  (and its repeats and release) is never offered.
- What is sent: `ProcessKeyEvent(keyval, keycode, state)` with keyval the keysym the
  backend's keymap gives for the key and modifiers (the one it uses today, before
  Compose), keycode the X keycode minus 8 (the evdev code IBus expects), state the X
  modifier bits of the event, plus `IBUS_RELEASE_MASK` (1<<30) for a release.
- Releases are offered like presses, and their own answer decides: engines switch mode
  on a Shift release, and SDL sends them too. A release whose press was handled is not
  swallowed blindly; if the daemon does not take it, it runs the local path as a
  release (which today's `keysDown` handling drops, since it saw no press).
- One key is outstanding at a time. Later keys of that window wait in a FIFO, unsent,
  so keys and text keep their order. Pointer events are not held.
- A key that could be offered is also held, unsent, until the app has handled the
  events pushed before it: when handling an answer pushed anything (the key's local
  path, an `IMEEvent`, a forwarded key), and when a key is read after something
  pushed before it (a click, a `FocusEvent`). It is offered when the app is back in
  `wait`, at its top, before it blocks. So every `EnableTextInput` and
  `DisableTextInput` the app made in answer to the key in front is in effect:
  rollover typing of Tab or Return into the next key (Tab down, p down, Tab up, p up,
  with a password field enabled on Tab) never sends the password key [6544 B1]. With
  no connection, waiting keys run the local path at once.
- "Handled" is counted, not read off the app's queue: `App` counts the events pushed
  and the events handled, a held key records the pushed count, and it is offered once
  the handled count has reached it. An event counts as handled when the app comes
  back to `Poll` after it was given it. So events that come after the key (an app
  that posts an event to itself from every turn of its loop, a terminal with
  streaming output) do not hold it [6585 B1], and a key read while the app draws in
  answer to an event (`Framebuffer` and `Present` read X events) waits until the app
  is done with that event, whether it draws in its handler or after its loop over the
  events, so a password field enabled after drawing is in effect [6585 S1]. A loop
  run inside a handler gets its keys too: polling again counts the events given
  before as handled.
- A key that could not be offered now (no field, a password field, the context
  elsewhere) is held only behind a key that is out or waiting. Otherwise it runs the
  local path at once, in the order it was typed among the other events; that can
  never send a password key [6585 B1].
- "Handled": no `KeyEvent`, no `TextEvent`. "Not handled": the key runs through the
  existing `x11Backend.key` path, Compose included.
- `ForwardKeyEvent(keyval, keycode, state)` is not "the key". It is how engines send a
  key they made up (BackSpace, Return, arrows), often with keycode 0 and often a press
  with no release. It goes through a keysym path, not `x11Backend.key(kc, state)` (which
  looks the keysym up from the keycode, and whose `keysDown` list would keep a forwarded
  press with no release and mark the next real press as a repeat): a `KeyEvent` from
  the keyval (Code is the forwarded keycode, which is already the evdev code that
  `KeyEvent.Code` holds on X11, the X keycode minus 8; a release when the mask says
  so), and for a press a `TextEvent` from the keysym's rune under the same shortcut
  rule as typed keys, with no `keysDown` change. A forwarded key is never offered to
  the daemon again. `Key` is the unshifted keysym of the forwarded keycode, as for
  typed keys, when that keycode types the forwarded keysym (a forwarded `!` with
  Shift is `Key1`); otherwise it comes from the keysym itself [6544 N5].
- Timeout: 500 ms from the moment the key is handed to the client (which sends it at
  once unless the socket is blocked, itself a hung daemon). Then that key and every
  queued key take the local path, and the client has already closed the connection, so
  no late answer or commit can follow. A connection that ends for any other reason does
  the same at once. Reconnect is tried on a later `EnableTextInput`, at most once every
  5 seconds.
- Keys still waiting unsent when the field is disabled or becomes a password field take
  the local path and are never sent (section 6 says why that matters).
- Accepted: a pointer click that moves the focus while a key is outstanding loses that
  key (handled, its signals dropped by section 5.6) or types it into the new field (not
  handled). It needs a click within the daemon's answer time [N5].
- Whether a key may be sent is decided when it is sent, not when it was queued, so the
  rule above needs no extra state: a key that waited while its field was disabled or
  became a password field is not eligible when its turn comes.
- A release the daemon takes whose press the app saw (the press was not handled, or
  came before the field was enabled) still runs the local path, so the app never keeps
  a key down.
- When the window loses the X keyboard focus, the signals read so far are pushed and
  a composition still shown is committed into the field (an `IMEEvent` with `Commit`
  the shown text and no preedit, before the `FocusEvent`), as GTK does with IBus; then
  the context gets `FocusOut` (no `Reset`), and the daemon's own commit at `FocusOut`
  is dropped by section 5.6, so nothing is doubled. Before, the field kept the
  preedit while the daemon had ended it, and the next composition replaced it
  unseen [6544 S1, lead decision]. The keys waiting run the local path at once, in
  order, before the releases of the keys still down, and the key that is out is
  forgotten at once (its answer and signals are dropped), so the next window's keys do
  not wait for it [6544 N2].
- The context's focus follows the X keyboard focus: `EnableTextInput` on a window
  without it records the field and sends nothing (no `FocusIn`, no caret, and the
  focused window keeps the context); the context goes to it at its `FocusIn` [6544 S2].
- Keys are reported for the window with the X focus, which for a popup is its
  top-level (a grabbing popup's keyboard grab has owner events). A field enabled in a
  popup therefore takes the keys of its top-level; its `IMEEvent`s go to the popup,
  and keys it does not take and forwarded keys go to the top-level, where the local
  path reports them [6544 S3]. A password field set on the top-level while its popup
  holds the context keeps the keys from the daemon all the same: the last spec set
  says where the user types [6585 S2]. When the context moves between a top-level's
  field and its popup's, the old field's composition is reset and it gets an empty
  `IMEEvent` [6585 N3].
- With no window manager the X focus is PointerRoot and a window gets no `FocusIn`,
  so the context never goes to it and its keys are typed raw: a session with no
  window manager gets no input method [6585 N1].

### 5.5 Composition [S4, N2]

- The glue keeps the composition state: the last preedit text, its cursor and whether
  it is visible. Every `IMEEvent` it pushes carries that state, because an `IMEEvent` is
  the whole state and IBus's `CommitText` says nothing about the preedit.
- `UpdatePreeditText(text, cursor, visible)` replaces the kept preedit. IBus counts the
  cursor in characters; the client converts to bytes, clamped to the text.
  `HidePreeditText` sets it not visible (an empty `Preedit` in the event, text kept);
  `ShowPreeditText` makes the kept text visible again. `CommitText` adds to the event's
  `Commit` and leaves the kept preedit alone.
- Batching: the signals up to a key's answer, or the signals of one drain of the inbox
  when no key is outstanding, become one `IMEEvent`, which is what one `done` is on
  Wayland. A commit followed by a new preedit in one batch is one event, as on Wayland.
  A batch that changes nothing the app sees pushes no event. A hidden or empty preedit
  goes out with `CursorBegin` and `CursorEnd` -1, and at each `FocusIn` the glue starts
  from that state, so the empty preedit daemons send at focus in pushes nothing
  [6544 N1].
- `ClientCommitPreedit` (a context property) is left unset: with it set, both IBus and
  Fcitx5 send `UpdatePreeditTextWithMode(vubu)` instead of `UpdatePreeditText`, which
  this client does not decode.
- Text attributes are ignored: the widget underlines the whole preedit, as on Wayland.
- Each `EnableTextInput` sends `SetCursorLocation` with the caret in root pixels, and
  so does every `topMoved` of the focused window, since a moved window leaves the old
  root position stale [N2]. As built, the glue sends it after each batch of X events
  (once the window's root position has been read again) and only when the rectangle
  changed, and the client keeps only the newest unsent one, so a burst of moves or
  `EnableTextInput` calls cannot fill the writer's queue [6532 S4].

### 5.6 The stale signal rule (slice 2) [S1, B1]

`DisableTextInput` sends `Reset`, then `FocusOut`, and every signal read before the
`FocusOut` reply is dropped, even if another field was enabled meanwhile. On `FocusOut`
and `Reset` the daemon commits the preedit itself for engines in commit mode
(ibus `bus_input_context_focus_out`, `_ic_reset`), and `widget.Root` also commits the
shown preedit; a Tab or click from one field to the next is `DisableTextInput` then
`EnableTextInput` at once, so without this rule the text would be doubled in ordinary
use. The rule holds because of section 5.2: the reply and the signals before it come
out of the one inbox in the order the daemon sent them. This is part of slice 2, not
slice 3.

### 5.7 Failure cases

No daemon (today's path); daemon dies (the connection ends; on the session bus the
owner change ends it too); daemon hangs (the call timeout); daemon restarts (reconnect
on a later `EnableTextInput`, at most every 5 s); daemon floods (the inbox limit);
malformed signals (wrong signature, not an `IBusText`, invalid UTF-8, over 16 KiB:
dropped); preedit cursor past the end (clamped); window closed or focus moved with a
key outstanding (the answer goes to the window that got the key, or is dropped).

- When the connection ends for any reason (timeout, the daemon gone, an overflow), the
  glue drops the kept preedit and, if the field showed one, pushes an empty `IMEEvent`,
  as the password rule does, so no composition stays drawn with nobody to end it
  [6532 S6]. This is the one place the 500 ms limit costs the user something visible: a
  first key into a cold engine (Mozc starting its server, a pinyin engine loading its
  tables) can take longer, and that letter is then typed raw. The number is a variable
  in the glue (`x11IMEKeyTimeout`), to be set from check 101's cold runs.
- An error answer named `ServiceUnknown`, `NameHasNoOwner` or `UnknownObject` ends the
  connection with `ErrGone` on any bus, so a client on a `dbus-daemon` it did not
  recognise as the session bus (no `NameOwnerChanged` match) still learns that the
  daemon left at its next call [6532 S5].
- A daemon that connects but whose engine hangs costs the whole limit on one key every
  5 s: the connection ends at the first key's timeout, the next `EnableTextInput` after
  5 s connects again, and the next key waits out the limit again before it is typed
  raw. A retry time that grows after each timeout would be better; it is left for later
  [6544 N3].
- A process stopped and resumed (SIGSTOP, a debugger) can find its timer run before the
  reader has taken an answer already in the socket; the connection is then closed for
  nothing, and the next `EnableTextInput` (at most every 5 s) connects again [6532 N4].

## 6. Password fields

The macOS and Windows rule: with `TextInputSpec.Password` the input method is kept out.

- No key of a password field is sent to the daemon. Keys take the local path, so the
  layout, dead keys and Compose still work.
- Why not sending is the rule, and not just a hint: both daemons give the context the
  focus again on any `ProcessKeyEvent` (ibus `_ic_process_key_event`; Fcitx5 "Force
  focus if there's keyevent"), so one key sent after `FocusOut` would bring the engine
  back into the password field [S5].
- Keys queued unsent when a password spec arrives take the local path and are never
  sent (section 5.4), and a key is not offered until the app has handled the key in
  front of it, so a password spec made in answer to that key is in effect [6544 B1],
  also when the app draws before it sets the spec [6585 S1]. A password spec on the
  top-level also keeps its keys from a popup's field that holds the context
  [6585 S2].
- A password spec sends `Reset` and `FocusOut`. A composition carried in is dropped and
  the app gets an empty `IMEEvent`, as on macOS. Signals are dropped while it is set.
- Surrounding text is never sent for a password field.

Sending purpose `password` and trusting the engine (what text-input-v3 forces on
Wayland) depends on each engine. Not sending the keys is the only rule we can test.
`secureInput` is not used: X11 has no counterpart to macOS secure event input.

## 7. How the semantics map

| Model | text-input-v3 | macOS | IBus on X11 |
|---|---|---|---|
| Enable, disable | `enable`, `disable` | spec kept; presses go to the context | `FocusIn`; `Reset` and `FocusOut` with the stale signal rule; keys offered only when enabled |
| Caret rectangle | `set_cursor_rectangle` (surface) | `firstRectForCharacterRange:` (screen) | `SetCursorLocation` (root pixels), again on `topMoved` |
| Preedit, cursor | `preedit_string` (bytes) | `setMarkedText:` (UTF-16) | `UpdatePreeditText` (characters), `Hide`/`ShowPreeditText`; kept by the glue |
| Commit | `commit_string` | `insertText:` | `CommitText`; the kept preedit goes in the same event |
| Batch | one `done` | one key's calls | one key's signals up to its answer, or one inbox drain |
| Delete, surrounding | `delete_surrounding_text`, `set_surrounding_text` | replacement range; none | slice 4: `DeleteSurroundingText`, `RequireSurroundingText`, `SetSurroundingText`; before it never sent |
| Password | hint and purpose | kept out | kept out |
| Keys not taken | plain key events | plain keys | "not handled" (key path) or `ForwardKeyEvent` (keysym path) |

`Multiline` is unused on X11, as on macOS.

## 8. Tests

No real input method server is needed in the suite.

- Unit (slice 1, built): the address file name for every `DISPLAY` and
  `WAYLAND_DISPLAY` form, `IBUS_ADDRESS_FILE`, the machine id order, no home, a
  `DISPLAY` that is a socket path; address file parsing; the target order;
  `IBusText` decoding (good, wrong type name, wrong field type, short, invalid UTF-8,
  over the cap); character to byte offsets; object path checks.
- Fake daemon (`ibustest`, slice 1, built): exported with `dbus.Client.Export` on a
  private `dbus-daemon` in a `t.TempDir` (skipped without `dbus-daemon`; the worker
  image has it), as `a11y/atspi_linux_test.go` starts it. It owns
  `org.freedesktop.IBus` and, if asked, `org.freedesktop.portal.IBus`, records calls and
  scripts preedit, commit, hide, show, forward, malformed signals, late answers, no
  answer and going away. Tests in `internal/ibus/client_test.go`:
  - `TestReplyAfterEarlierSignal` [B1]: the fake commits in `ProcessKeyEvent` before it
    answers; over 400 keys, one at a time and 40 pipelined, every commit must come out
    before its key's reply. It fails when replies are pushed apart from signals.
  - `TestReplyBeforeSerialNoted`: a reply read before the writer noted its serial is
    still matched (fails without the wait of section 5.2).
  - Calls and their arguments, signals and their decoding, signals from another sender
    ignored [N4], portal target, unowned portal not called, discovery through
    `IBUS_ADDRESS` and an address file, a stale address, the 1 s connect limit against
    a daemon that never answers (`Start` returns at once), key timeout and any-call
    timeout [S5, S6], calls never block with a stuck daemon and too many calls end the
    connection [S6], inbox overflow, the daemon leaving the bus, a too-large message,
    `Close`.
- What the fake cannot show [S8]. ibus-daemon's private bus is not a `dbus-daemon`:
  signals carry the fixed sender `org.freedesktop.IBus` and not a unique name, they are
  sent straight to the context's connection, and `GetNameOwner("org.freedesktop.IBus")`
  answers a fixed name. A fake on `dbus-daemon` behaves like Fcitx5 (session bus,
  unique names), so the discovery tests cover Fcitx5's form only. The client therefore
  checks senders only on a `dbus-daemon` (section 5.3), and check 101 logs the sender of
  every reply and signal from a real IBus and a real Fcitx5, with the message bodies in
  hex. One captured `UpdatePreeditText` and `CommitText` from each log becomes a decode
  test once the logs are on the issue.
- Slice 2, E2E on Xvfb, `TestX11IMEE2E` (`RADUI_E2E=1`, also with `RADUI_X11_NOXI2=1`),
  keys played with XTEST. It follows the Wayland `TestIMEE2E`: preedit "かな", commit
  "仮名", caret rectangle at scale 1 and 2, password field (the fake sees no key and a
  `FocusOut`), disable, the stale signal rule (Tab from a composing field: the text is
  committed once). X11-only cases: a key not handled gives `KeyEvent` then `TextEvent`;
  a forwarded BackSpace with keycode 0 and no release; Compose still works; shortcuts
  with no field focused never reach the fake; the fake dies mid-key.
  As built in slice 2, `TestX11IMEE2E` has five cases: `compose` (preedit with its
  cursor in bytes, commit, a key not handled, a forwarded BackSpace, the caret at scale 1
  and 2 and after a move, no call for an unchanged spec), `password` (the fake sees
  `Reset` and `FocusOut` and no key, the composition carried in is cleared, no key with
  text input off, keys queued behind a slow key when the field becomes a password field
  are never sent), `stale` (Tab from a composing field with an engine that commits on
  `Reset` and `FocusOut`), `timeout` (keys behind a key with no answer go local in
  order, then a reconnect) and `daemon-dies` (mid-preedit: the preedit is cleared and
  keys go local). Compose is not exercised separately: its path is today's, unchanged,
  and every key the daemon does not take runs it.
- A real `ibus-daemon` under Xvfb needs only a session bus and a display, but it is not
  a gate: the result depends on installed engines and it is not in the worker image.
  Real daemons are covered by checks 101 and 102.

## 9. docs/desktop-testing.md

- Check 101 (slice 1, written on this branch): the probe. `TestProbe` in
  `internal/ibus/probe_test.go`, skipped unless `RADUI_IBUS_PROBE=1`, talks to the real
  IBus or Fcitx5 of the session, types `nihon`, space and Return (Fcitx5: Ctrl+Space
  first), and logs every message with its sender and body plus a summary. It answers
  what the fake cannot: that Fcitx5's IBus frontend answers on the address file or the
  portal on a real install, the sender of replies and signals on ibus-daemon's bus, and
  how long real engines take against the 500 ms limit.
- Check 102 (slice 2): the app check. On a real X11 login with IBus (GNOME on Xorg with
  Anthy, Mozc or Libpinyin), and again with Fcitx5 (for example Plasma X11): run check
  13. Expected: the uncommitted text is underlined in the field, the candidate window
  sits at the caret (also at `Xft.dpi` 192, and after moving the window), Enter commits
  `日本`. Tab from a composing field to the next: the text is committed once. With the
  input method in Japanese mode and no text field focused, Primary+Q and menu shortcuts
  still work. In a password field type `abc`: three dots, no candidate window. Run check
  12 (accents, dead keys, Compose) with the input method off and on. Run `ibus restart`
  (or restart Fcitx5) with the app open: typing keeps working, and composition returns
  after the next click into a field. If the preedit shows in the input method's own
  panel instead of the field, check that "embed preedit text" is on in the input
  method's settings; with it off that is expected. Note the framework and version
  (`ibus version` or `fcitx5 --version`).
- With slice 2, the gap line "IME (check 13) does not work yet" becomes: "Frameworks
  that only offer XIM (uim, SCIM, Hime, gcin, nimf, kinput2) are not supported on X11:
  dead keys and Compose work, composition does not."

## 10. Slices

One review sitting each. Slice 1 has no effect on apps; 3 and 4 are independent.

1. Built. `internal/ibus` and `ibustest`: discovery, connect within the limit, the
   context calls slice 2 needs (`ProcessKeyEvent`, `FocusIn`, `FocusOut`, `Reset`,
   `SetCursorLocation`, `SetCapabilities`), the signals (`CommitText`,
   `UpdatePreeditText`, `HidePreeditText`, `ShowPreeditText`, `ForwardKeyEvent`), the
   ordered inbox, the writer, the limits and timeouts, unit and fake-daemon tests. Ends
   with check 101 on a real IBus and a real Fcitx5. If Fcitx5 fails, stop and decide on
   slice 5 before slice 2.
2. Built on `desk/x11-ibus-2`. `window/x11ime_linux.go`: lazy connect, focus, caret
   (also on `topMoved`), key FIFO and timeout, the forwarded key path, kept preedit and
   batching, the stale signal rule [S1], the password rule (IME never ships without it),
   `RADUI_X11_NOIME`, `TestX11IMEE2E`, the `window` package doc, check 102, the gap
   line, a DECISIONS.md line; with review 6532's S4, S5, S6 and nits in `internal/ibus`.
   The reconnect at most every 5 s is in it too (a few lines, needed once the timeout
   closes the connection). The password rule is not a separate commit [N6]: it is
   `imeUsable` and its callers (`imeUpdate`, `imeOffer`), about twenty lines, and the
   `password` case of `TestX11IMEE2E`, which can be read alone.
3. Hardening: broken-daemon e2e tests in the style of `x11dnd_broken_e2e_test.go`
   (hangs in each call, a daemon that restarts, floods).
4. Surrounding text: set `CapSurroundingText` (1<<5); answer `RequireSurroundingText`
   (no arguments) by sending `SetSurroundingText(v text, u cursor, u anchor)` (an
   `IBusText`, positions in characters), and map `DeleteSurroundingText(i
   offset_from_cursor, u nchars)` (characters) to `DeleteBefore` and `DeleteAfter` in
   bytes [S9].
5. Only if needed: the Fcitx5 native frontend behind `x11IME`.

For engineer-junior: the docs of slice 2 and the captured-bytes decode tests once check
101's logs are on the issue.

## 11. Decision record

Josh decided on 2026-12-12 (relayed in issue #47, comment 6490), on the first version of
this note (comment 6462):

1. (b) over the issue's "XIM or none": IBus over D-Bus through radlib-go `sys/dbus`. It
   adds an `internal/ibus` import to `window` on Linux (no new module) and a D-Bus
   connection once a text field is focused.
2. XIM-only frameworks are a documented gap.
3. Password fields keep the input method out (section 6); the password purpose is not
   sent.

The review of the note (comment 6519) did not question the direction. Its fixes are in
this version: replies and signals through one ordered inbox on `dbus.Conn` with no
radlib-go change [B1], and [S1] to [S9], [N1] to [N6] where marked.

Exported API: no change. `TextInputSpec`, `IMEEvent`, `EnableTextInput` and
`DisableTextInput` are enough; only doc comments change (slice 2).

## 12. Not verified

- That Fcitx5's IBus frontend is on by default on real installs. The source shows what
  it does when on [8]; check 101 shows whether it is.
- The sender of method replies on ibus-daemon's private bus (signals there carry
  `org.freedesktop.IBus`). The client does not depend on it: it matches replies by
  serial and checks no sender on that bus. Check 101 logs it.
- How long real engines take to answer a key, against the 500 ms limit. Check 101 logs
  the slowest answer.
- Settled since the first version [S9]: the delete signal is
  `DeleteSurroundingText(i offset_from_cursor, u nchars)`, in characters. It is emitted
  in `bus/inputcontext.c` but missing from the daemon's introspection XML, so reading
  the introspection data would not have found it. `RequireSurroundingText` (no
  arguments) asks the client to send the text, after `IBUS_CAP_SURROUNDING_TEXT` (1<<5)
  is set. Fcitx5 has both signals [8].

## Sources

1. The Input Method Protocol 1.0 (X Consortium):
   https://xorg.freedesktop.org/archive/X11R7.7/doc/libX11/XIM/xim.html
2. SDL's IBus client (names, address file, portal, key state):
   https://github.com/libsdl-org/SDL/blob/main/src/core/linux/SDL_ibus.c
3. `ibus-x11` (input styles, COMPOUND_TEXT commit, sync mode):
   https://github.com/ibus/ibus/blob/main/client/x11/main.c
4. IBus: `bus/inputcontext.c` (interface, capabilities, focus, reset, the surrounding
   text signals), `bus/dbusimpl.c` and `bus/server.c` (the private bus),
   `portal/portal.c` (the portal forwards each call and waits for the daemon's answer),
   `src/ibusshare.c` (`ibus_get_socket_path`, `ibus_get_address`), `src/ibustypes.h`
   (capability and modifier bits): https://github.com/ibus/ibus
5. Fcitx wiki, "How does an application talk to Fcitx":
   https://fcitx-im.org/wiki/How_does_an_application_talk_to_Fcitx
6. The `xim` crate, a non-Xlib XIM client and server: https://docs.rs/xim/latest/xim/
7. Fcitx5 D-Bus frontend overview: https://deepwiki.com/fcitx/fcitx5/4.3-dbus-frontend
8. Fcitx5's IBus frontend (`becomeIBus`, the names it owns, the address files, the
   methods and signals): https://github.com/fcitx/fcitx5/blob/master/src/frontend/ibusfrontend/ibusfrontend.cpp
