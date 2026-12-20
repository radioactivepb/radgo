# Final 2.0 bug hunt, pass 3, area UI (Fable 5.2 reviewer), report

Date: 2026-12-17. Target: radui-go `v2` at 499a558a, in my own detached worktree (`/root/work/wt-ui3`, removed at the end). go1.26.12, linux/amd64 (386 for one monkey run). Read-only: nothing pushed, no issues filed. The run was cut off once by a usage limit and resumed from `/root/work/UI-notes.md`.

## Verdict

**Changes required** before 2.0: 11 confirmed findings, 6 medium and 5 low. Nine have a repro test that fails at 499a558a; two (macOS) are file:line traces, since no Mac is reachable from here, and should get one check each in the Mac smoke run. No high finding. The six earlier radui fixes (#179 to #184) hold.

| ID | Sev | Labels | Title |
|---|---|---|---|
| UI-1 | medium | bug | window (macOS): releasing the left button while the right is also held releases the right one, and the left stays held for good (trace) |
| UI-2 | medium | bug | window (macOS): App.Post does not wake a waiting Poll (trace) |
| UI-3 | low | bug | widget: Calendar marks no day as selected or today in months whose grid starts on a midnight DST change |
| UI-4 | low | bug | widget: Slider with Max below Min and a Step moves the wrong way on arrow keys |
| UI-5 | low | bug | widget: SpinBox takes typed "nan" as a number (value jumps to Min, OnChange called) |
| UI-6 | medium | bug | widget: Table panics when Columns gets shorter during a column resize or before the next layout |
| UI-7 | low | bug | widget: List.OnMove reports rows that no longer exist when SetCount shrinks the list during a reorder drag |
| UI-8 | medium | bug | widget: SpinBox and RichText ignore PointerCancel (held arrow repeats for ever; text selects with no button down) |
| UI-9 | medium | bug | widget: a captured widget removed from the tree gets no PointerCancel, so drags stay armed |
| UI-10 | medium | bug | apps/notes: unsaved edits are lost when a save fails and another note is opened or the app quits |
| UI-11 | medium | bug | widget: Root.ShowDialog on a dialog already showing leaves a modal layer that can never be closed |

Full bodies (file:line, trigger, impact, suggested fix, repro code, command, failing output) are in `findings/FABLE-3-UI.json`. Repro tests: `repro-tests/radui-go/widget/zz_fable3_ui_test.go` (UI-3 to UI-9, UI-11), `repro-tests/radui-go/apps/notes/zz_fable3_ui_test.go` (UI-10). `repro-tests/radui-go/widget/zz_fable3_ui_monkey_test.go` is the random-event harness of this pass; it passes and is there for reuse (`UI3_SEEDS`, `UI3_FIRST`).

Commands: `go test -count=1 -run TestFable3 ./widget ./apps/notes` (all 11 test functions fail at 499a558a; output in the JSON).

## Findings in short

- **UI-1** `window/cocoa_darwin.go:671-683`. The release loop tries the Control-click clause (`btn == ButtonLeft && h == ButtonRight`) on each held entry before looking for an exact match. With `held = [Left, Right]` a left release removes Right; the real right release then matches nothing. Left is held for good: the Root's capture never ends (the #88 failure, on macOS). Fix: exact match first.
- **UI-2** `window/cocoa_darwin.go:148-189`. `wait` never calls `app.takePosted()`; the wake event is dropped and the exit test at line 183 looks at `app.queue`, which is still empty, so `Poll(-1)` blocks again. Wayland, X11 and Windows call `takePosted` in their wait loops (`wayland_linux.go:224`, `x11_linux.go:346`, `win32_windows.go:268`). Root.Post work, RunWith's context cancel and accessibility requests wait for the next input or timer.
- **UI-3** `widget/calendar.go:254-258`. `firstCell` lands on 01:00 when the top-left day has no midnight (Asia/Beirut, 29 March 2026); all 42 cells keep 01:00 and never `Equal` the 00:00 days of selection, today and cursor.
- **UI-4** `widget/slider.go:194-199`. `keyStep` is negative on a reversed slider without Step and positive with one, so the same key moves the knob in opposite directions; with Step, Right at the Min end does nothing.
- **UI-5** `widget/spin.go:134-150`. `ParseFloat` accepts "nan"; `clampValue` turns NaN into Min. Doc: "Text that is not a number goes back to the value".
- **UI-6** `widget/table.go:320, 356`. `t.drag` and `t.widths` index `t.Columns` unchecked after the app replaced the exported slice. Crash.
- **UI-7** `widget/list.go:120-136, 636-712`. `SetCount` leaves a drag alive; the release calls `OnMove` with a row past `Count()`.
- **UI-8** `widget/spin.go:300-306`, `widget/richtext.go:466-497`. Siblings of #140: only `PointerUp` ends the state. A spin box disabled or hidden from its own `OnChange` while an arrow is held runs to Max and its 60 ms timer never stops.
- **UI-9** `widget/root.go:850-858`. `forget` drops the capture without the `PointerCancel` that `events.go:23` promises for a removed widget. A List put back later moves a row on a plain click; a SpinBox's field can no longer be clicked.
- **UI-10** `apps/notes/app.go:501-508, 407-412, 210, 673-700`. `open`, `quit` and `OnClose` go on after a failed `flush`. Also `saveErr` is never cleared when the text equals the saved text again, so `closeTab` refuses for good.
- **UI-11** `widget/dialog.go:154-167`. A second `ShowDialog(d)` overwrites `d.layer`; the first modal layer can no longer be popped. The window is dead after the dialog closes.

## Suspected or minor (not confirmed as bugs, not in the JSON)

- **widget List:** a right or middle button released during a left reorder drag is taken as the drop when the extra press landed outside the rows (`list.go` PointerUp does not look at the button; TabBar does, `tabbar.go` "Only the button that started the drag ends it"). Needs a three-step pointer sequence; not tested.
- **window (Wayland):** a press on a client-side decoration followed by a release over the content gives the app a release with no press (`wayland_linux.go:949-970`). `widget.Root` ignores it; a raw `window` user sees an unpaired release.
- **internal/x11 selections:** `r.Time < o.time` and `t >= own.time` compare server times without wrap-around (49.7 days of X server uptime). A selection taken just before the wrap is refused to requestors after it.
- **apps/notes chooseFolder:** the tabs of the old folder stay open after the notes folder changes; clicking one says "Cannot open" (or opens a same-named note of the new folder).
- **platform/wayland:** `Pointer` and `Keyboard` dispatch call their callbacks without checking `Decoder.Err` (Touch does check); a truncated event from the compositor reaches the callback with zero fields. The compositor is trusted, so not counted.

## The 17 earlier fixes, radui part (#179 to #184)

Re-ran the pass 1 and 2 repro tests (`TestFableSpinLocaleRoundTrip`, `TestFablePasswordPreeditPaint`, `TestFableDragWordAfterEdit`, `TestFable2ClickEndOfLineIgnorable`, `TestFable2OneLineFieldVTFF`, `TestFable2CaretAtIgnorable`, `TestFable2TruncateOneLine`) and the in-repo `TestMonkeyEditors`/`TestMonkeySink`: all pass at 499a558a. Read the fix diff (`git diff b093a4ae..499a558a`): `shaperDrops` in `text/layout.go` is the same set as radlib `font/shape/ucd.go isDefaultIgnorable` at 7d956050; `preeditDisplay` clamps; `textChanged`/`watch` drop word drags. Siblings looked for: other stale-offset drags (found UI-6, UI-7 in Table and List), other widgets that ignore cancel (UI-8, UI-9).

## Coverage: every package in the area, and how deeply

| Package | Depth |
|---|---|
| `window` cocoa_darwin, ime_darwin, dnd_darwin, menu_darwin, popup/desktop darwin | read fully (first run); UI-1, UI-2 re-traced |
| `window` wayland_linux, csd, popup_linux, dnd_linux, clipboard_linux, ime_linux | read fully |
| `window` x11_linux, x11popup, x11input, x11dnd, x11ime (from line 150), x11monitor (part) | read; x11monitor skimmed |
| `window` win32_windows, uithread, winapp, com/keys/desktop windows | read fully |
| `window` window.go, desktop*.go | read fully |
| `platform/darwin` | read fully |
| `platform/wayland` | conn.go Wake/Close and input.go read this pass; conn, wire read in pass 2; data.go, xdg.go, ext.go, output.go, popup.go, textinput.go, shmimage skimmed or not read |
| `platform/wayland/xkb`, `xkb/compose` | not read this pass (fuzzed in passes 2 and earlier) |
| `platform/wayland/staging` | not read |
| `internal/x11` | selection.go lines 330-800 read; conn.go Wake/Close read; proto, proto_popup, randr, xinput, xdnd, auth, display not read this pass (fuzz targets exist) |
| `internal/ibus` | client.go read (most); address.go, text.go not read |
| `internal/peercred`, `testfont`, `testutil`, `wltest`, `x11test`, `ibustest`, `docgen` | not read (test support) |
| `a11y` | atspi_linux.go and nsax_darwin.go read fully; a11y.go, focus.go, nsaxactions.go not read; uia*.go not read (Windows accessibility is not wired up, issue #51) |
| `text` | rich.go read fully; layout.go fix diff read; color.go, face.go, measure.go, render.go, system.go not read this pass (fuzzed and property-tested in pass 2) |
| `gfx` | alias.go (generated aliases) not read; `gfx/pdfcanvas` read fully (first run) |
| `widget` | read fully: tabbar, list, slider (with ProgressBar), spin, tabs, split, commandpalette, calendar (core), datepicker, dialog, accessconn, table events, spinfmt diff, editor diff. Read in part: root.go (layers, focus, forget/hidden, timers, button dispatch, lines 1-620, 846-960, 1081-1270, 2017-2135), htmlblocks.go (to line 400), menu.go (layout and scroll), richtext events, codeeditor/editor/scroll/search timers. Tested only (random events, 650 seeds x 500 steps in the first run, 60 more on 386 this run; plus probes): docview, markdown, tree, colorpicker, popover, toast, grid, flex, toggle, button, expander, nativemenu, access.go, textinput, codeeditor, codelong, codefind, styler, paralayout, painter, scroll |
| `widget/pdfexport` | read fully (first run) |
| `widget/spellcheck`, `widget/syntax`, `widget/icon`, `widget/internal/icons` | not read |
| `apps/notes` | app.go and store.go read fully; main.go, settings.go, export.go, helpers.go, search.go, spell.go, syntax.go, fileurl.go, openurl not read |
| `examples/*` | not read |

Not done: `-race` runs (pass 2 ran them on window, platform, internal, a11y, text), new fuzzing (the existing targets were run in pass 2), RADUI_E2E tests under Xvfb or a compositor.

## Handoff

- **Status:** Done (with the gaps listed above).
- **Role and task:** engineer-reviewer and security auditor, Claude Fable 5.2; final pre-2.0 bug hunt, area UI (radui-go v2 499a558a).
- **Result:** 11 confirmed findings (6 medium, 5 low); fixes #179 to #184 hold.
- **Evidence:** `go test -count=1 -run TestFable3 ./widget ./apps/notes` fails in 11 test functions at 499a558a (output in the JSON); `TestFable3UIMonkey` passes (amd64 650 seeds, 386 60 seeds); earlier repro tests pass. Linux container only; macOS and Windows code by reading.
- **Not done or not verified:** UI-1 and UI-2 are traces, not run on a Mac. Packages marked "not read" in the table.
- **Risks and open questions:** the fix for UI-9 sends an event to a widget that is leaving the tree; handlers must not assume a Root (List and TabBar call `l.Root()`-guarded code, SpinBox `stopRepeat` is safe). UI-10 needs a decision on what quitting does when a note cannot be saved (ask, or keep the window open).
- **Next:** engineer-senior fixes UI-1 to UI-11 with the repro tests as regression tests; Josh's Mac smoke adds two checks (UI-1: hold left, click right, release left, then click elsewhere; UI-2: a background `Root.Post` updates the window while the mouse is still).
