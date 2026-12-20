# Archive: radui-go PLAN.md up to the radgo cutover

Frozen on Dec 20, 2026 (CT), when radlib-go and radui-go became one module, radgo. This is radui-go's PLAN.md copied verbatim from the old `v2.1` branch (commit a39e97e), which holds the most detail. The copy on the old `main` (commit d68ea58) differs only in the "Windows backend" section: there, native popups (#49), IMM32 inline preedit (#50) and OLE drag and drop (#52) are still listed as not built, because that work is on the 2.1 line only. Read that version with `git show d68ea58:PLAN.md` in radgo (both histories are merged in). The live parts are summarized in [../PLAN.md](../PLAN.md). Version numbers here are the old ones: 2.0 = radgo 0.2, 2.1 = 0.3, 2.2 = 0.4. Relative links below point to files as they were in radui-go and may not resolve here.

---

# radui-go plan

Decisions with dates, who decided and why: [DECISIONS.md](DECISIONS.md). Read it before starting; add a line when a decision is made.

**Status:** see "Current status" below. Open work is tracked in Forgejo issues and milestones; TASKS.md is retired.

## Plan after 1.0 (Josh, 2026-12-12 7:23 PM CT)

1. Finish 1.0 on both repos: done (radlib v1.0.0, radui v1.0.0, v1.0.1 tags).
2. Josh tests on his real machines: done for 1.0 (reports in project files `testing/`); his notes became 1.1.
3. 1.1: done (radlib v1.1.0, radui v1.1.0, 2026-12-13).
4. Josh folded the planned v1.1.1 into v1.2.0 (2026-12-14, 1:05 AM CT): no v1.1.1 release or tag; its items moved to v1.2.0.
5. 2.0 milestones for API changes are set up; the sample app step is open.

**Current status (2026-12-14):** radlib main 4ede687 and radui main 15feb36 are v1.2.0 content complete, waiting on Josh's
smoke tests (`testing/v1.2.0-smoke-tests.md`), then release gates and tags (radlib v1.2.0 first, then radui re-pins to it
and tags v1.2.0). Feature freeze is on (only v1.2.0, 2.0 and bug fixes). 2.0: radlib v2 d645313, radui v2 2f4126a; the
locked API breaks are done; fold-ins (net/socks, net/netrc, auth/sasl, net/ftp, sys/pty, encoding/terminfo, text/vt)
are merged into v2 only. A thorough bug hunt comes before the 2.0 tag. Last tags: radlib v1.1.0, radui v1.1.0.

## 2.0 (milestone v2.0.0, branch v2)

