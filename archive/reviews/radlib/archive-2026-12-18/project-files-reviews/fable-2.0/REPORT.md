# 2.0 whole-codebase bug hunt (Fable 5.2 reviewer), report

Date: 2026-12-17. Role: engineer-reviewer (rad-engineering-team skill loaded), model Claude Fable 5.2 (claude-fable-5-2). Read-only: nothing pushed, committed, or filed.
Targets: radlib-go `v2` 2b543638, radui-go `v2` b093a4ae, in detached worktrees (removed at the end). go1.26.12, linux/amd64.

## Verdict

**Changes required** before 2.0: 4 confirmed bugs (1 high, 2 medium, 1 low), each with a repro test that fails on the target commits. Three are in radui's text widgets, one in radlib `text/highlight`. None needs Josh's machines. The session was restarted once mid-hunt; the hunt stopped at that point for the write-up, so the coverage list at the end matters: large areas were not read.

| ID | Repo | Sev | Labels | Title |
|---|---|---|---|---|
| F-1 | radlib-go | medium | bug | text/highlight: Highlighter keeps stale tokens below an edit that was repainted only part-way, once an earlier line is edited |
| F-2 | radui-go | high | bug | widget: a password field panics in Paint when an input method shows a preedit with the caret at the end of the text |
| F-3 | radui-go | medium | bug | widget: TextField/TextArea panic when the text changes during a held double-click (stale word-drag offsets) |
| F-4 | radui-go | low | bug | widget: SpinBox with LocaleFormat cannot read back its own text in a locale that groups digits in twos (tok) |

Full bodies with the repro code are in `findings/FABLE.json`. Repro tests: `repro-tests/radlib-go/text/highlight/zz_fable_test.go`, `repro-tests/radui-go/widget/zz_fable_test.go`. All four were re-run on the unmodified target commits after my temporary local fixes were reverted (`git status` clean apart from the test files).

## Findings

### F-1 (radlib-go, medium, bug) text/highlight: stale tokens after a part-way repaint and an earlier edit
- **Where:** `text/highlight/highlight.go:238-256` (`advanceTo`), `:157-169` (`changed`).
- **What is wrong:** `hlLine.ok` should mean "computed from the previous line's current end state". When a re-tokenized line's end state changes and tokenizing stops there, the next lines stay `ok` although they were computed from the old state. A later edit on an earlier line that keeps the state then takes the shortcut at lines 250-255 and skips over every `ok` line, the stale ones included.
- **Trigger:** type `/*` (or open a string, heredoc, fence) and repaint only the visible lines; type on a line above; scroll down.
- **Impact:** wrong colours below the old view that never heal until those lines are edited. Affects radui `widget/syntax` too. A random model test (harness/hl) fails for all 9 grammars tried, 6-17 of 60 seeds each.
- **Evidence:** `go test -count=1 -run TestFableStaleAfterLazyEdit ./text/highlight` fails: lines 4-8 have `[source.fable]`, want `[source.fable comment.block.fable]`.
- **Suggested fix:** mark line i+1 not `ok` when line i's new end differs from its previous end. The naive one-line form passes the model test (1,500 runs) but re-tokenizes the whole file per edit and fails `TestHighlighterEditDoesNotCopyLines`, because `changed` throws away the edited line's old end. Keep that old end in `changed` (clear only `ok`), or store each line's start state and check it while skipping.

### F-2 (radui-go, high, bug) widget: password field + IME preedit panics in Paint
- **Where:** `widget/editor.go:861-863`, `toDisplay` at `widget/editor.go:100-113`.
- **What is wrong:** `b = ed.toDisplay(ed.caret + 1)` slices `ed.text[caret:caret+1]`; with the caret at the end of the text (always so in an empty field) it is out of range.
- **Trigger:** `NewPasswordField`, any `window.IMEEvent` with a non-empty Preedit, paint. Wayland keeps text-input enabled for password fields (`window/ime_linux.go:58-72`), so an input method that still sends a preedit reaches it; `TextField.SetPreedit` does too. X11/IBus, macOS and Windows keep the IME out.
- **Impact:** process crash while typing a password.
- **Evidence:** `go test -count=1 -run TestFablePasswordPreeditPaint ./widget`: `slice bounds out of range [:4] with length 3`.
- **Suggested fix:** `b = a + utf8.RuneCountInString(ed.preedit)*len("•")`.

### F-3 (radui-go, medium, bug) widget: stale word-drag offsets after the text changes
- **Where:** `widget/editor.go:769-800` (`dragWord`, `dragUnit`), `:81-84` (`selectedText`), PointerUp at `:813`. TextField, PasswordField, TextArea, SearchField, SpinBox field. Not CodeEditor.
- **What is wrong:** the offsets of the double/triple-clicked word or line are kept while the button is down and never reset when the text changes; the next PointerMove sets anchor/caret from them.
- **Trigger:** double-click and hold, Ctrl+A, Backspace, move the mouse. Or `SetText` by the program during such a drag. First seen on a SpinBox (anchor 270 in a 16-byte text).
- **Impact:** process crash; `Selection()` outside the text before that.
- **Evidence:** `go test -count=1 -run TestFableDragWordAfterEdit ./widget`: `selection 0,21 is past the end of the 0-byte text`, then `slice bounds out of range [:21] with length 0`.
- **Suggested fix:** `ed.dragUnit = 0` whenever the text changes (in `textChanged`), or clamp `dragWord`.

### F-4 (radui-go, low, bug) widget: SpinBox LocaleFormat fails for locale tok
- **Where:** `widget/spinfmt.go:118-150`; fallback at `widget/spin.go:143-148`.
- **What is wrong:** `parse` wants a last group of exactly 3 digits; CLDR `tok` groups in twos ("1 00" for 100; Node agrees), so the shown text is refused and an edit that keeps the separators is dropped.
- **Impact:** low; one constructed-language locale. About 400 other tags round-trip.
- **Evidence:** `go test -count=1 -run TestFableSpinLocaleRoundTrip ./widget`: 64 failures, all `tok`.
- **Suggested fix:** learn the group sizes from the formatter's own output.

## Suspected (not confirmed, not in the JSON)
- **radlib sys/keyring** (`keyring.go:234-246, 367-374`): the Secret Service's unique name is learned once in `open`. If the service restarts, every reply is treated as forged and each call waits out CallTimeout (25 s) until the Keyring is reopened. No test written.
- **radlib sys/notify** (`freedesktop.go:200-215`): `ours[sid]` is set after `Notify` returns; a NotificationClosed or ActionInvoked that the reader handles before that is dropped, and the `server` entry stays. Needs a server that closes at once.
- **radlib app/update** (`update.go:218`): the signature URL is `ManifestURL + ".minisig"`, so a manifest URL with a query string asks for the wrong file. Usage edge, may be intended.
- **radlib net/url** (`host.go:146-152`): ASCII domains skip UTS #46, so `http://xn--/` and invalid Punycode labels are accepted where Node 22 (Ada) refuses them. This matches the bundled WPT `toascii.json` (and the current WPT file I fetched), so I did not count it.
- **radlib font/shape/arabic.go:242, 317**: `outAdv` is built and never read (staticcheck SA4010); dead work or a missing use in the stch code. Not analysed.

## Areas covered, and how deeply

Earlier hunts' fixes were not re-checked (no time), except where noted.

**Differential or model tests written this hunt (harness/ holds the sources; all clean unless a finding is named):**
- text/regex vs V8 (Node 22): 460,000 random patterns with lookbehind, backreferences, named groups, i/m/s/u/v/y/g, astral and lone-surrogate input. 21 differences, all judged V8 quirks against ECMA-262 (`\p{ASCII}` under /iv, matches starting inside a surrogate pair under /u). Modifiers `(?i:)` not compared (Node 22 lacks them). Oniguruma mode not tested.
- net/url vs Node `URL`: 250,000 parses and setter calls. Differences were spec changes newer than Node 22's Ada (`^` in paths) or Ada deviations; radlib matched my reading of the spec each time.
- text/buffer: model test of Insert/Delete/Replace/Undo/Redo/Snapshot and every line/offset/search accessor, 60,000 steps. Marks, Apply, groups, nav (grapheme/word) not tested.
- crypto/blake2b, md4, chacha20poly1305 (AEAD, XORKeyStream, Poly1305), scrypt vs golang.org/x/crypto; net/hpack Huffman vs x/net; hash/xxhash streaming vs one-shot; compress/bzip2 writer vs stdlib reader.
- compress/zstd (levels 1-22), brotli (q 0-11), xz, lzma writers vs reference decoders (Node zlib, Python lzma): 650 structured inputs up to 5 MB, chunked writes, random options.
- text/highlight: incremental vs fresh, 9 grammars (F-1).
- radui widget editors: random key/text/IME/pointer/a11y/resize/paint events on TextField, PasswordField, TextArea (wrap on and off), CodeEditor, 150 seeds x 250 steps each, valid and hostile input (F-2, F-3; clean with both fixed locally).
- radui widget "kitchen sink": about 30 widgets in one window including the v2 ones (reorderable List and TabBar, CommandPalette, Dialog, SpinBox LocaleFormat, DatePicker), 400 seeds x 600 steps (F-3; clean after). MenuBar had no items; Tabs, DocView, ColorPicker popover content, drag and drop were not driven.
- radui SpinBox LocaleFormat round trip over about 400 locale tags (F-4).