- #97 (locked break U1): widget `Tree.Label` (the deprecated `func(N) string` row namer) is removed; `RowLabel` names rows and `Tree.Label` is now `Base.Label`, the tree's accessible name. Migration: rename `t.Label = func...` to `t.RowLabel`.
- #119 (locked break U2): radui-go/v2 imports radlib-go/v2; go.mod pins a radlib v2 pseudo-version (re-pin to radlib v2's merge commit, then v2.0.0 before the tag). apps/notes uses `notify.New(ctx, &...)` and `tray.New(ctx, &...)` (radlib #192). The radlib types in radui's API (gfx aliases, markdown.Node, html.Node, buffer.Buffer, locale.Tag, sfnt) are now radlib/v2 types: apps must import radlib-go/v2 with radui-go/v2. Branch `v2-119-radlib-v2`.
- #120 (locked break U3): widget `Grid.Grow` (column weights) is renamed `Grid.ColGrow`, beside `ColGap`; `grid.Grow` is now `Base.Grow`, the grid's flex share in its parent, as on every widget. Migration: rename `g.Grow = []float64{...}` to `g.ColGrow`. Branch `v2-120-grid-colgrow`.
- #121 (locked break U4): widget `NewDialog(title, body)` takes no buttons; add them with `Dialog.AddButton` and `AddCancelButton`, which close the dialog. Old calls with buttons stop compiling. `Root.Alert`, `Confirm` and `Prompt` are rebuilt on them (same behaviour: the dialog closes before the callback; Escape cancels). Callers fixed: apps/notes shortcuts dialog, examples/widgets custom dialog, tests. Branch `v2-121-dialog-buttons`.
- Additive, merged into v2 (no API break): #118 `widget.CommandPalette`, `Command`, `Root.ShowCommandPalette`, `MenuCommands`, `MenuBar.Commands`; #117 `TabBar.Reorderable` and `OnReorder` (drag, Ctrl+Shift+Page Up/Down; `to` is the new index, unlike `List.OnMove`'s gap); #123 `SpinBox.LocaleFormat` and `SpinBox.Locale` (opt-in locale display and input). All untested on real machines.
- 2.0 release notes: release/v2.0.0-notes.md. **v2.0.0 released 2026-12-18** (Josh's yes), requires radlib-go/v2 v2.0.0.
- apps/notes bug hunt V2 (branch `v2-notes-notify`): notify.New gets context.Background() and a zero CallTimeout, so each backend attempt has its own 5 s bound (needs radlib bug hunt V1, branch v2-bughunt-notify; go.mod re-pin after it merges).
- Bug hunt 2 v2-only fixes (`fix/h2-radui-v2`, reviews/bughunt2-radui.md): B4 a right or middle click on a CommandPalette result no longer runs it (unexported `List.leftPickOnly`); B5 TabBar notes the press before OnSelect, so an OnSelect that adds or removes a tab drops the drag instead of dragging another tab; B11 SpinBox locale parse decodes one rune at a time (was O(n²)). The main-side fixes (B1-B3, B6-B10) come in with the next main merge from `fix/h2-radui`.

## v1.2.1 (branches held until v1.2.0 ships)

- CodeEditor big files (#115, `feat/115-editor-big-files`, on #114): an edit inside a long line lays out only the
  chunks from the one before the edit to the first new cut that matches an old one past it (cuts depend only on the
  text after the previous cut), splicing the old chunks back in, moved; it reads no more of the line. Chunk layouts
  are dropped once more than 64 are held and they were not used in the last two paints, and laid out again on
  demand (each chunk keeps its advance and metrics): a 5 MB line holds 14 MB after opening instead of 364 MB. Grapheme
  and word moves at a long line's start or end, clicks (snapOff) and Backspace/Home in long lines read only around
  the caret. The width is measured over the buffer's pieces without copying, counting columns only for lines that
  could be the widest; an edit in one long line takes the width from its layout. Text, SelectedText and line reads
  copy once, not twice. BenchmarkCodeEditorBig (Linux amd64 cloud VM, keystroke or edit plus frame and paint): 5 MB
  line insert/delete at start/middle/end 32-121 ms to 5-6 ms, open plus first paint 1.38 s to 0.57 s; 10 MB
  200k-line file open 42 to 28 ms, select-all plus Delete 12.5 to 6.9 ms; edits and scrolling in the 10 MB file stay
  about 5 ms (the paint of the editor itself). Left: an edit in a long line holding tabs reads the line again;
  forced 4 KB cuts in long non-ASCII runs move with every edit before them; a styler's StyleLine gets the whole line;
  Up/Down in a long line counts columns from the line start; the a11y node carries the whole text and, for lines in
  view, an x per byte; radlib `text/buffer` keeps the text of every SetText in its add buffer.
- CodeEditor big files, part 2 (#115, `feat/115-big-files-2` on `feat/115-editor-big-files` + main; needs radlib
  `fix/115-buffer`, pinned at 87dd6fa0 for testing): new `CodeEditor.Find(re, from, backward)` and
  `ReplaceAll(re, repl)` search the buffer a line at a time without copying the text (10 MB, word at the end: 9 ms
  and 15 KB, against 7 ms and 10 MB for Text plus regexp; `(?i)` 150 ms, regexp-bound; ReplaceAll of 50,000 matches
  313 ms, mostly radlib buffer.Apply). Styled long lines are patched like plain ones: only chunks whose styles
  changed are laid out again (TestCodeEditorLongLinePatch styled: 103 of 120 edits were whole layouts, now 2; a
  MatchStyler on a 5 MB line 77 to 63 ms per keystroke, the rest is the styler's regexp over the line). Multi-line
  styling was already incremental (only rows in view after the edit are restyled; 10 MB Go file with a Highlighter:
  5-8 ms per keystroke plus frame). Access copies the text once per change (buffer version) and gives a long line
  only its part in view; short rows take LineCarets once: AccessTree after a repaint 10 MB file 8.7 ms to 0.19 ms,
  5 MB line 564 ms and 729 MB to 0.76 ms. AT-SPI TextChanged quotes at most 1 MiB (whole offset and length), so
  opening a file over D-Bus's 128 MB limit no longer loses the signal. radlib buffer: SetText text freed (5 x 10 MB
  SetText: 87 to 23 MB held), grapheme/word moves read a window (2 MB line: 15-20 ms to 4-6 us), Column 37 to 1.5 ms.
  Left: a styler still gets the whole long line per edit; AT-SPI text methods convert offsets from the text start
  (bytesAt); TextArea restyles every line per edit; highlight's validTo walk after an edit is O(lines).
  Review fixes: a long line's access node keeps the whole line's Start and End (AT-SPI line reading reads the whole
  line from any offset in it) and gives x positions only for the part in view through the new additive
  `a11y.TextLine.XStart` (zero keeps the old meaning; the AT-SPI adapter pins offsets outside X to the view's edges
  and walks only X; TestClippedLongLine). `Find(nil, ...)` reports no match and `ReplaceAll(nil, ...)` replaces
  nothing, instead of panicking. ReplaceAll is linear in the matches (1 MB file, `return` to `RETURN`: 50,000
  matches 0.38 s, 100,000 0.75 s, 200,000 1.6 s, 500,000 4.4 s; about 10 KB short-lived allocation per match, peak
  Sys 58 to 443 MB), mostly radlib buffer.Apply splitting and joining its tree once per edit; left as is and
  documented in its godoc.

## v1.2.0

- New Experimental package `platform/wayland/staging` (#34, PR #42 from RadTerm): xdg-activation-v1, xdg-toplevel-icon-v1, ext-background-effect-v1, xdg-session-management-v1 and KDE's org_kde_kwin_blur, hand-written on #41's `NewChild`/`SendDestructor`/`NullString`; wire-tested only, not yet run from radui against a compositor. Protocol sources and licences in NOTICE.
- platform/wayland wl_touch (#30, PR #44 from RadTerm): `Seat.GetTouch` and `Touch` (down, up, motion, frame, cancel; v6 shape and orientation); `Touch.Release` drops events still on their way; a short event calls no handler. Wire-tested only; package window does not use touch yet.
- Right-to-left mirroring, second slice (#27, branch feat/27-rtl-mirroring): menus (bar order, menus hang from the right, submenus open left, mirrored items and keys; a Layer's Side is mirrored through the new `window.PopupSide.Mirror`, `PopupBelowAlignRight`, `PopupAboveAlignRight`), TabBar, scroll bars on the left and ScrollView starting at the right, TextField/TextArea start and caret at the right, SplitView, Expander, Checkbox/Radio/Switch, Button icons, Dropdown, SearchField, SpinBox, ProgressBar; pictures and icons are not flipped. `examples/widgets -dir rtl|locale` and View > Right to left show it. Left for later: List/Table/Tree, Slider, Calendar/DatePicker, toasts.
- Right-to-left mirroring, ColorPicker (#27, branch fix/27-colorpicker-rtl): the hue and opacity sliders follow Slider's rule in an RTL layout (Min at the right, Left raises, pointer maps mirrored); LTR unchanged.
- Right-to-left mirroring, third slice (#27, branch feat/27-rtl-slice3): List rows, Table columns (resize by the left edge, sort arrow left), Tree indent/arrow/keys, Slider (Min at the right, Left raises), Calendar/DatePicker follow the layout direction instead of the locale, toasts pinned by test; new `widget.DirectionalIcon`, `Painter.Direction`, `icon.Back`/`icon.Forward`, and `icon.Undo`/`icon.Redo` mirror in RTL. LTR output byte-identical to main.
  Behaviour change (release notes; Josh asked to confirm): Calendar and DatePicker now mirror by layout direction,
  not by locale (since v1.0.0 an ar/he locale mirrored the grid in an LTR layout; an en Calendar in an RTL layout
  now mirrors). To keep the old look: `root.SetDirection(widget.LocaleDirection(root.Locale()))`. `icon.Undo`/`Redo`
  now swap in RTL layouts (v1.1 said icons are never flipped).
- Code editor widget (#28, `feat/28-code-editor`): `widget.CodeEditor` on radlib-go `text/buffer` (piece table, undo,
  marks for caret and anchor, `Watch` for every change including direct `Buffer()` edits). Lines are laid out one at a
  time in the mono face, cached by content and only for the lines in view; tabs are expanded to real tab stops for
  display. Gutter, current-line highlight, Tab/Shift+Tab (selected lines together, one undo step), auto-indent with an
  extra level after `{ ( [`, soft-tab Backspace, smart Home, CRLF kept, selection/clipboard/primary/drop/IME/a11y as
  TextArea. `widget.LazyStyler` (`StyledLines`, `Advance`; `syntax.Highlighter` implements it) lets the editor style
  only up to the lines in view, catching up to them between frames. Not in scope: folding, minimap, LSP, multiple cursors
  (the issue text asked for multiple cursors; the lead's brief excluded them), soft wrap. Known gaps: the
  highlighter keeps its own text/buffer copy fed by `TextChanged` (the text is held twice; share the editor's
  snapshot later), the a11y node carries the whole text.
- CodeEditor long lines (#114, `fix/114-codeeditor-long-lines`): a line over 4 KB is laid out in content-defined
  chunks (1-4 KB, gear rolling hash, cut only between two ASCII characters that are not both punctuation, else at a
  grapheme boundary every 4 KB), cached by content, with their x positions kept on the row: caret x is a binary search
  plus one chunk, hit testing likewise, and painting draws only the chunks in view (wavy marks too). Grapheme and word
  moves, double-click words, columns for Up/Down and the IME surrounding text read only a few KB around the caret in a
  long line of ASCII-punctuated text (other text, and the line's ends, fall back to reading the line: 10-27 ms on 2 MB).
  2 MB line, Linux amd64 (cloud VM): keystroke plus frame 1.3 s to 15 ms, Left/Right plus frame 1 s to
  5 ms, open plus first paint 2.1 s to 0.4 s (BenchmarkCodeEditorLongLine*). Left: each edit still reads the line
  once (copy, tab expansion, chunk cuts, a few ms for 2 MB), and a styler's StyleLine gets the whole line; kerning
  and right-to-left reordering do not cross chunk boundaries.
- #114 review S1/S2 (`fix/widget-bughunt`): TestCodeEditorLongLineNav covers words and space runs longer than the
  navigation window (kills a mutant that drops navAround's edge fallback); the long-line chunk cache is trimmed once 256
  chunks were added since the last trim (or it holds 256 more than the rows use), not at twice the live count plus 256:
  2 MB line, 3000 keys typed mid-line, sampled heap peak 397 MB to 186 MB (TestCodeEditorLongLineChunkTrim).
- Widget bug-hunt fixes (`fix/widget-bughunt`, on #114; bughunt-v1.2-radui-widget W1-W4): W1 CodeEditor takes the
  tab map from the line itself when it reuses a pooled layout ("\tx" and "    x" share one), so caret, clicks and
  selection are right after tab/space changes. W2 Tab on a whole line selected with its break (triple-click, line
  number click) indents it instead of replacing it. W3 right to left the vertical bar stays at the left edge but no
  longer covers content: CodeEditor's gutter and an unwrapped TextArea's text start past the bar's strip (LTR
  unchanged). W4 MenuBar: Left/Right in an open menu after AddMenu no longer panics; a title added since the last
  Measure is skipped until the next frame.
- Superscript and subscript text (#29, `feat/29-superscript`): `text.Style.Position` (`text.Superscript`,
  `text.Subscript`) and `widget.Span.Position`. The span is shaped smaller and raised or lowered, with size and
  offset from the primary font's OS/2 superscript/subscript fields (each checked for plausibility) or synthesized
  (0.65 em size, 0.35 em up, 0.15 em down). A line grows to hold the moved text; carets, hit testing, selection,
  backgrounds and underlines follow. Markdown footnote references use it. The OpenType `sups`/`subs` features are
  not used: none of the test fonts has them, so that path could not be checked, and fonts often cover only digits.
- Bug hunt fixes (platform): P1 `fallbackCursor` no longer destroys a failed cursor buffer twice (`shmBuffer.destroy` is idempotent); P2 `Seat`, `Pointer`, `Keyboard`, `Output` and `DataDevice` `Release` now zombify like `Touch.Release`, so late events are dropped; P3 losing the Wayland keyboard capability releases held keys, clears modifiers and sends `FocusEvent{false}` like a leave (untested on a real compositor); D1 `MenuItem.Shortcut`/`SetMenu` docs say that on macOS with no key window the menu chooses the item (MenuEvent).
- Native macOS menu bar (#94, `feat/94-macos-menubar`): a `widget.MenuBar` goes into the system menu bar on macOS
  (the Root syncs it through the new `window.Window.SetMenu`, `MenuItem`, `MenuEvent`) and takes no room in the
  window; `MenuBar.InWindow` keeps it in the window. The application menu has About, Settings, Services, Hide,
  Hide Others, Show All and Quit; `MenuItem.Role` (`window.MenuRoleAbout`, `MenuRoleSettings`, `MenuRoleQuit`) moves
  an app's item there. The standard Edit (Emoji & Symbols) and Window menus stay, merged into the app's own Edit
  and Window menus (`MenuBar.AddRoleMenu` with `window.MenuRoleEdit`/`Window`/`Help`, else the English titles); the
  Help menu gets the help search. Shortcuts are shown as key equivalents (keypad keys excepted) but reach the focused
  widget first, then run the item; Disabled and Checked follow at the next frame (no per-frame cost while unchanged);
  items run on the UI goroutine. Other platforms unchanged. Untested until a Mac run (the API is in Stable packages,
  not marked Experimental). Native menus for Windows stay under "Outstanding work". Behaviour change: an existing
  app's MenuBar moves into the system menu bar on macOS unless `InWindow` is set.
- Inline images (#108, remainder of #92, `feat/108-inline-images`): `text.Style.Inline` (`text.Inline` box: Width,
  Height, Descent) lays a span out as one U+FFFC character (`text.ObjectReplacement`) of the box's width: neutral for
  bidi, break opportunity on both sides, never split, the line grows to hold it; `RichLayout.InlineRect` and
  `SpanStart`. `widget.Span.Image` (`widget.InlineImage`: Image, Src, Width, Height, Descent) shows a picture in a
  RichText on the baseline, scaled down to the paragraph's width; carets, hit tests and selection treat it as one
  character, copying gives its alternative text (the span's Text), screen readers get an image node (or a link node
  when linked). Markdown `![alt](src)` inside text becomes such a span; DocView loads it through `LoadImage` /
  `LoadImageAsync` (nothing is fetched by default; without a loader the alternative text links to src, as before).
  PDF export draws the pictures. Not done: HTMLBlocks still breaks a paragraph at `<img>`. A picture is shown at
  most `widget.MaxInlineImageSide` (8192 px) on a side; `Descent` is clamped to [-Height, Height].
  Behaviour change (release notes): `MarkdownBlocks` gives an inline image span no `Muted` style and no `Link` of its
  own (v1.1: muted alt text linked to the image); its `Link` is the link around the image, if any, so
  `[![a](i.png)](href)` now links to href. DocView still links alt text to the image while no picture is shown; apps
  building their own RichText from `MarkdownBlocks` get unlinked alt text unless they set a loader.
- Wayland cursor images (#35; PR #46, `takeover/46-xcursor`), Linux: `NewShmImage` copies an `*image.RGBA` into a wl_shm buffer of its own; `Pointer.SetCursorImage` shows it as the cursor with buffer scale and hotspot (refuses a size not a multiple of the scale). With radlib `image/xcursor` this is the XCursor theme fallback for compositors without cursor-shape-v1. Wire-tested only.
- AT-SPI and IBus peer-uid checks (#107, #80 follow-up, `fix/107-atspi-peer-uid`): the accessibility bus is refused
  unless its daemon runs as this user (SO_PEERCRED through radlib's new `dbus.Conn.PeerUID`, read on the bus
  connection before registering); IBus's check now runs on the D-Bus connection itself (no check-then-connect race).
  (The ErrNotUnixSocket refusal is defence in depth: radlib's ParseAddress already rejects tcp:, so no change there.)
  Release gate: go.mod pins radlib main 3bca2a7 (v1.1.1-0.20261214063731-3bca2a75eb99); tag radlib v1.2.0 first, re-pin go.mod to it, then tag radui.
- Wayland raw layer for outside bindings (#31, #32, #33; PR #41, `takeover/41-wayland-ext-proxy`): `Proxy.SendDestructor` (destructor request; later events to the object are dropped, id freed on delete_id; events carrying fds not supported yet), `Proxy.NewChild` (registers a child with its parent's version), `Encoder.NullString` (allow-null strings).
- Wayland fd leak fix (#64, PR #66, `takeover/66-zombie-fds`): events still on their way to a destroyed object
  have their file descriptors taken and closed (DataSource/PrimarySource send, Keyboard keymap), so the next
  fd-carrying event gets its own fd and a pasting client sees end of file. No API change.
- `a11y.RoleTerminal` (#36, PR #45, `takeover/45-role-terminal`): a terminal emulator's screen as one node with a
  Text. AT-SPI terminal (60); macOS AXTextArea (no terminal role; unverified on a Mac); UIA Edit with Value
  (read-only) and Text, like RoleTextArea. Appended after RoleToolBar, so existing Role values are unchanged.
- Bug hunt 2 B1 (`fix/h2-radui`, reviews/bughunt2-radui.md): AT-SPI replies and signals replace invalid UTF-8 and NUL with U+FFFD, one per byte so character offsets hold; dbus-daemon no longer drops the app's a11y connection over a Latin-1 file or file name.
- Bug hunt 2 B2 (`fix/h2-radui`): GetRangeExtents walks the range once and `lineOf` is a binary search; `(0, -1)` on a big text no longer holds the adapter lock for minutes.
- Bug hunt 2 B7 (`fix/h2-radui`): text-change events diff bytes and count characters only up to the change (no `[]rune` copies of the whole text per update).
- Bug hunt 2 B3 (`fix/h2-radui`): apps/notes checks a picture's size with `image.DecodeConfig` (cap 50 MP) before decoding, and caches failures by mtime.
- Bug hunt 2 B6 (`fix/h2-radui`): apps/notes `safeName` cuts a long title on a character boundary (no half-character file names).
- Bug hunt 2 B8 (`fix/h2-radui`): paragraph cache keys (`paraKey`) are disjoint for plain and styled paragraphs, so a crafted line with NUL cannot take another line's layout.
- Bug hunt 2 B9 (`fix/h2-radui`): Wayland `Decoder.Array` checks the length before rounding it up (no panic on 32-bit for a length near 1<<31).
- Bug hunt 2 B10 (`fix/h2-radui`): TabBar `Insert`/`Remove` clear the pressed close button, so the release does not close the tab that slid under the pointer.
- Mac smoke M1 (`fix/mac-smoke`): `TestCodeEditorUndoClipboard` redid with Cmd+Y, which is not redo on macOS (the editor is right); the test now redoes with Primary+Shift+Z and checks Cmd+Y does nothing on macOS.
- Mac smoke M5, #61 (`fix/mac-smoke`): leaving a password field selects the earlier input source only after secure event input is off, system-wide with `TISSelectInputSource` (and the input context), recorded with `TISCopyCurrentKeyboardInputSource`, checked once more at the next poll; order in `inputSourceMemo.passwordChanged`, tested with a fake TIS. Untested on a Mac.
- Mac smoke M7, #81 (`fix/mac-smoke`): Josh's log shows no password text (the emoji lines were from a normal field); the emoji picker typing nothing in a password field is expected (Roman-only sources, as native password fields); docs check 103; `RADUI_COCOA_DEBUG` now logs calls dropped while no text field has the keyboard. Picker unreliability in normal fields not reproduced (no Mac).

## Team and order of work (set 2026-12-09, lead; no library work starts until Josh says go)

**Team.** The project runs on the Rad Engineering Team plugin. Every worker loads its matching `engineer-` skill, replies in the shared handoff format, and never merges its own work.

| Role | Default model |
|---|---|
| lead | Opus |
| senior | Opus (Fable only for the hardest work) |
| junior | Sonnet (Haiku for mechanical work) |
| reviewer | Fable 5.2 medium, a standing thread (Opus for small diffs) |
| QA | Opus |
| security auditor | Fable |
| release | Sonnet |

The reviewer is never weaker than the author. Decisions are logged in [DECISIONS.md](DECISIONS.md).

**Order of work** (Josh, handoff-2026-12-09.md section 0). A later tier does not start while an earlier tier has items that can be acted on.
1. Get familiar: read the handoff, both PLAN.md files, API.md, DECISIONS.md and the open branches and PRs.
2. Bugs and fixes: crashes, wrong behaviour and security first.
3. Minor modifications: doc-gate gaps, API consistency, merging or closing finished branches.
4. Major modifications: API breaks and restructures, then releases (radlib v0.5.0, radui v0.5.0 matched).
5. Features.

**Ready briefs, radui-go** (role, model; the lead may change a model per task).
- Tier 1: familiarize. Each worker reads the files above first.
- Tier 2, bugs, one `fix/` branch each, one commit per fix:
  - Merged after review: `fix/a11y-properties-set` (3143ba7), `fix/a11y-index-in-parent` (264c4a7), `fix/a11y-close-once` (0337646), `fix/pdfcanvas-actualtext` (c1d7bf6), `fix/objc-copies`, `fix/genalias-sort`. Open, the other team's branch: `fix/a11y-darwin-class` (reviewer finding in DECISIONS.md: no behaviour change, `darwin.DefineClass` has been idempotent since e8280f4). `fix/v0.2.3-review` is gone.
  - Real-Mac checks of the stuck-menu, submenu and Cmd+W fixes, and VoiceOver: Josh's Mac, QA, Opus, when he brings it back.
- Tier 3, minor:
  - `RADUI_A11Y` parsing parity, package doc sample, document the macOS Expand/Collapse gap: junior, Sonnet.
  - Windows `file://` URI with the leading slash before the drive letter: senior, Opus.
  - AppImage runtime checksum pin in `build.go`: junior, Sonnet.
  - `ui/widget-godoc`, `ui/a11y-audit` and `ui/hidpi-keys` are finished. `ui/widget-godoc` is merged (via `mrg/widget-godoc`). `ui/a11y-audit` is in review as `mrg/a11y-audit`. `ui/hidpi-keys` (6fdfb97) is in review as `mrg/hidpi-keys`, with the review's fixes on that branch (see "Builder notes: hidpi-keys review fixes" at the end of this file); `mrg/a11y-audit` merged (c4b1c30) and main is merged into `mrg/hidpi-keys` (cf3ec02); next is review, then QA. Docs-gate audit of radui packages: junior, Sonnet, with the reviewer checking.
- Tier 4, major:
  - `a11y.Open(*Options)` and `widget.Run` options plus `Root.Step(ev)`, one reviewed API sketch first: senior, Opus.
  - `Primary+` shortcut token resolved in `window`: senior, Opus.
  - Surface (`*gfx.Surface`) image cache redesign: senior, Opus (Fable for review if hard).
  - v0.5.0 matched with radlib: QA, Opus; release, Sonnet; after the reviewer confirms every commit since v0.3.0 was reviewed and Josh says yes.
- Tier 5, features: GPU renderer from `sketch/gpu-renderer` (paused with the huge browser features), Windows backend verification on a real Windows machine (Josh), later widgets: senior, Opus.

> **Josh's guiding line (2026-12-08, via the lead PM):** "Basically the radlib and radui should be moving towards a beautiful library set right now at light speed but also following our rules and correctness ideals."
> In practice: maximum speed through more parallel builder-and-reviewer pairs, never by skipping steps. An API sketch is reviewed before code; then branch, independent review, merge. Correctness and a clean, consistent API come first; naming, error handling, docs and package layout stay consistent across both libraries. If reviews queue up, add reviewers or slow the builders; never thin out a review.

> **Documentation gate (merge gate, both libraries; Josh via the lead PM, 2026-12-08 9:31 PM CST):** "Also, please make sure everything that's being done in the libraries are documented well. I don't want to end up with an API that can only be reasoned about by learning the whole library lol"
> 1. **Package doc.** Every package says what it is for, when to use it and when not to, and gives a short quick start a newcomer can follow without reading other packages.
> 2. **Godoc.** Every exported identifier has godoc covering behaviour, errors, concurrency safety, ownership and lifetime, zero values, and units.
> 3. **Examples.** Every package of real size has at least one runnable Example test (Example_xxx), so the docs are compile-checked.
> 4. **Self-contained.** A package is understandable on its own. Cross-package concepts (origin, display list, DOM node and the like) get one canonical doc page that the others link to.
> 5. **Sketches and reviews.** API sketches include the planned package doc. Reviewers reject any branch where a public API isn't documented, or where using it needs knowledge from outside its own docs.
> 6. **Backfill.** The audit worker runs a docs pass that lists the packages failing items 1-3 and fixes them in this order: used packages, then browser packages, then the rest.
> 7. **Top-level guide.** Each repo gets a guide (README or doc.go) with a map of the package areas and where to start.
>
> **Documentation gate, additions (Josh, 2026-12-08 10:50 PM CST, restated):** the gate above is a required merge gate and reviewers enforce it. Specifics:
> - Package docs give purpose, when to use it, and a standalone quick start. Every export documents errors, concurrency safety and units.
> - Runnable Examples for every package of real size. A concept shared by many packages gets one explanation page that the others link to.
> - Reviewers reject undocumented or context-dependent interfaces.
> - The doc audit goes: packages the apps use, then browser packages, then the rest. It checks that docs are accurate (match behaviour, units, errors), not only present.
> - Each library has a top-level guide (README or doc.go) with a map of the areas and where to start.

radui-go is a generic native UI toolkit for Go. Nothing in it is specific to
browsers or any one application. It is organized in layers so an app can use
as much or as little as it needs: just the rasterizer, a window with a
framebuffer, or eventually the widget toolkit.

## Priorities from 2026-12-09 5:18 AM CST (Josh, via the lead PM)

> "Also let's go ahead and start shoring things up NOW on radui and radon as far as API structure goes. Let make sure the general structure of things that are in play is something we are happy with, that way we can be sure not to break existing user apps when we add features and fix bugs. Only when we make breaking changes should user applications break. For the next while let's make sure to prioritize fixing bugs and removing experimental labels. Pause large feature work. All together: We want to focus on getting out a stable print2cad today over library features"

What this means:

1. **Huge browser features are paused** (revised 11:22 AM CST: "keep the library work going too ... Just keep huge browser features paused like the js engine and whatnot"): JS engine, GPU renderer, web/dom, web/layout, css engine, event loop and bindings. Each stopped at a clean point with pick-up notes. Normal library work goes on, reviewed as usual: toolkit packages, fixes, audits, fuzzing, docs, and small browser-adjacent pieces that are useful alone (origin, URL, HTTP, image decoders, CSP). New packages start in the stable shape the API review sets.
2. **Queue order:**
   - (1) read in;
   - (2) bugs;
   - (3) minor work: doc-gate gaps, API consistency, the AppImage checksum pin, merging or closing finished branches;
   - (4) major work: Run options/Step, the Primary+ token, the surface cache redesign, then v0.5.0;
   - (5) features.

   A later tier does not start while an earlier one has items that can be acted on.

### Release plan for today (lead PM for Josh, 2026-12-09 5:49 AM CST): matched v0.5.0

> "We also would like to 1.0 and version match libraries and ui today but I understand that probably won't happen. At the very least we should shoot for version matching the libraries before we 1.0 print2cad and before our next release of mentorsoft"

- **Required today:** radlib v0.5.0 and radui v0.5.0, cut from main after every commit since radlib v0.4.0 and radui v0.3.0 has been reviewed. radui v0.5.0 requires radlib v0.5.0. The API-review breaks wait for the next matched pair. app/build v2 (a break against v0.4.0) is in, with its review fixes and api-breaks.txt.
- **Stretch:** a matched v1.0.0, likely within days. The API review lists what blocks 1.0.

### Versioning policy (lead PM, 2026-12-09)

- **major.minor match across radlib-go and radui-go;** patch numbers are independent. radui vX.Y.* requires radlib vX.Y.*.
- **Minor and major bumps happen together.** A repo with no changes gets a tag noted "compatibility release, no changes".
- **Strict semver from v0.5.0:** a patch release fixes bugs and never changes API. A minor release may add API. A breaking change is deliberate: it is listed in api-breaks.txt and in the release note, and it waits for the next minor (major after 1.0).
- **First aligned release:** v0.5.0 for both repos, with radui skipping v0.4.0. This is pending Josh's word. 1.0 comes later, for both together.
- **Release checklist additions:**
  - diff main against the last tag and confirm every commit in the range was reviewed;
  - run the API compatibility check (internal/apicompat in radlib-go, from tk/apicompat ce78704) against the last tag, which fails on any break not listed;
  - a minor or major tag in one repo without the matching tag in the other fails the check.

### API stability review

Josh wants the structure of everything in use settled now, so that later fixes and features do not break apps.

**What is checked in each package:**
- names and layout;
- constructors and the Options pattern (API.md says pointer Options, with nil meaning defaults);
- error types and sentinels;
- context use;
- concurrency contracts;
- zero values.

**Outcome for each package:**
- **keep**;
- **fix before stable**, a deliberate break with a one-line release note, batched into v0.5.0;
- **stays experimental**, with the marker line `Experimental:` in its package doc.


**Who does what:**
- radlib inventory: au/api-review (`api-review/radlib.md`), written by the Browser Engine worker, now redirected.
- radui inventory: written once the radui fix list is merged. It includes the widget commits pushed straight to main (95fe441, 7dc7c3e, 0233465, 04f8123 and 7865c19), and the planned breaks a11y.Open(*Options), Run options/Step and the Primary+ token.
- Compatibility checker: internal/apicompat in radlib-go (from tk/apicompat ce78704), stdlib go/types only.

The proposed list of v0.5.0 breaks goes to Josh before any of them are made.

**Stable/experimental list:** this starts empty. A package is moved to stable when it passes the review, the documentation gate, tests and fuzzing. Used packages are done first.

| Package | Status | Date | Notes |
|---|---|---|---|
| (none yet) | | | |

### radui work now (2026-12-09)

**Bugs first.** The UI worker does these one fix/ branch at a time, from "Josh's review list" below:
1. Properties.Set guard: merged (3143ba7)
2. indexInParent nil guard: merged (264c4a7)
3. idempotent Linux Close: merged (0337646)
4. darwin class lookup: `fix/a11y-darwin-class` is open with the other team; reviewer finding: no behaviour change (`darwin.DefineClass` has been idempotent since e8280f4)
5. pdfcanvas ActualText sub.End: merged (c1d7bf6); the RTL mark bug is a known issue in the package doc (acf1887)
6. RADUI_A11Y parity
7. deterministic genalias

**Waiting for the API stability review, then v0.5.0 together:** a11y.Open(*Options), Run options/Step, the single Primary+ shortcut token, and the surface image cache redesign.

**Paused:** sketch/gpu-renderer at b5d1092. Its pick-up notes are in DESIGN.md. The revision items are still open, including taking out the masked-render-thread plan.

**radui v0.3.x patch.** If a fix above is needed by an app before v0.5.0, it goes into a v0.3.1 patch cut from v0.3.0 by the same rule as radlib (bug fixes only, every commit reviewed). Otherwise everything goes into v0.5.0.

## Current state and next steps (2026-12-08 10:45 AM CST)

Read this first when picking the project up, for example from a new
account. Everything needed is in the two repos; nothing lives only in a
chat.

**Released.** `v0.3.0` on 2026-12-08 11:55 PM CST, requiring radlib-go `v0.4.0` (TextArea Tab inserts an indent by default, TextArea editor API, build.go; notes in the Gitea release). Before it: v0.2.2 and v0.2.3 (see their releases). Before those: `v0.2.2` on 2026-12-08 at 020de7d, requiring radlib-go `v0.3.1` (MenuBar binds shortcuts, window.ParseKey, SearchField OnKey order, Tokens.Clamped; notes in the Gitea release). Before it: `v0.2.1` on 2026-12-08, requiring radlib-go `v0.3.1` (ButtonWarning, Dialog.MaxWidth, TextField.OnKey, Windows App.Post fix). Before it: `v0.2.0` at 274638c, requiring radlib-go `v0.3.0` (adds the experimental Windows backend; notes in the Gitea release). Before it: `v0.1.0` at 240cd8e. Published tags never move: fixes after this go into v0.2.1 or v0.3.0. Linux
(Wayland) is the verified platform. Experimental: the macOS backend
(`platform/darwin`, Cocoa window code, NSAccessibility adapter), which
has had little time on a real Mac.

**State at 2026-12-08 3:30 PM CST.** v0.2.1 (requires radlib-go
v0.3.1) holds everything merged so far: the Windows backend
(experimental, run on real Windows only through MentorSoft), the macOS
NSAccessibility adapter (experimental, unreviewed on a real Mac) and
MentorSoft's gaps. Branches: main only. Open PRs: none.

**Current batch:** hardening for v0.2.2: the open reviewer findings
below. Tags only with Josh's yes.

**v0.2.3 released (2026-12-08 5:25 PM CST, tag at 11511c2, lead PM yes).**
Menu shortcuts (plus and keypad plus), ParseKey names, opt-in macOS
`window.Options.HandleCloseKey` (notes uses it). **⌘W Mac run pending
(Josh):** ⌘W closes the tab and not the window; Shift-⌘W, Option-⌘W and
Control-⌘W keep their menu meanings; Window > Close with the mouse still
works; ⌘Q quits; no stuck key after ⌘W; IME on and Caps Lock on behave the
same.

**Coordination (shared with radlib-go).** The Library Manager leads both
repos and reports to the lead project manager (Josh's liaison; its
confirmations count as Josh's yes). The cross-project waiting board, the
reporting line and the release checklist live in radlib-go PLAN.md,
"Current state". Every radui-go tag follows that checklist: tell the lead PM whether a tag
touches widgets, menus or shortcuts. App projects send changes as PRs; the
Library Manager reviews and merges them.

**After that.** VoiceOver on the Mac when the Mac is back online, widget ideas under
"Later".

**Reviewer findings** (all four closed in the v0.2.2 hardening batch,
2026-12-08): every exported function and method in `widget` is
documented, with a test that keeps it so; design tokens are clamped
(`Tokens.Clamped`, applied by `Theme.WithTokens`); `gfx/pdfcanvas` has
an Example (it already existed); a Wayland pointer leave during a drag
releases every held button first (`window.wlWindow.pointerLeft`, test
`TestLeaveDuringDragReleases`, translation level, no compositor needed).

**How to work here.** Push tested work to main, `git pull --rebase`
first. Before a push: gofmt, `go vet` for linux amd64/arm64, darwin and
windows, tests (headless Weston or sway for e2e, see "Round 2 status").
Bump the radlib-go requirement with a real fetch (`GOWORK=off
GOPRIVATE=git.radon.win go mod tidy`). Auth is the `RADON_GIT_TOKEN`
environment variable.

## Outstanding work, not in progress (added 2026-12-08 4:00 PM CST)

Everything planned or deferred that nobody is working on now. The shared
cross-repo list (JS engine, protobuf/gRPC, web, media, repo-survey) is in
radlib-go PLAN.md, "Outstanding work". Tags need Josh's yes.

- **GPU renderer:** Vulkan on Linux, no cgo, then Metal. Waits until after
  v0.1; the notes app has now dogfooded the APIs, so it can start.
- **Mac:** a real VoiceOver pass over examples/widgets (test Mac is
  offline), then the other Mac-only items under Phase 4.
- **Windows backend (experimental):** Josh's run of examples/widgets on
  real Windows and the fixes it finds; native menus (menus draw inside the
  window today), native popups and in-place (inline preedit) IME beyond
  what the design notes list, OLE drag and drop, IFileDialog via a
  sys/com, UIA accessibility, a Windows stand-in for sys/portal so
  apps/notes builds, live resize during the modal move loop. See
  "Windows backend".
- **Widgets, "Later":** mirrored layouts for right-to-left locales, a code
  editor widget on radlib text/buffer (huge files, multiple cursors),
  other platforms if wanted. (Superscript in text layout: v1.2.0, #29.)
- **v0.1-era snags:** see "Notes app: known snags".

## Josh's review list (2026-12-08 10:51 PM CST; checked against main)

Josh invited input ("I am not the end all be all"); the notes marked **Assessment** are mine, from reading the code. Checked against current main; none of the items below is fixed yet unless marked.

### 1. Bugs and crash risks
- [ ] **Properties.Set bounds and type guard** (`a11y/atspi_linux.go:593-598`). Confirmed: `vs[2].(float64)` with the `ok` dropped, and no length check. Check `len(vs) >= 3` and `ok`, return false (InvalidArgs) when malformed. **Assessment:** agree; also check the Text/other Set branches for the same pattern.
- [ ] **Darwin class lookup before fallback** (`a11y/nsax_darwin.go:362-378`). Confirmed: `DefineClass` error falls straight back to bare `NSAccessibilityElement`, losing the `accessibilityPerform*` methods when a second Adapter opens. Call `darwin.Class(name)` first and use it if non-zero. **Assessment:** better to look up first, define only if absent, and keep the fallback only for a real define error. Needs a Mac test (test Mac is offline).
- [ ] **indexInParent nil guard** (`a11y/atspi_linux.go:731-742`). Confirmed: `t.w.tree.Nodes[p].Children` with no check. Guard it and return -1. **Assessment:** `Nodes` may be a map or a slice; match the type (`pn, ok :=` for a map). Also guard `parent[...]` consumers like `a.ref(t.win, p)`.
- [ ] **Idempotent Linux Close** (`a11y/atspi_linux.go:222`). Confirmed: no `closed` guard (the darwin one has it). **Assessment:** use `sync.Once` or an atomic, since `Close` may race with the bus goroutine.

### 2. Correctness, parity, API consistency
- [ ] **pdfcanvas ActualText span** (`gfx/pdfcanvas/pdfcanvas.go:497-498`). Confirmed: `sub := run; sub.Glyphs = run.Glyphs[i:j]` leaves `sub.End` at the parent's end. Set `sub.End = run.Glyphs[j].Cluster` when `j < len(run.Glyphs)`. **Assessment:** agree; add a mixed-font test that extracts text and checks nothing is duplicated. Watch right-to-left runs, where clusters decrease: the end bound may be the previous glyph's cluster there.
- [ ] **Stale `*gfx.Surface` cache** (`pdfcanvas.go:55,418-424`). Confirmed: `images map[*gfx.Surface]*pdf.Image`. **Assessment:** prefer correctness over a doc note: key the cache by pointer plus a cheap content hash, or let callers opt in (`Canvas.DrawImageCached`). Document the retention either way.
- [ ] **RADUI_A11Y parsing parity.** Confirmed: linux `== "1"` (atspi_linux.go:181), darwin `!= ""` (nsax_darwin.go:95). Use one helper with `strconv.ParseBool` semantics ("1", "true"; "0" and "" mean off). The package doc already says `RADUI_A11Y=1`.
- [ ] **`a11y.Open(*Options)`** (`a11y/a11y.go`, `open_other.go`, both backends). **Assessment:** agree for API.md consistency, but it is breaking for the one caller (`widget/run.go`) and for experimental macOS code; do it now, before the next tag, with nil meaning defaults (AppName from `os.Args[0]`).
- [ ] **Package doc sample in a11y** (a11y.go). Add a short code sample to the package comment next to the existing example_test.go.
- [ ] **Deterministic genalias** (`gfx/internal/genalias/main.go:173-175`). Confirmed: types and funcs are sorted, `vars` is not. Sort `vars` by name too, and `consts` groups by their first name.
- [ ] **Document macOS Expand/Collapse gap** in the a11y package doc's known-gaps list (the actionMask in `nsax_darwin.go` has no Expand/Collapse; Linux has them through DoAction). **Assessment:** better to implement them on macOS (`accessibilityPerformPress` on a disclosure element, or AXExpanded set) when a Mac is back; document until then.

### 3. Ergonomics and loop plumbing
- [ ] **Widget runner with Step and Run** (Josh's sketch: `Poller`, `Target`, `A11yBridge`, `RunOptions{AppName, A11y, OnTick}`, `Root.Step(win, ax)`, `Root.Run(app, win, opt)`). **Assessment:** `widget.Run(app, roots...)` already exists (`widget/run.go`) and does most of this: event dispatch, window close, and a11y connect in the background (the adapter opens in a goroutine because the bus can be slow to start). Keep Josh's sketch as the plan for the lower tier, with these adjustments:
  - `window.App.Poll` is a range-over-func iterator (`for ev := range app.Poll()`), not `Poll() bool`, so `Poller` must match that or wrap it.
  - Opening a11y synchronously in `Run` could stall startup on the bus; keep it asynchronous as now, and keep the first frame independent of it.
  - Multi-window apps are why `Run` takes several roots; `Root.Step` as one frame of one root fits underneath it. Make `Run` a loop over `Step`, so the two tiers share code.
  - Keep `widget` free of a `window` import where it is today; `run.go` already imports both, so either split it into a `widget/run` subpackage or keep the consumer-side interfaces and accept the import in this one file. Decide in the sketch review.
  - Zero-value `RunOptions` and `nil` allowed, as Josh says. Add `OnTick` and an explicit `A11y` override.
- [x] **`Primary+` / `Mod+` shortcut tokens** (built on feat/17-primary-shortcut, issue #17: `window.ModPrimary`, `window.ParseShortcut`, `Shortcut.Match`/`String`; widget menus and apps/notes use `Primary+`) (`window.ParseKey`, `widget.MenuItem.Shortcut`). `window.ParseKey` is in `window/keys.go`; `apps/notes/helpers.go` `platformKeys` currently rewrites "Ctrl+" to "⌘" by string. Resolve the token once in a window helper (`window.PlatformShortcut`) so menus, key binding and display all agree. **Assessment:** agree; use `Primary+` as the only name (one token is easier than two), accept `Mod+` as a synonym only if Josh wants it. Keep the Mac-specific exceptions (Control+Tab) explicit.
- [ ] **Windows `file://` URI in apps/notes/export.go:44.** Confirmed `"file://" + p`. Use `(&url.URL{Scheme: "file", Path: filepath.ToSlash(p)}).String()`. **Assessment:** on Windows a drive path needs a leading slash (`/C:/...`), so add it when `p[1] == ':'`.

### Verdicts on Josh's logic (checked against main, 2026-12-08 10:55 PM CST)

Real, as he describes: Properties.Set (`vs[2]` unchecked, and `vs[2].(int32)` in the Id branch drops `ok` too), the darwin class fallback, `indexInParent` (`Tree.Nodes` is `map[uint64]*Node`, so a missing parent gives a nil pointer and a panic), Linux Close not idempotent, the pdfcanvas `sub.End` bug (`clusterTexts` extends the last cluster of each sub-run to `run.End`, the parent's end, so the text of the other fonts repeats), the stale surface cache, RADUI_A11Y mismatch, the unsorted `vars`, `a11y.Open(Options)` by value, and the `file://` URI. None is already fixed.

Real but the proposed fix needs a tweak:
- pdfcanvas: `sub.End = run.Glyphs[j].Cluster` is right for left-to-right runs only. With right-to-left clusters descending, or a font run in the middle, the end should be the smallest cluster in the whole run greater than the sub-run's largest cluster, else `run.End`. Compute that instead.
- Windows `file://`: also needs the leading slash for drive paths (`/C:/x`).

Wrong or needs rethinking: the Run/Step sketch. Problems found:
1. It calls names that do not exist: `Root.Step`, `NeedsRender`, `Render`, `HandleA11y`, `A11yTree`, `a11y.Window`, `Adapter.Poll`. Today's API is `Root.Frame() error`, `Root.Handle`, `Root.HandleAccess(a11y.Request)`, `Root.Deadline()`, `Adapter.Update(win uint32, *Tree)`, `Adapter.Active()` and `Adapter.Remove`. Adapter requests arrive through the `OnRequest` callback (posted to the app queue), not by polling the adapter.
2. `Poller.Poll() bool` is not what `window.App.Poll` is: it returns an iterator of events (`for ev := range app.Poll()`), and `PollTimeout(d)` wakes for animation and timer deadlines. A bool loop would also lose frame pacing: the loop must sleep until `Root.Deadline()` and must not spin.
3. "widget must stay decoupled from window and a11y" is already not true: `widget/root.go` imports `window` and `a11y`, and `widget/run.go` does the loop. Decoupling would mean moving the loop out, not adding interfaces beside it.
4. Errors: `Step` drops the error from `Frame()` (rendering can fail), and `Run` ignores the app's own error. Opening a11y synchronously can stall startup; `Run` opens it in the background and the first frame does not wait.
5. Single window only: it cannot serve popups, which belong to the toplevel's root, or several windows.
6. Open answered: the first frame does not stall today, since the compositor's first configure event arrives at once; an explicit initial `Frame` is still harmless.

Better shape (for the sketch review): keep `widget.Run(app, roots...)` as the one-call runner and extend it with options: `widget.RunWith(app, &RunOptions{AppName, A11y *a11y.Adapter, OnTick func(), Roots})`, nil for defaults; and expose one-root `Root.Step(ev window.Event) error` (handle one event, run `Frame`, sync a11y) for apps that own their loop. Use the real concrete types, not new interfaces: the interfaces earn their keep only for tests, and a fake `Host` already exists. Put the Mod/Primary resolution in `window` so `widget` stays a thin client.

Order: the four crash-risk items and the two cheap parity items first (small, one commit each), then pdfcanvas, then `a11y.Open(*Options)` together with the Run/Step work and the shortcut tokens as one reviewed API sketch.

## Ground rules

- **Pure Go, never cgo.** Every build is `CGO_ENABLED=0`.
- **cgo and -race (Josh, 2026-12-09):** "when I say no Cgo, I don't mean that you can't use cgo for testing race conditions. Just that you can't require or rely on cgo to build". No package may need cgo to build; builds and releases are `CGO_ENABLED=0`. cgo in tests is fine.
- **-race is a merge gate (Josh, 2026-12-09):** every branch passes `go test -race` on linux/amd64 (darwin too where a session can run it) before merge, and a tag needs a clean `go test -race ./...` on main. Packages with goroutines, locks, channels or callbacks must have tests that exercise concurrent use. The Audits worker runs a -race sweep of both repos (used packages first); apps run -race in their own suites.
- **GPU permanent loader plan:** in radlib-go PLAN.md, section "GPU: permanent loader plan" (document only; decisions pending with Josh).
- **No external dependencies.** Only the Go standard library and packages
  from [radlib-go](https://git.radon.win/radon/radlib-go).
- **General-purpose code lives in radlib-go.** Anything useful outside UI
  work (C calls without cgo, memfd, font file parsing, image codecs) goes
  there, and radui-go imports it.
- **No global state.** Everything hangs off an `App`, a `Window` or an
  explicitly created object. Two apps in one process must not interfere.
- **Explicit poll loop first.** The app owns the loop and pulls events.
  Callback-style APIs may come later as a layer on top, not a replacement.
- **HiDPI is visible.** A window reports its scale; framebuffers are in
  device pixels and the app decides how to use the scale.
- **The renderer sits behind an interface** (`gfx.Canvas`) so a GPU backend
  can be added later without breaking apps that draw through it.
- **Platforms:** Wayland on Linux and macOS. Others may come later; the
  `window` package must not leak platform types so a new backend is purely
  additive.

## Packages, bottom to top

| Package | Purpose |
| --- | --- |
| `platform/wayland` | Pure-Go Wayland client: wire protocol over a Unix socket, fd passing, shm buffers (via `radlib-go/sys/memfd`), `wl_compositor`, `xdg-shell`, `wl_seat`, keyboard, pointer, `wl_output`, and later fractional scale, cursor shape, clipboard and decorations. |
| `platform/wayland/xkb` | Our own XKB keymap text parser: keycodes to keysyms, modifier state, UTF-8 output. `xkb/compose` reads X11 Compose tables. (Done, from RadTerm.) |
| `platform/darwin` | Objective-C runtime bridge on top of `radlib-go/sys/ffi` (dynamic imports plus assembly trampolines for `objc_msgSend`), then `NSApplication`, `NSWindow` and an `NSView` that shows a CPU-drawn bitmap through CoreGraphics. |
| `window` | One cross-platform API over both platforms. Apps never import `platform/...`. |
| `gfx` | CPU rasterizer drawing into a premultiplied 32-bit framebuffer: paths, fills (non-zero and even-odd), strokes (joins, caps, dashes later), anti-aliasing, clipping, affine transforms, image blitting. |
| `text` | Glyph rasterization and caching on top of a TTF/OTF parser, basic shaping (cmap, kerning, later GSUB/GPOS basics) and line breaking. The font *file parser* is general-purpose and lives in `radlib-go/font/sfnt`; segmentation, line breaking (UAX #14), bidi (UAX #9) and normalization come from `radlib-go/unicode/...`. |
| `widget` | Retained widget toolkit: flex layout, themes, the usual controls, text editing with IME, menus, dialogs, lists, trees. |

Dependency direction: `widget → text → gfx`, `window → gfx + platform/*`.
`gfx` and `text` never import `window` or any platform package, so they are
usable headless (tests, image generation, servers).

## API feel

```go
app := window.NewApp()
w, _ := app.NewWindow(window.Options{Title: "demo", Width: 800, Height: 600})
for app.Running() {
    for ev := range app.Poll() {
        switch e := ev.(type) {
        case window.KeyEvent:
        case window.ResizeEvent:
        case window.CloseEvent:
            w.Close()
        }
    }
    fb := w.Framebuffer() // *gfx.Surface
    fb.Clear(gfx.RGB(30, 30, 30))
    fb.FillRect(gfx.Rect{10, 10, 200, 40}, gfx.RGB(80, 160, 255))
    w.Present()
}
```

## Key technical decisions

- **Pixel format.** `gfx.Surface` stores premultiplied alpha in B, G, R, A
  byte order (a little-endian `0xAARRGGBB` word). That is exactly Wayland's
  `ARGB8888` and CoreGraphics' `kCGImageAlphaPremultipliedFirst |
  kCGBitmapByteOrder32Little`, so a window's framebuffer can live directly in
  the shared-memory buffer the compositor reads, with no conversion pass.
  `Surface` also implements `image.Image` and `draw.Image` (premultiplied
  `color.RGBA`) for interop with `image/png` and friends.
- **Rasterizer.** Paths are transformed, curves flattened to lines, and lines
  accumulated as exact signed area into a per-pixel buffer (the "signed area
  accumulation" approach used by modern font rasterizers). A prefix sum per
  row gives the winding coverage, and the fill rule is applied to it. This
  yields analytic anti-aliasing with no supersampling.
- **Strokes** are converted to fill geometry (positively oriented segment
  quads plus join and cap polygons) and filled with the non-zero rule, so
  overlaps never cancel or seam.
- **Clipping** starts as a rectangle stack; arbitrary path clips use a
  coverage mask later.
- **Wayland buffers.** Double (triple when needed) buffered `wl_shm` pool,
  frame callbacks for pacing, buffer release tracking, and damage tracking
  so `Present` only uploads what changed.
- **macOS bridge.** `objc_msgSend` has no fixed signature, so calls go through
  `radlib-go/sys/ffi`'s frame-based trampoline. AppKit must run on the main
  thread; `window.NewApp` locks the calling goroutine to the main OS thread
  on darwin and documents that it must be called from `main`.
- **Module access.** Both repos are private. Building outside this setup
  needs `GOPRIVATE=git.radon.win` and git credentials for git.radon.win.

## Roadmap

Each phase ends with tests passing and a working example where a display is
involved.

### Phase 0: layout and plan (done)
- Move general-purpose code to radlib-go (`ffi`, `memfd`).
- Move the Wayland client to `platform/wayland`.
- This plan; package stubs for `window`, `gfx`, `text`, `platform/darwin`.

### Phase 1: `gfx` core (headless, fully testable) (done)
- `Color`, `Rect`, `Point`, `Affine`; `Surface` with `Clear`, `FillRect`,
  `Fill`, `Stroke`, `DrawImage`; clip stack and transform.
- Path building: lines, quadratic and cubic Béziers, arcs, ellipses, rounded
  rectangles; flattening with a tolerance in device pixels.
- Anti-aliased scanline rasterizer with non-zero and even-odd rules.
- Stroker: miter, round and bevel joins; butt, round and square caps.
- Image blitting: copy, source-over, scaled and transformed with bilinear
  filtering.
- `Canvas` interface implemented by `*Surface`.

### Phase 2: Wayland input and output (done, except the binding generator)
- `wl_seat`, `wl_pointer` (enter, leave, motion, button, axis, frame),
  `wl_keyboard` (keymap fd, enter, leave, key, modifiers, repeat info).
- `xkb` keymap parser: keycodes, types, symbols, compat enough for
  modifiers and levels (done, moved from RadTerm, with `xkb/compose`);
  key repeat in the window layer.
- `wl_output` scale and `preferred_buffer_scale`, then
  `wp_fractional_scale_v1` and `wp_viewporter`.
- `xdg-decoration` for server-side decorations where offered.
- Binding generator over the protocol XML if the hand-written bindings
  start to sprawl.

### Phase 3: `window` on Wayland (done)
- `App`, `Window`, `Options`, events (`KeyEvent`, `TextEvent`,
  `PointerEvent`, `ButtonEvent`, `ScrollEvent`, `ResizeEvent`,
  `ScaleEvent`, `CloseEvent`, `FocusEvent`).
- Framebuffer living directly in shm (up to three buffers), `Present`
  paced by frame callbacks so `Poll` sleeps until the next frame is due.
- Integer and fractional scale (fractional-scale-v1 plus viewporter),
  key repeat, server-side decorations where offered, cursor-shape-v1 with
  a drawn fallback arrow.
- `examples/demo` matches the API sketch above.

### Phase 3b: client-side decorations (done)
- Server-side decorations are requested through xdg-decoration (KDE,
  wlroots). Where they are unavailable or refused (GNOME, Weston) the
  window draws its own: title bar with close, maximize and minimize,
  drag to move, double-click to maximize, right-click window menu,
  resize borders with matching cursors, and a soft shadow. Decorations
  share the app's shm buffer; the app's framebuffer is a view of the
  content area only.
- Title text comes from `text` with the system UI font (bold), centred
  and truncated with an ellipsis before the buttons.
- Damage regions from the app (`Window.PresentDamage`,
  `Window.FramebufferAge`): done in round 2, see below.

### Phase 4: macOS (working; first run on a Mac 2026-12-08)
- `platform/darwin`: objc runtime bridge over `radlib-go/sys/ffi`
  (`objc_msgSend` with struct arguments and returns, autorelease pools,
  cached classes and selectors), IOSurface, and `UCKeyTranslate`.
- `window` backend: callback-free, since `sys/ffi` can't call into Go.
  It polls `nextEventMatchingMask`, points the close button and the Quit
  and Close menu items at an `NSMutableArray` (action `addObject:`),
  shows frames as IOSurface layer contents, paces frames with a timer,
  and wakes the loop for `App.Post` with an application-defined event.
  Clipboard through `NSPasteboard`; appearance from `NSUserDefaults`
  (re-read when the key window changes); file dialogs with
  `NSOpenPanel`/`NSSavePanel` run modally.
- Callbacks without cgo: radlib-go's `ffi.Stub` is an assembly IMP that
  answers each selector from a reply table and records calls (retaining
  or copying object arguments). `darwin.DefineClass` makes the content
  view class `RaduiContentView` from it, adopting NSTextInputClient,
  NSDraggingDestination and NSDraggingSource.
- IME (`window/ime_darwin.go`): key presses go through
  `-[NSTextInputContext handleEvent:]` while a text field has focus;
  recorded `setMarkedText:`/`insertText:`/`unmarkText` become IMEEvents
  (composition) or TextEvents (plain typing). Text arguments are copied,
  since input methods reuse their NSMutableString. The caret rectangle is
  set as the `firstRectForCharacterRange:` reply. An Edit menu holds
  Emoji & Symbols (Ctrl-Cmd-Space). Checked by hand 2026-12-08: typing,
  Option-E E, the Character Viewer.
- Drag and drop (`window/dnd_darwin.go`): enter/update/exit/perform are
  recorded and become DropEvents; `AcceptDrop` changes the reply the next
  `draggingUpdated:` gets (`wantsPeriodicDraggingUpdates` keeps them
  coming). Pasteboard types map to MIME through UTType; file URLs become
  `text/uri-list` (Finder's file reference URLs resolved to paths with
  `filePathURL`). `StartDrag` begins an NSDraggingSession from the last
  mouse-down or drag event. Checked by hand 2026-12-08: text from Notes
  and Safari, files from Finder.
- Recorded calls wake the loop: `ffi.SetStubNotify` makes the stub post
  the backend's application-defined event, since AppKit calls the view
  inside `nextEventMatchingMask`, which keeps waiting afterwards.
  `RADUI_COCOA_DEBUG=1` prints every recorded call.
- Not yet: accessibility (NSAccessibility), xdg-foreign-style dialog
  parents.

### Phase 5: `text` (done)
- `radlib-go/font/sfnt`: TTF/OTF/TTC parsing: glyf and CFF outlines,
  cmap 0/4/6/12/13, metrics, GPOS pair kerning with legacy `kern`
  fallback, names, and `ReadInfo` for cheap scanning. Checked against
  fontTools/HarfBuzz goldens and fuzzed.
- `radlib-go/font/sysfont`: scans the platform font directories and
  matches family lists by weight and slant.
- `gfx`: `Mask`, `RasterizeMask` and `Canvas.DrawMask` for cached glyphs.
- `text`: `Font`, `Face` with per-grapheme font fallback, shaping (cmap
  plus kerning, bracket mirroring), `Layout` with UAX #14 wrapping,
  UAX #9 bidi reordering, alignment, ellipsis truncation, caret and hit
  testing, and a `Renderer` with an LRU glyph cache at 1/4 px subpixel
  offsets (outline fill fallback under rotation). `SystemFonts` loads
  the default UI font plus fallbacks. Kerned advances match hb-shape.

## Round 2 status (2026-12-07)

Done and on main, each with tests:

- **Text:** one shaping pass per line break (`text/measure.go`), about 3x
  faster layout; per-font metric caches.
- **Wayland:** pointer leave during a drag synthesizes the button
  releases first; keys still down are released before focus loss.
  Clipboard and primary selection (both directions), drag and drop in
  and out, IME through text-input-v3 (preedit, commit, delete
  surrounding; password fields send no text), xdg-foreign export for
  dialog parents, `Conn.Wake` for cross-goroutine wakeups.
- **window:** `App.Post` (any goroutine), `AppearanceEvent` (dark mode,
  accent colour, contrast) and native file dialogs
  (`Window.ShowFileDialog`, `FileDialogEvent`) through the XDG desktop
  portal (`radlib-go/sys/portal`) on Linux and AppKit on macOS.
- **widget:** retained tree with flex layout, light/dark themes (and
  `FollowSystem`, on by default, which follows the desktop's scheme and
  accent), grid and form layout, split views, tables (sortable,
  resizable columns over a virtual list), spin boxes, spinners,
  buttons, labels, checkbox, switch, radio, slider, progress,
  text field/area/password (selection, undo, word moves, IME,
  clipboard, primary selection, drop), virtual list, generic tree, tabs,
  menus and menu bar, context menus, dialogs, dropdown, tooltips, scroll
  views, images, timers and animations. `Root.ShowFileDialog`,
  `Root.OnEvent` for the app's own posted events.
- **Accessibility:** package `a11y` (node tree plus an AT-SPI adapter
  over radlib-go `sys/dbus`): Accessible, Component, Action, Value,
  Text, EditableText and Application interfaces, change events
  (focus, states, names, children, text, caret, value, window
  activation), and requests back to the widgets. Every widget describes
  itself; menus, tabs and list rows are virtual nodes. `widget.Run`
  connects in the background and builds trees only while an assistive
  technology listens (`org.a11y.Status`, or any query; `RADUI_A11Y=1`
  forces it). Checked with pyatspi against the real at-spi2 registry.
  Text fields and areas publish their laid-out lines (`a11y.TextLine`:
  byte range, bounds, caret x per offset), so character and range
  extents, offset at point and line boundaries follow soft wraps,
  ligatures and clusters. Password fields publish none.
- **Damage-region rendering:** each wl_shm buffer remembers when it
  was last shown, so `Window.FramebufferAge` reports EGL-style buffer
  age; `Window.PresentDamage` sends `damage_buffer` for the changed part
  only (decorations are redrawn only when their state changes). The
  root keeps the damage of the last three frames, repaints the union
  the buffer lacks (aligned out to device pixels, clipped and cleared),
  and presents with damage. Relayouts no longer repaint everything:
  `SetRect` damages old and new areas and `Relayout` damages the
  widget that asked. Hover repaints only `HoverPainter` widgets.
  Measured on the damage test: about 90% of frames are partial. Damage
  is a list of up to eight rectangles (`widget/region.go`), presented
  with one `damage_buffer` each, so far-apart changes repaint apart.
  Scrolling copies pixels (`widget/scrollblit.go`): scroll views, lists
  and text areas name the part that moves rigidly, the root copies it
  from `Window.PreviousFrame` (or in place at buffer age 1) and paints
  the exposed strip; older buffers are brought up to date by copying
  from the last frame instead of repainting.
- **gfx paints and clips:** linear, two-circle radial and conic
  gradients (pad, repeat, reflect; premultiplied or canvas-style
  interpolation), image patterns, stroke dashes with the canvas's
  rules, and anti-aliased path clips (`ClipPath`) that every drawing
  call respects. Gradients match cairo goldens within two levels.
- **gfx compositing:** global alpha, all 26 canvas/CSS blend modes
  (unbounded ones clear the clip as the canvas does), `SaveLayer` for
  group opacity and blending, Gaussian `Blur`, `BlurMask` and
  `DrawShadow`. Widget shadows are real blurred masks, cached by size;
  the damage overflow margin grew to 32 for them.
- **Colour emoji:** COLR v0/v1, sbix and CBDT through radlib-go
  `font/color`, painted with `gfx` and cached per size; emoji-style
  clusters pick colour fonts. Matches `hb-view` (testdata/color.sh).
- **Incremental accessibility:** widgets cache what they described;
  `AccessTree` re-asks only invalidated ones and returns `Tree.Prev`,
  `Changed` and `Removed`, which the AT-SPI adapter uses to patch its
  parent links and diff only changed nodes. `TestAccessIncremental`
  checks 300 random changes against full builds.
- **Blurred scrim:** `Theme.ScrimBlur` blurs the window behind modal
  dialogs from a cached backdrop (`TestScrimBlur` checks caching and
  partial repaints).
- **gfx filters:** `Filter` (CSS filter functions plus a colour
  matrix), `SaveFilterLayer` (CSS filter) and `BackdropFilter` (CSS
  backdrop-filter, mirrored edges); blurs from σ 8 run downsampled;
  opt-in ordered dithering for gradients.
- **Window state:** `SetMaximized`, `SetFullscreen`, `Minimize`,
  `State` and `StateEvent` on Wayland (xdg_toplevel) and macOS (zoom,
  full screen, miniaturize). Checked against Weston and sway.
- **Popups:** `Window.NewPopup` (xdg_popup with positioner, grab,
  passive input region, reposition; borderless child NSWindow on macOS
  placed by `window.PlacePopup`), `MoveEvent`, and widget layers that
  open in popups (menus, submenus, dropdown lists, tooltips) with
  their widgets still in the root's tree. Layers take an `Anchor` and
  `Side`. Press, drag and release picks a menu item. The wayland
  package now drops events for objects the client destroyed.
- **Shaping:** `text` shapes with radlib-go `font/shape`: runs split by
  font and script (`shape.ScriptOf`), context across font changes,
  carets at each cluster's leading edge and split evenly inside
  ligatures. Matches HarfBuzz on `testdata/shape.json`.
- **Testing:** `internal/wltest` drives sway headless with a virtual
  pointer, a fake input method and wlr-screencopy; e2e tests run with
  `RADUI_E2E=1`.
  The desktop e2e test runs a fake portal on a private dbus-daemon.

Test setup is in the project notes: headless Weston for
`go test ./...`, headless sway with `RADUI_E2E=1` for the e2e tests,
`RADUI_PYATSPI=/usr/bin/python3.12` for the real AT-SPI check.

## Next

Round 3 (resumed 2026-12-08 04:30 UTC). Two threads work on radui: the
cloud thread does widgets, then a small real app on both libraries,
then the GPU renderer; a thread on Josh's Mac owns the darwin backend
(items 1 and 2). Pull before each push.

Widgets (cloud thread), in order:
- [x] Per-widget themes (`SetTheme`, `SetThemeFunc`), `ThemeChanger` /
  `Attacher`, layer `Owner`, `Root.Locale`.
- [x] `Calendar`, `DatePicker`, `Base.ShowPopover`.
- [x] `ColorPicker`, `ColorButton` (radlib-go `image/colorspace`).
- [x] `text.LayoutRich`, `RichText`, theme italics.
- [x] Markdown view on radlib-go `doc/markdown`: `DocView` (Blocks,
  hooks, source mapping), `MarkdownBlocks`, `MarkdownView` (task boxes
  edit the source). Footnote references are superscript (v1.2.0,
  #29); raw HTML shows as code.
- [x] Reorderable lists (`List.Reorderable`, `OnMove`, `MoveRows`).
- [x] Common widgets for the notes app: `widget/icon` (43 line icons),
  `Icon` type, `NewIconButton`, `Toolbar`, `StatusBar`, `SearchField`,
  `Root.ShowToast`, `Expander`, `IconView`, `MenuItem.Icon`,
  `Layer.Place` and `Layer.Overlay`.
- [x] A small real app on radui-go and radlib-go: `apps/notes`, the
  Markdown notes app (wrapped up 2026-12-08). First version done (tree, search, editor and live
  preview, autosave, trash with undo, file watching, TOML settings,
  single instance, tray, notifications, `.app` bundle via
  `apps/notes/pack`), then tabs, fts search, a shortcuts dialog and
  editor/preview scroll sync, Markdown highlighting (widget/syntax over
  text/highlight and its bundled grammars), PDF export (widget/pdfexport
  on doc/pdf's writer) and spell checking (widget/spellcheck over
  text/spell, layered with highlighting by CombineStylers; syntax
  HasScope tells it to skip code and links), then AppImages and a
  Flatpak manifest from apps/notes/pack (radlib app/pack) and README
  screenshots drawn by its tests. radlib
  text/buffer is not used by TextArea: laying text out a paragraph at a
  time made typing in an 88 KB note 178 ms to 7.6 ms with plain string
  storage, and the string API (OnChange, Text) would copy the buffer out
  on every keystroke anyway. text/buffer fits a later code editor widget
  (huge files, multiple cursors, background work on snapshots); the
  syntax Highlighter already keeps a text/buffer copy for
  text/highlight's incremental Highlighter.
  Library fixes the app drove: Root.Post, Replace, Tree.Icon/SelectNode,
  Root.Prompt, dialog focus return, gfx pointer paints, DocView block
  reuse (preview of an 88 KB note 146 ms to 18 ms per keystroke),
  paragraph layout in editors, TabBar, ScrollView/TextArea OnScroll,
  TextArea ScrollTo/TextRect/TextAt, DocView SourceBlock/BlockAt,
  TextStyler (SetStyler, Restyle, TextStyle.Wavy), widget/syntax,
  Root.OnThemeChange, gfx/pdfcanvas, widget/pdfexport, Root.PaintContent,
  text.GlyphDrawer, gfx.Path.Walk/Clone, RichText.Links/LineBreaks,
  ScrollView leaving Ctrl+Page Down to the app, Tree.RowLabel (Tree.Label
  hid Base.Label; deprecated) with Base.SetLabel, CombineStylers,
  TextResetter, EditMenu, widget/spellcheck, syntax ScopesAt/HasScope,
  Flex measuring growing children against what fixed siblings leave (a
  long note pushed the status bar off-screen), text.Face.TabWidth, and
  in radlib app/pack no empty screenshots/releases tags.

### Notes app: known snags

- Never run on macOS (test Mac offline): the .app is built but untested.
  sys/tray needs tray.Poll on macOS; widget.Run does not call it (and
  will not, radlib-go #189): apps/notes polls from a Root.After timer
  every 100 ms on macOS (#109, merged 2026-12-13, not run on a Mac).
- The Flatpak has not been built for real: the cloud sandbox cannot
  reach dl.flathub.org. The manifest parses (flatpak-builder
  --show-manifest), and its desktop entry and metainfo validate. Inside
  Flatpak, spelling dictionaries come from the runtime (likely only
  en_US). The x86_64 AppImage runs (FUSE mount and extract-and-run,
  under headless Weston); the aarch64 one is built, not run.
- Tabs after other text advance by TabWidth spaces instead of snapping
  to tab stops; leading tabs (indentation) line up.
- `[[Wiki links]]` are not Markdown and show as typed (footnote
  references are superscript since v1.2.0, #29); raw HTML shows as
  code.
- Search snippets run a heading into the next paragraph (fts.Snippet
  joins lines with spaces).
- The editor context menu (spelling fixes, Cut/Copy/Paste) is tested
  offscreen only; right-click in a real Wayland session not checked.
- Not built (niche for now): WebSocket sync, image paste, link
  autocompletion, :shortcode: emoji.
Polish (step 4, cloud thread):
- [x] Design tokens: `Tokens` (accent, neutral tint, status colours,
  contrast, font size, heading ratio, unit, radius, density) →
  `Theme.WithTokens`; palettes for both schemes derived in OKLCH from
  the built-in ones (zero Tokens = exactly the old look); `WithScheme`
  and desktop following keep the tokens (the desktop accent replaces the
  app's while reported, then the app's comes back). Type scale
  (`Theme.Type`, `TypeRole`, `Theme.Font/TypeSize`, `Label.Role`) used by
  headings, table headers, tooltips, status bars, DocView headings.
  Palette gained Warning and Success.
- [x] Widget gallery covers every widget: new More tab (inline calendar
  and colour picker, Image, Stack, TabBar, popovers, Prompt, custom
  Dialog, syntax-highlighted code) and a Theme tab that edits the tokens
  live, shows the palette and type scale, and copies the tokens as Go.
- [x] gfx moved to radlib-go image/gfx (radlib 7471be8). radui's gfx is
  now generated aliases (gfx/alias.go from gfx/internal/genalias; run
  go generate in gfx after a radlib bump, TestAliasCurrent catches a
  stale file). Tests, goldens and fuzzing live in radlib.
- [x] Theme files: gfx.Color reads and writes CSS hex text (radlib
  a88c873: ParseColor, MarshalText/UnmarshalText, String); Tokens have
  snake_case json/toml tags with omitzero; Root.KeepAccent keeps an app
  or user accent over the desktop's (and a theme the app sets while the
  desktop accent is applied is no longer reverted when it goes away).
  Notes app: [look] table in settings.toml. Gallery: Copy as TOML.
- [x] API style guide: API.md (same file in radlib-go), written from
  what the best packages already do.
- [x] radui sweep against API.md (2026-12-08): every exported
  identifier has a doc comment (about 200 added: interface methods,
  const groups, gfx.Point, pdfcanvas); capabilities the root checked
  with anonymous interfaces are now named optional interfaces
  (ChildOffsetter, Overflower, OverPainter, HitTester, Interceptor,
  Cursorer; same method sets, nothing changes for implementers);
  Examples for gfx, gfx/pdfcanvas, window and text; compose errors
  carry the package prefix; read-only package values and the
  Root/Theme/Window concurrency and zero-value rules are documented.
- Open API notes (not cheap, or would break callers):
  - `Label.FontSize` uses negative values as multiples of the body size
    (a sentinel the guide avoids). Kept for compatibility; `Label.Role`
    and the type scale are the way to size labels now.
  - Exported package values that are really constants (`LightPalette`,
    `DarkPalette`, `Inf`, `gfx.Identity`, `gfx.Transparent`,
    `icon.All`) are mutable vars; documented as read-only. radui's
    gfx.Identity and gfx.Transparent are copies of radlib's.
  - No Examples yet in a11y, platform/wayland, platform/darwin and
    xkb/compose (low level, used through window and widget).
  - Wayland bindings keep protocol request names (`Seat.GetPointer`);
    API.md allows this.
  - gfx/pdfcanvas ignores blend modes and backdrop filters (documented;
    PDF has blend modes, so this could be added if wanted).
- [ ] Docs pass with the reviewer, v0.1 tag.
- [x] Docs check for v0.1: every package has a doc, every export a doc
  comment, and every public package a runnable Example (a11y, wayland,
  darwin and compose added; gfx has a small one, its full set lives in
  radlib image/gfx).
- [x] Released 2026-12-08: radui-go v0.1.0 (240cd8e) with radlib-go
  v0.2.0. Notes and the reusable tag script: project files
  release/v0.1-notes.md and release/tag-v0.1.sh.
- Stopped here 2026-12-08 7:40 AM CST (Josh low on usage); nothing in
  progress. Pick up with the item below.
- [ ] GPU renderer: **reopened 2026-12-08 for the browser (niton).** Josh:
  "GPU rendering all the way baby." GPU is the product renderer, Metal on
  macOS and Vulkan on Linux, Windows later, behind a display-list interface;
  CPU only as a headless test oracle. API sketch and independent review
  before code. See radlib-go PLAN.md "Browser readiness".

Mac thread:

0. (Logged 2026-12-08; updated 2026-12-13.) sys/tray on macOS runs its
   callbacks from tray.Poll, which must be called on the main thread.
   radui does not call it and widget.Run will not (decided 2026-12-13,
   radlib-go #189, DECISIONS.md): an app calls it from a repeating
   Root.After timer, whose callbacks run on the UI goroutine (the main
   thread on macOS). apps/notes does so on macOS (#109). Still to check
   on a Mac: the notes app's tray, notifications (needs the .app bundle
   from apps/notes/pack) and single-instance handoff.

1. Accessibility on macOS: written 2026-12-08 (`a11y/nsax_darwin.go`).
   NSAccessibilityElement per exposed node under the content view
   (`Options.Native`, `window.Window.Native`), properties set only when
   they change, one stub subclass per action set (press, increment,
   decrement, show menu) whose recorded calls reach the adapter through
   `darwin.HandleRecorded`/`Dispatch`, focus through a stub
   `accessibilityFocusedUIElement` on RaduiContentView (since issue #7
   implemented by objc_getAssociatedObject, answering per view, so
   each window and Adapter answers its own focus). Active() polls
   VoiceOver/Switch Control, or RADUI_A11Y=1. `RADUI_E2E=1 go test
   ./a11y` passes (roles, values, frames, focus, actions, updates).
   **Pick up here:** Josh runs VoiceOver (Cmd-F5) over examples/widgets
   (paused 2026-12-08 before he tried it). Unverified: whether the AX
   server lists only the stubbed actions (NSAccessibilityElement
   responds to every perform selector itself). Gaps: hit testing below
   the top level, no per-line/character text geometry, AT can't set
   values, text or focus. On macOS, widget TestToolbarAndStatusBar and
   TestParaLayoutMatchesLayout fail before and after this work (font
   metrics differ from Linux).
2. macOS notes: the backend, IME and drag and drop work on macOS 27.
   Synthesized events can't drive the open/save panels (their contents
   run in another process), so accepting a panel is a manual check.

### Windows backend (experimental, merged 2026-12-08)

Merged from the feat/windows branch (Mentor II's thread) with radlib-go
`sys/win32` (0f7ad06), both marked Experimental. Builds and vets for
windows amd64, arm64 and 386; never run on real Windows yet. Wine 9 in
the cloud sandbox crashes at `wineboot` ("free(): invalid pointer",
before any of our code runs), so it is not a test option here.

Reviewer notes (2026-12-08 12:15 PM CST, after the merge to main; read
for memory safety and vetted, not run): `go vet ./...` is clean for
windows amd64, 386 and arm64 except apps/notes (radlib `sys/portal` has
no Windows file); `window`, `widget` and the examples build. Fixed
(a69dab8): a Surface kept across a resize or Close aliased freed DIB
memory, it is now emptied; the wayland Example builds only on unix.
Open: the package variable `creating` (and the shared HWND table) breaks
the "no global state" rule if two Apps are created on different threads
at the same moment, pass the handler through CreateWindowEx's lpParam
instead; nothing here has run on real Windows yet (Wine only).

Done: window, message loop with wake and frame pacing, keyboard (VK to
Key, L/R modifiers, held keys released on focus loss), WM_CHAR text with
surrogates, mouse/capture/leave/X buttons/wheel, per-monitor DPI v2 with
WM_DPICHANGED, min/max size, maximize/minimize/fullscreen, cursors,
clipboard, DIB-section present with damage, dark title bar and
appearance/accent from the registry, file dialogs (comdlg32, modal),
`Window.Native` = HWND. Live resize and move (#48, branch
desk/win-live-resize): the windows run on a UI thread of their own
(window/uithread.go) that hands control back and forth with the app's
goroutine, so during Windows' size/move modal loop a timer and WM_SIZE
answer the app's Poll and the app draws from inside the loop; not yet
run on real Windows.

Next, in order:
1. Josh runs `examples/widgets` on real Windows (GOOS=windows go build
   ./examples/widgets) and reports what breaks.
2. Native popups: built on desk/win-popups (issue #49,
   window/popup_windows.go), untested on real Windows; see "Popups"
   below for what was built.
3. IMM32 inline preedit: built on v2-50-windows-ime (issue #50,
   window/ime_windows.go), untested on real Windows; see "IME" below.
4. A Windows stand-in for sys/portal so apps/notes builds.
5. OLE drag and drop: built (issue #52, window/dnd_windows.go),
   untested on real Windows; see "Drag and drop" below. IFileDialog via
   a `sys/com`, UIA later.

Design notes (from the first pass; popups and IME not built yet):
- radlib `sys/win32`: own lazy DLL loader (LoadLibraryExW with
  LOAD_LIBRARY_SEARCH_SYSTEM32, Proc.Call returns an error when a proc
  is missing), typed wrappers for user32/gdi32/kernel32/imm32/dwmapi/
  advapi32 (RegGetValueW helpers), ClipboardText/SetClipboardText,
  NewWndProc over syscall.NewCallback. COM (`sys/com`) comes with file
  dialogs and OLE drag and drop.
- No `platform/windows` in radui: the bindings live in radlib, so the
  backend is `window/win32_windows.go` (+ ime/popup/desktop files);
  `unsupported.go` becomes `!linux && !darwin && !windows`.
- One process-wide window class and one NewCallback wndproc (callbacks
  are never freed), dispatching through an HWND table; windows created
  mid-CreateWindowEx are found by an id passed as lpParam
  (WM_NCCREATE). NewApp does not lock its goroutine to an OS thread; the
  windows live on a UI thread of their own (window/uithread.go).
- wait: PeekMessage/TranslateMessage/DispatchMessage drain, then
  MsgWaitForMultipleObjectsEx(QS_ALLINPUT, MWMO_INPUTAVAILABLE) bounded
  by the timeout and frame timers; wake = PostMessage to a
  message-only (HWND_MESSAGE) window, which also owns the clipboard.
- Present: per-window DIB section (top-down 32bpp, the same premultiplied
  BGRA as gfx.Surface, so Pix aliases the DIB bits), BitBlt of damage
  rects. At a fractional scale the logical size is picked so that
  FramebufferSize always covers the whole client area (logicalSize in
  window/window.go, TestLogicalSize); the framebuffer may be up to one
  logical pixel bigger, and the window clips the excess, so no strip
  along the right or bottom edge goes unpainted. Frame pacing by a timer
  at the monitor refresh (GetDeviceCaps VREFRESH). FramebufferAge 1
  after the first present, 0 after a resize; PreviousFrame is the
  buffer itself.
- DPI: SetProcessDpiAwarenessContext(PER_MONITOR_AWARE_V2);
  scale = GetDpiForWindow/96; WM_DPICHANGED pushes ScaleEvent, then
  applies the suggested rect; WM_GETMINMAXINFO uses
  AdjustWindowRectExForDpi.
- Input: VK codes map to Key (OEM keys through MapVirtualKey
  VK_TO_CHAR), L/R modifiers from scancode + extended bit, Code =
  scancode|extended<<8, keys held at focus loss released. WM_CHAR with
  surrogate pairing becomes TextEvent (control chars dropped).
  WM_SYSKEYDOWN goes to DefWindowProc (Alt+F4) but SC_KEYMENU is
  swallowed (except Alt+Space). Mouse: TrackMouseEvent for leave,
  SetCapture while buttons are held, X buttons, wheel delta/120 lines
  (Precise when not a multiple of 120), wheel coords via ScreenToClient.
- IME (IMM32, built, issue #50; design in the ime_windows.go comment,
  decoding in ime_win.go, tested on every platform): the context is
  detached from window creation and after DisableTextInput, attached
  for a field that is not a password field (imeGate); a hidden system
  caret and the composition window (CFS_POINT) follow the caret,
  re-placed on each EnableTextInput, composition start, focus and DPI
  change; IMR_QUERYCHARPOSITION is answered with the caret in screen
  pixels; a mouse press commits the shown preedit before the press;
  WM_IME_SETCONTEXT clears ISC_SHOWUICOMPOSITIONWINDOW;
  WM_IME_COMPOSITION GCS_RESULTSTR -> Commit, GCS_COMPSTR +
  GCS_CURSORPOS -> Preedit (UTF-16 to byte offsets), not passed to
  DefWindowProc (no duplicate WM_CHAR); candidate window placed with
  ImmSetCandidateWindow CFS_EXCLUDE at the caret.
- Drag and drop (OLE, built, issue #52): OleInitialize on the UI thread
  (an STA; RPC_E_CHANGED_MODE turns DnD off for the App), IDropTarget
  and IDropSource in pure Go (vtables from syscall.NewCallback, objects
  in CoTaskMemAlloc memory holding only the vtable pointer, state and
  reference counts in a Go map keyed by the object). Every window is a
  drop target from WM_CREATE on; CF_HDROP (or a link's
  UniformResourceLocatorW) is offered as text/uri-list and
  CF_UNICODETEXT (or CF_TEXT) as text/plain;charset=utf-8, read in Drop
  up to 64 MiB. DragEnter/DragOver push the DropEvent and, when the app
  waits in Poll, yield to it so AcceptDrop answers this position; the
  effect is copy where allowed, else link for files and links and move
  for text (files are never moved: the app is not told the effect).
  StartDrag fills a shell data object (SHCreateDataObject + SetData)
  with CF_UNICODETEXT, CF_HDROP and UniformResourceLocatorW; DoDragDrop
  runs from pump at the app's next wait, with a timer so the app draws
  during the drag; effects offered: copy for files, copy or link for a
  link, copy or move for text. POINTL by value: one register on amd64
  and arm64, two stack slots on 386 (dnd_cb_*.go).
- Popups (built, issue #49): WS_POPUP + WS_EX_LAYERED|NOACTIVATE|
  TOOLWINDOW (TRANSPARENT when Passive), not TOPMOST, owned by the
  parent window (top-level or popup), UpdateLayeredWindow from the
  same DIB with per-pixel alpha, placed by placeDevice (PlacePopup in
  screen pixels) in the work area of the monitor under the anchor, at
  that monitor's DPI (shcore GetDpiForMonitor). Keyboard stays with the
  top-level (WM_MOUSEACTIVATE MA_NOACTIVATE, as on macOS). Grab popups
  close when their top-level loses activation (WM_ACTIVATE inactive, to
  another app or another window of the app) or on WM_ACTIVATEAPP false
  (a click in another app, the desktop or the task bar; the click is not
  consumed); all popups close when the
  top-level moves, resizes or gets a non-client click. Rejected: a
  WH_MOUSE_LL hook (Windows drops it silently when the app is slow, and
  it sees every click on the desktop) and SetCapture on the popup
  (breaks hover between menu and window and the per-button capture).
- State: SIZE_MAXIMIZED/MINIMIZED from WM_SIZE; fullscreen by switching
  to WS_POPUP over the monitor rect and restoring the saved placement.
- Desktop: appearance from HKCU ...\Themes\Personalize
  AppsUseLightTheme, accent from DWM, refresh on WM_SETTINGCHANGE
  "ImmersiveColorSet"; dark title bar via DWMWA_USE_IMMERSIVE_DARK_MODE.
- Live resize and move: the message pump runs on its own UI thread, so
  the app keeps drawing during the modal move/resize loop (macOS still
  does not). Not yet run on real Windows.

Order: finish sys/win32 (+ struct size tests, Example) -> window
backend (window, loop, input, DPI, clipboard, cursor, present) ->
cross-compile/vet windows amd64+arm64+386 -> run examples/widgets under
Wine + Xvfb for screenshots -> IME, popups, desktop -> file dialogs
(IFileOpenDialog via sys/com), OLE drag and drop, UIA later. apps/notes
also needs a Windows sys/portal stand-in before it builds for Windows.

### Later
- Mirror layouts (rows, forms, tabs) for right-to-left locales: core
  merged (59fe84d); second slice on feat/27-rtl-mirroring (see v1.2.0);
  List/Table/Tree, Slider, Calendar and toasts in the third slice
  (feat/27-rtl-slice3); sign placement by locale is still open on #27.
- Other platforms if wanted.

## Reviewer notes: v0.2.2 (2026-12-08, US Central time)

Reviewed every commit in v0.2.1..main (d178bf0 through the PR #2 merge
3da1952) from the code. Verdict: ready to tag v0.2.2 once the fixes
below (pushed to main) are in; nothing open blocks it. `go test ./...`
passes; skipped for lack of a compositor, D-Bus or opt-in: the
RADUI_E2E Wayland/sway tests (window clipboard, desktop, IME, popup,
state; widget popup and damage), TestPyatspi, TestReadmeShots,
TestIconSheet. `go vet` is clean with CGO_ENABLED=0 for linux
amd64/arm64, darwin/arm64 and windows/amd64; gofmt clean.

Fixed (with tests):
- A disabled MenuBar, or one under a disabled container, still ran its
  shortcuts, though disabled widgets get no other input
  (`widget/shortcut.go` menuShortcut; `TestMenuBarShortcutDisabled`).
- apps/notes on macOS: the menu labels said "Ctrl+N" etc. while
  `App.key` uses Command there. Since PR #2 binds labels, Control-E,
  Control-K, Control-B, Control-Q and the rest started running menu
  items on a Mac (Control-E in the editor switched the view, Control-Q
  quit). Labels now go through `platformKeys` (⌘ on macOS, tab cycling
  stays on Control), shared with the shortcuts dialog
  (`TestMenuShortcutsMac`). No change on Linux or Windows.
- Examples for the new API: `Tokens.Clamped`, `MenuBar.Shortcut`,
  `window.ParseKey`. Comment fixes: TextField keyHook runs after
  OnKey; toggle Measure wording.

Checked, no change needed:
- Root.key order is focused chain, Root.OnKey, then menu bars (skipped
  while a modal layer is open), then Tab/Escape. In apps/notes every
  menu shortcut is also handled by `App.key`, which returns true, so
  nothing fires twice on any platform; Ctrl+E still cycles views (the
  menu item's "split" action never runs from the key, as before),
  Ctrl+Tab still cycles tabs. An open menu popup takes every key, so
  shortcuts don't fire through it.
- SearchField: Escape and Enter now reach TextField.OnKey first and run
  once; Escape on an empty field still bubbles to dismiss a layer.
- Editor context-menu labels from `shortcutLabel` ("⌘Z", "⌘Shift+Z")
  parse to ModSuper, which the Cocoa backend sends for Command. They
  only display; context menus don't bind.
- Tokens.Clamped: limits are sane (font 6..96, unit <= 32, radius
  <= 64, type ratio (1, 3], contrast 0..1, density -1..1). Only values
  outside those change; contrast and density were already clamped,
  non-positive and NaN sizes already meant default. Infinite values
  used to reach the theme and now mean default. The notes settings keep
  font size in 8..40.
- f1c8fd1 doc comments match the code; TestExportedFuncsDocumented
  checks funcs and methods only (not types, consts or vars), as named.

Open (report only):
- MentorSoft and other apps: a MenuItem.Shortcut that used to be
  display-only now binds. Where the app's Root.OnKey handles the same
  key but returns false, the item now runs too; where labels say
  "Ctrl+" but the handler uses ModCommand, macOS gets Control bindings
  (as notes did). Worth a line in the release notes.
- (Closed 2026-12-08) "Ctrl++" / "Ctrl+Plus" now also match Ctrl+Shift+=
  and the keypad plus, with exactly the label's other modifiers
  (`widget.matchShortcut`; "Ctrl+=" and "Ctrl+KP+" still bind one key).
  `window.ParseKey` takes "Page Down", "Num Lock", "Print Screen", "KP+",
  "Num+", "Numpad 5" and the like, and still gives ParseKey(k.String()) ==
  k for every key (`TestParseKeyAll`, `TestMatchShortcutPlus`).
- (Closed 2026-12-08, **needs a Mac run**) apps/notes on macOS: new
  `window.Options.HandleCloseKey`; with it, Command-W reaches the app as
  a KeyEvent instead of the native Window > Close item
  (`window/cocoa_darwin.go` handle, `cocoaWindow.ownCloseKey`), and notes
  sets it, so Command-W runs closeTab (it does nothing with no tab open,
  as before; it never closed the window on other platforms either).
  Command-Q still quits. Builds and vets for darwin/arm64 and amd64 only;
  to check on a Mac: Command-W closes the tab, not the window; Shift-,
  Option-Command-W keep the menu behaviour; Close in the Window menu
  still closes by mouse; Command-Q quits.
- apps/notes: `look != base.Tokens()` (`apps/notes/app.go:309`)
  compares raw settings with clamped tokens, so an out-of-range look in
  the settings file makes every applySettings call SetTheme again.
  Harmless churn.

## Reviewer notes: step 1 complete (2026-12-08 4:05 AM CST)

Reviewed through c6a15c2: apps/notes, TabBar, paragraph layout in
editors, TextStyler, widget/syntax, widget/spellcheck, widget/pdfexport,
gfx/pdfcanvas, DocView block reuse, Root.Post/Prompt. Vet (linux,
darwin), tests, docs. Tree.Label was deprecated, not removed, so no
caller breaks.

Fixed by the reviewer:
- apps/notes: a link in a note was handed to xdg-open/open whatever its
  scheme (file:, other programs' URL schemes, or text starting with "-"
  that open(1) reads as an option). Only http, https and mailto leave
  the app now.
- gfx/pdfcanvas: doc comments on the Canvas methods; SetBlendMode and
  BackdropFilter are documented as doing nothing.
- radlib-go pin moved to bbae55c (highlighter memory fix: a JSON code
  block of 16 000 open brackets took over 7 GB).

Open:
- Code blocks in the preview are highlighted on the UI thread. With
  radlib's current speed a 1500 line TypeScript block takes 4.5 s each
  time that block changes, and styling every line of a 3600 line note
  takes 4.6 s. Needs the radlib speed-up, and a size cap or background
  highlighting in syntax.CodeBlocks meanwhile.
- apps/notes builds for windows since 2026-12-08 (was: sys/portal has no windows
  file). Windows is out of scope for now; noted only.
- (Closed 2026-12-08: gfx/pdfcanvas has an Example; the undocumented
  widget methods now have doc comments and a test guards them.)

## Reviewer notes: step-1 milestone (2026-12-08 2:25 AM CST)

Reviewed through 138dbbf (per-widget themes aside): icons, Toolbar,
StatusBar, SearchField, toasts, Expander, IconView, DocView,
MarkdownView. Vet on six targets and tests pass; APIs are documented
and composable (hooks for images, highlighting, custom blocks).

Fixed by the reviewer: setting MarkdownView.OnTask replaced the
internal handler that edits the source, so ticking a box no longer
reached OnEdit; the edit now runs on its own hook. radlib-go pin moved
to d6bb573, which fixes a Markdown input that took 93 s to parse.

Open for the notes app:
- SetMarkdown rebuilds every widget: about 50 microseconds per
  paragraph here, so an 88 KB note (4000 paragraphs) costs about 200 ms
  per update and 900 KB about 3 s. A live preview needs a debounce at
  least; reusing widgets for unchanged blocks (Source ranges make the
  diff cheap) is the real fix.
- (Closed 2026-12-08: the missing widget doc comments were added.)

## Reviewer notes (round 2, stopped 2026-12-08 00:17 UTC)

Checked on everything up to this commit: build, vet (amd64, 386, darwin),
full tests, no cgo, no external deps, builds against the pinned radlib-go
with GOWORK=off. Still to review:
- widget, a11y, IME, clipboard/drag and drop, popups, damage-region and
  the gfx filter/blur code have only had build, vet and test runs; no
  close read yet.
- platform/darwin: run on a Mac 2026-12-08, all e2e tests pass.

## Reviewer notes: platform/darwin objc copies (2026-12-08, 9:40 PM CST, branch fix/objc-copies)

Follow-up to the radlib-go au/sys-ffi-objc audit: platform/darwin keeps its own copies of radlib's sys/objc String, PoolPush and PoolPop, with the same two bugs. Both fixes are darwin-only at run time; the logic is in untagged files so it is tested on Linux.

Findings and fixes:
- High: `darwin.String` (platform/darwin/objc_darwin.go:310) returned nil for invalid UTF-8, because initWithBytes:length:encoding: refuses it, and AppKit then raises NSInvalidArgumentException (setTitle:, accessibility labels, pasteboard), which ends the process. Invalid bytes now become U+FFFD (utf8Bytes in utf8.go). Tests: TestUTF8Bytes (all platforms), TestLiveStringInvalidUTF8 (Mac).
- High: `PoolPush`/`PoolPop` (objc_darwin.go:294, 300) did not lock the goroutine to its thread, so a pool pushed on one thread could be popped on another. PoolPush now locks and PoolPop unlocks; the lock is undone when the push panics, and PoolPop unlocks in a defer (lockedPush/lockedPop in pool.go). Tests: TestLockedPushPinsThread and TestLockedPushPopUnlock (Linux, using gettid and a blocking nanosleep to make an unlocked goroutine move), TestLivePoolStaysOnItsThread (Mac).

Could radui call radlib instead? Yes: radlib v0.3.1 already has sys/objc String, PoolPush and PoolPop with the same uintptr ID, so these could become thin wrappers (with objc.Load in darwin.Load). The fixes are only on radlib's au/sys-ffi-objc, so that needs a radlib release; the dependency was not changed here.

Open items:
- Callers in window/cocoa_darwin.go (wait loop, setTitle) pop without defer; a panic there skips the pop and the unlock. On the main thread that changes nothing (it is locked by init), and nothing recovers such a panic today.
- Mac run: `CGO_ENABLED=0 go test -count=1 -run 'Live|Locked|UTF8' ./platform/darwin`, then the window and a11y tests, on arm64 and amd64.
- Behaviour an app may notice: text with invalid UTF-8 now shows U+FFFD instead of crashing; goroutines are locked to their thread while a pool is open.

## Reviewer notes: documentation gate backfill (2026-12-09, 10:25 AM CST, branch ui/widget-godoc)

Pass over every radui-go package against gate items 1-3 and 7, list in the audit file doc-gate-radui.md (kept by the foreman). Comment-only changes plus one new example file; no code lines changed. Every added claim was read against the code (error paths, clamping, ownership).

Checked and fixed:
- `widget`: Frame (what its error is), NewTheme (error only without a regular UI font), Root.Push/Pop/SetContent/Host/Theme/Content, Base.SetChildren/Add/Insert/Remove (reparenting, index clamping), Tabs/TabBar Title/Insert/SetTitle (panics and clamping), List.ScrollToRow/ChildOffset, ScrollView.Offset/ScrollTo (whole pixels, clamped), Dropdown.Selected, Constraints.Clamp/Loosen, Mix.
- `window`: NewWindow, Present, PresentDamage, NewPopup (errors, ErrNoPopups, closed windows, the framebuffer lifetime).
- `text`: Parse, ParseCollection, Open, SystemFonts, Catalog and its UI/UIItalic/Monospace (errors, what is shared, goroutines).
- `a11y`: Open on Linux, macOS and other systems (errors wrap ErrUnsupported), Adapter concurrency, Remove, Close, the stub methods.
- `platform/wayland`: package doc now says when not to use it, has a quick start, the object model, errors and concurrency; Dial, NewConn, Dispatch, DispatchTimeout, Roundtrip, Close, ProtocolError.
- `platform/wayland/xkb` and `.../compose`: package docs (when to use, quick start), Parse, Lookup, Load, SystemFile, Feed; `xkb.Example` is new (xkb had no Example).
- `platform/darwin`: quick start, when to use, a stale line saying accessibility was missing, DefineClass, AddMethods, SetReply, Load, NewSurface, Lock, Release.
- `gfx/pdfcanvas`: units on Translate, Scale, ClipRect, Clear, FillRect, Stroke, DrawShadow.
- README "Where to start" map (item 7) was already on this branch; kept.

Merge: README conflict with main resolved by keeping the branch's macOS accessibility and Windows wording (both backends exist) plus main's DECISIONS.md link.

Open (still failing the gate):
- `widget`: about 100 one-line docs on setters and accessors (Text, SetText, Count, Paint "(Widget)") rely on the package doc for threading and zero values; not rewritten one by one.
- `gfx`: alias.go is generated from radlib-go's docs, so ParseColor's error text has to be fixed in radlib-go (and `go generate`), not here.
- `platform/wayland`: about 350 protocol bindings have one-line docs; the package doc carries the rules (errors, threading) for them.
- Item 4: no single canonical "UI goroutine" page; widget's Threading section is the nearest, window and a11y restate it.
- `internal/wltest`, `apps/notes`: partial godoc on exports (internal helper and an application).
- darwin-only comments were checked with `GOOS=darwin go vet` and `go doc`, not run on a Mac.
- The a11y package doc's `RADUI_A11Y` text now follows strconv.ParseBool parsing (fix/a11y-env-parse, merged).

## Reviewer notes: GPU renderer API sketch (2026-12-08 9:13 PM CST, branch sketch/gpu-renderer)

Sketch only (`gfx/gpu/DESIGN.md`), for independent review before code.
Recommends one thin HAL over Vulkan and Metal; Vulkan loaded through a
Linux backend of radlib sys/ffi ("fake cgo", prototyped on radlib branch
sketch/displaylist and working against lavapipe here); presentation on
Wayland through linux-dmabuf on our pure-Go client rather than
VK_KHR_wayland_surface (which needs libwayland-client), with a wl_shm
fallback; Metal into the IOSurfaces window already uses; an A8 glyph
coverage atlas; analytic primitives plus a CPU path-mask atlas instead of
stencil-and-cover or compute raster in v1. No code here: the renderer
needs a radlib release with image/gfx/displaylist first. Open questions
for Josh are at the end of the DESIGN.md.

## Builder notes: accessibility audit (2026-12-08, 9:34 PM CST)

Builder notes on branch ui/a11y-audit (not a review). Checked every
widget's Access/AccessRequest (role, name and its source, description,
states, actions, values, text, change events), the AT-SPI tables
(roles, states, interface signatures against at-spi2-core) and the
NSAccessibility mapping (roles, subroles, attributes, actions,
notifications, frame flip, main thread, struct arguments on arm64 and
amd64). The AT-SPI role, state and method tables were all right.

Fixed:
- Requests reached widgets inside a disabled or hidden container
  (Tabs, TabBar, MenuBar, Tree, Expander, links do not check
  themselves). HandleAccess ignores them now
  (TestAccessDisabledIgnoresRequests).
- ColorButton did not invalidate on open and close, so its Expanded
  state went stale with no event; Dropdown never reported its menu as
  open; Dropdown, DatePicker and ColorButton were not Expandable. AT-SPI
  reported "expanded" only with Expandable while the StateChanged event
  went out anyway (TestAccessPopupsExpanded, TestStatesExpanded,
  TestAccessActionsKeepTreeCurrent drives every action of every widget
  and compares the incremental tree with a full build).
- A SpinBox's focused field was a nameless text field and the spin
  button node never had focus: the field is now the spin button (text,
  value, step actions) and SpinBox adds no node (TestAccessFormLabels).
- Form labels now name the widget beside them (unexported
  Base.formLabel); a field's placeholder becomes its description. The
  gallery's "Working" switch and spin boxes were nameless
  (TestAccessFormLabels).
- An icon button's tooltip repeated its name as the description, read
  twice (TestToolbarAndStatusBar updated).
- Toasts were never announced. AT-SPI: RoleAlert maps to notification
  (101, as GTK 4 does) and a new one sends state-changed:showing,
  which Orca should announce (unverified: only a fake-registry test, TestNotificationShowing; Orca was never run). macOS: an alert
  posts AXAnnouncementRequested when it appears or changes
  (TestAXAnnouncement, darwin only).
- macOS: elements now set accessibilityElement YES explicitly
  (TestNSAccessibility checks, RADUI_E2E); an expandable button
  (Expander header) is AXDisclosureTriangle with value 0/1
  (TestAXDisclosureTriangle, darwin only).

Open (proposals need API sketches):
- No labelled-by relation or combo box value: Base.Label on a Dropdown
  or DatePicker replaces the choice in the name. Proposal: a
  `Node.Labels []uint64` relation, or a string value field for combo
  boxes.
- No group position for radio buttons, tabs, list items ("2 of 3"):
  proposal `Node.PosInSet, SetSize int`.
- TabBar close buttons, the SearchField clear button and table cells
  are not exposed; tables have rows only. Image without Label is an
  unnamed image (IconView hides itself instead).
- macOS: AT cannot set values, focus or AXDisclosing (VO-\ on tree
  rows); no AXSelectedChildrenChanged / AXRowExpanded; hit testing
  top level only; AXMenu inside the window may confuse VoiceOver.
- a11y/VOICEOVER_CHECKLIST.md: 85 numbered steps for the first
  VoiceOver run on a Mac.

Follow-up on branch mrg/a11y-audit (2026-12-09, 3:38 PM CST), rebased
on main, for the reviewer's points:
- A SpinBox's SetLabel after the first AccessTree left the spin button
  with the old name and sent no name-change event: SetLabel marks only
  the box and its ancestors, and the name lives on the field's node.
  SpinBox.Access now marks the field for rebuild
  (TestAccessSpinLabelChange).
- A SpinBox with a Label made a group named the same around its spin
  button, so the name was read twice. The box adds no node now; its
  Label (or Form label) names the spin button and its Tooltip describes
  it (TestAccessSpinLabelNoGroup).
- macOS: a spin button's text replaced its numeric AXValue, so
  VoiceOver read an AXIncrementor as text. A node with a Value keeps
  the number as AXValue; the text attributes still describe the field
  (TestAXSpinButtonValue, darwin only; vetted for darwin arm64 and
  amd64, not run on a Mac).
- Known issue: RoleAlert is documented and mapped as a passing message
  (a toast). On AT-SPI it is now the notification role (101), not
  alert (2), so an app that used RoleAlert for a modal alert has it
  read as a notification. There is no separate alert role; adding one
  needs an API sketch.

## Builder notes: hidpi-keys review fixes (2026-12-09, branch mrg/hidpi-keys)

`ui/hidpi-keys` (6fdfb97) was one `[wip]` commit paused at a usage limit.
`mrg/hidpi-keys` merges that exact commit (9024cd2, so 6fdfb97 is an
ancestor of the branch: not a rebased copy) and adds the fixes on top.
`git cherry` cannot match it because it is merged, not re-applied;
`git merge-base --is-ancestor origin/ui/hidpi-keys origin/mrg/hidpi-keys`
is the check before deleting `ui/hidpi-keys`.

What the branch does:
- Fractional-scale buffers. Wayland sizes the whole buffer (content,
  title bar, margins) as the logical surface times the scale, rounded
  once, as fractional-scale-v1 asks, so the compositor does not
  resample the window (bufferLayout in window/wayland_linux.go,
  csd_linux_test.go). Windows picks the logical size so the framebuffer
  always covers the client area (logicalSize, TestLogicalSize).
- Keyboard navigation and focus: Tab skips hidden, disabled and
  zero-size widgets; a RadioGroup is one Tab stop; modal layers take the
  focus from below and Pop gives it back; Escape stops at a modal layer;
  hiding or disabling the focused widget moves the focus up. The rules
  are written once in the widget package doc ("Keyboard focus").
  Tests: widget/keyboard_test.go.
- Scroll offsets are whole device pixels, the end included (the largest
  offset is rounded down, so less than one device pixel of the far edge
  can stay unshown at a fractional scale), and a smooth scroll always
  settles. Tests: TestScrollEndWholeDevicePixels, TestScrollSmoothSettles.

Review fixes on the branch: the window package did not build and
root.go was not gofmt'd (1b4dc9e); scroll end offsets and glides that
never ended (950f822); no test for logicalSize (4bde104); the
TestDamageRepaint note cited a test that does not exist (9413f34);
focus rules only in code (6f70dab); SetDisabled's focus and press
clean-up undocumented and untested (93b0403); the Windows present note
here described edge stretching the code no longer does (b5aeb85).

Relation to TASKS L8 and L9 (main's TASKS.md, not changed here):
- L8 (smooth scroll never ends, widget/scroll.go on main): 950f822
  changes the same glide so each step moves at least one device pixel
  and a step that cannot move stops it; TestScrollSmoothSettles covers
  it. The reviewer should confirm before the lead closes L8 at merge.
- L9 (partial repaint differs from a full one at 1.25/1.5/1.75): fixed
  later on fix/partial-repaint-scale (2026-12-10), see "Partial
  repaints in columns" below.

Not tested on a real machine: KDE at 125% and 150%, Windows, macOS
(TASKS J9, Josh's machines). Tested only with the in-process test host
and the Wayland buffer-layout unit tests on Linux, plus cross-builds.

## Partial repaints in columns (fix/partial-repaint-scale, 2026-12-10)

Cause of TASKS L9, found by drawing the button's round rectangle with
gfx alone under a clip that starts partway across it (the same 73, 87
and 102 pixels as the widget test; the earlier gfx-only attempt cut it
somewhere harmless): radlib image/gfx v0.5.0 rasterizes a shape over
its bounds within the clip (surface.go fillPolys, clip.go ClipPath,
blur.go DrawShadow). Edges left of that box are pinned to its first
column, edges past its right side are split there, and coverage is
summed along each row in float32, so the same pixel can come out one
level apart depending on where the clip cuts the shape (coverage
exactly on a rounding boundary such as 127.5 of 255 is common at
fractional device positions). Rows are independent, so only
horizontal cuts matter. Random regions and random widget changes found
it at scale 1 and 2 as well, and found a second bug: paintTree culled a
container whose rectangle missed the region even when a child's focus
ring (drawn outside the child) was inside it.

Update 2026-12-10 (issue #3): radlib fixed the cause on its main
(image/gfx clip-invariant raster and blur, 281995d; shadows and masks
in unbounded blend modes, eb53714), so stripCanvas, stripAlign and the
column-aligned Frame are gone and radui pins radlib main as a
pseudo-version until v0.5.1 is tagged (issue #4: switch the require
to v0.5.1 before merging). The paintTree culling fix and the
partial-vs-full tests stay; the tests fail against radlib v0.5.0
without stripCanvas and pass against radlib main at scales 1, 1.25,
1.5, 1.75 and 2. The rest of this section is the history of the
workaround.

Workaround first used (now removed): every paint on a Surface went
through stripCanvas (widget/strips.go), which draws each Fill, Stroke,
FillRect (off whole pixels), DrawImage and DrawShadow once per column
of 32 logical pixels it touches, clipped to the column; Frame grows
partial repaints to whole columns. A shape is then rasterized over the
same boxes in full and partial repaints. Glyph masks and whole-pixel
fills are per pixel and pass straight through. paintTree now culls only
beyond overflowMargin. Cost: BenchmarkRootPaint (1440x900, busy window)
went from about 11 to 13.4 ms at scale 1 and 43 to 50 ms at scale 2;
partial repaints grow by under a column on each side.

Not covered: ClipPath is state, not a draw, and cannot be split, so a
repaint edge that cuts a path clip (Checkerboard, colour emoji) can
still differ by a level; DrawShadow's blur also sums down columns over
rows that follow the clip (Painter.Shadow uses cached masks and calls
it only when rotated).

The real fix belongs in radlib: rasterize over the shape's bounds
within the surface (or layer) horizontally, clip rows only, and hand
the painter only the columns inside the clip. A prototype of that
(raster.go render limited to a visible column range; fillPolys and
ClipPath rasterizing the full width) passes radlib's image/gfx tests
and makes every radui repaint test pass with no radui change. Once a
radlib release has it, stripCanvas and stripAlign can go.

## Release notes pending

Additions and behaviour changes on main to fold into the next release notes. Add a line when a merge changes what a caller sees.

For v1.1.0 (folded into the draft `release/v1.1.0-notes.md` on 2026-12-13; API.md asks for visible behaviour changes
to be noted here):

- Linux X11 (#79): `DISPLAY=:N` and `unix:N` never fall back to TCP; use `DISPLAY=localhost:N` for TCP. The abstract
  socket is used only when its peer is the same user or root (a rootful Xorg seen from Flatpak or a user namespace is
  refused there; the file-system socket still works).
- Linux IBus (#80): an IBus daemon running as another user is refused; the input method is then off.
- macOS (#61): the saved input source is restored on leaving a password field only when the window is key and the app
  active.
- text (#78): bitmap colour glyph PNGs over 1024 px a side (was 4096) are refused and draw nothing.
- text (#106): line breaks next to right-to-left text may move by fractions of a pixel (#112).
- Requirement: radui v1.1.0 requires radlib-go v1.1.0 (re-pin go.mod before the tag).

- text (#37), additions: `Font.IsColorGlyph`, `Font.ColorGlyphBounds` and `Font.DrawColorGlyph` paint one colour glyph (COLR v0/v1, sbix/CBDT bitmaps) onto any `gfx.Canvas` at a given em size and pen position, with the foreground colour for palette index 0xFFFF, for apps that rasterize their own glyphs (RadTerm). The Renderer now paints uncached colour glyphs through the same function; its output is unchanged.