**Tools:** staticcheck SA checks on both repos for linux, windows, darwin (nothing real; one dead append noted above). `GOARCH=386 go test -short` on radlib archive, compress, encoding, media, image, net, doc, text, font, storage, hash, crypto, auth: all pass. Heuristic scan for file handles leaked on early returns: nothing.

**Read closely:** radlib sys/notify (notify.go, freedesktop.go, portal.go; #192/#222 as built), sys/dbus client.go, sys/keyring keyring.go (#222), sys/trash (xdg.go, rename_linux.go, windows.go with vtable slots, GUIDs and flag values checked against the Windows SDK from memory, darwin.go), net/websocket (all three files), app/update update.go and version.go, text/highlight highlight.go. radui widget/spinfmt.go, widget/tabbar.go reorder code, widget/editor.go parts named in the findings.

**Skimmed only:** concurrency promises ("safe for concurrent use") in intl/message, net/srtp and others by grepping for unlocked field writes; nothing found.

**Not reviewed at all (a later team should start here):**
- radlib: net/quic, net/http3, net/dtls, net/ice, net/turn, net/stun, net/ssh, net/sftp, net/ftp, net/sse, net/httpcache, net/mdns, net/cookiejar, web/fetch, web/html, web/css, script/js, all of doc/, cad/, image/, font/ (beyond tools), media/, video/, intl/ (already checked against Node by its authors), auth/, encoding/ (no toml/yaml/cbor/plist/ics work), storage/kv, encoding/sqlite, archive/, text/vt, text/spell, text/fts, text/fuzzy, text/textenc, text/ocr, unicode/.
- radlib platform code: sys/tray (sni.go, status_darwin.go; #192), sys/notify/darwin.go, sys/keyring/keychain_darwin.go and items.go, sys/fswatch, sys/serial, sys/hotkey, sys/power, sys/idle, sys/netmon, sys/assoc, sys/portal, sys/mpris, sys/fileop, sys/pty, sys/ffi, sys/objc, sys/win32, app/instance, app/build, app/pack, app/update/install.go.
- radlib break #195 (text/atom to text/intern): not looked at.
- radui: window/ (all backends: Wayland, X11, macOS, Windows), platform/wayland, internal/x11, internal/ibus, a11y (AT-SPI, UIA), text/, gfx/, apps/notes, widget/pdfexport, widget/syntax, DocView/Markdown/HTML blocks, Tree, Table, menus beyond random events. Breaks #97, #120, #121 were exercised only through the random tests (Dialog buttons, Grid not at all); #119 only by building.
- Shutdown, goroutine leaks and race runs: none done. No `-race` run this hunt.
- Gates (`go build ./...`, `go vet ./...`, full `-race` tests) were not run by me.

## Handoff
- **Status:** Done (hunt stopped early; see "Not reviewed").
- **Role and task:** engineer-reviewer, Claude Fable 5.2; whole-codebase bug hunt of radlib-go and radui-go v2.
- **Result:** 4 confirmed bugs with failing repro tests; fixes sketched and two of them tried locally (not kept).
- **Evidence:** this file, `findings/FABLE.json`, `repro-tests/`, `harness/`.
- **Risks:** F-1's obvious one-line fix regresses edit cost; use the fuller form. F-2 and F-3 are crashes in the most common widgets.
- **Next:** engineer-senior fixes F-1 to F-4 with the repro tests as regression tests; consider keeping the two monkey tests (`zz_fablemonkey_test.go`, `zz_fablesink_test.go`) in radui's suite. A further hunt should take the "Not reviewed" list, platform code and `-race`/shutdown first.
