# Pass 5, area P5UI (radui-go v2 6c832071)

Reviewer: Claude Opus 5.5 (engineer-reviewer), read-only, worktree removed after the run.
Verdict: no confirmed high or medium bug in scope; 3 confirmed low bugs, each with a failing test.

## Findings (all CONFIRMED, failing tests in repro-tests/radui-go/.../zz_p5_p5ui_test.go)

### P5UI-1 (low, bug) wayland/staging: a refused new-id request leaves its id registered; the next new object skips an id and the compositor kills the client
- File: platform/wayland/staging/staging.go:301 (GetSession), :363 (AddToplevel), :372 (RestoreToplevel); conn.go:46 (NewChild registers), conn.go:333 (send refuses >4096 bytes before writing).
- Trigger: session id or toplevel name over ~4080 bytes. Impact: the caller gets an error, but the id stays in c.objects and is never sent; the next object gets id+1, which libwayland-server rejects (wl_map_reserve_new, "not a valid new object id") and destroys the client. Destroying the returned object also sends on an unknown id.
- Evidence: `go test -count=1 -run P5UI ./platform/wayland/staging` -> "refused get_session left id 3 registered", "next new id = 4 after refused id 3". The server-side rule is by trace of libwayland (not run against a compositor).
- Fix: check the string length before NewChild in these three methods, or free a client id whose creating request was refused.

### P5UI-2 (low, bug) wayland/xkb: a key.* default loses the next key; a type.* default loses the whole keymap
- File: platform/wayland/xkb/xkb.go:189 and :263 (no `peekAt(1) != "."` check; compat at :228 has it since pass 4).
- Trigger: `key.repeat = True;` / `key.type = "X";` in xkb_symbols, `type.modifiers = None;` in xkb_types (valid XKB, hand-written keymaps; xkbcommon's serializer does not emit them, so typical compositors are unaffected).
- Impact: the key after a key.* default is lost (Shift+q gives 0); a type.* default swallows the rest of the file and Parse fails ("keymap has no keycodes or symbols").
- Evidence: `go test -count=1 -run P5UI ./platform/wayland/xkb` fails with both messages.
- Fix: skip `type`/`key` followed by `.` as a statement, as compat does.

### P5UI-3 (low, bug) text: Catalog.UI fails with "no usable font" when the last-resort family's file is unreadable
- File: text/system.go:170-172; doc at :46-49 promises unparsable files are skipped.
- Trigger: no preferred/fallback family installed and the first scanned family's file is bad (corrupt, replaced after scan). Impact: SystemFonts errors although other fonts parse.
- Evidence: `go test -count=1 -run P5UI ./text` -> "UI(400) = 0 fonts, text: no usable font found".
- Fix: loop over sysfont.Families(all) until one loads.

## Suspected (not confirmed)
- widget/label.go layoutFor caches by width only: changing Wrap/Align/Role/Style/FontSize after a layout (then Relayout) keeps the old layout at the same width (e.g. a truncated line after Wrap=true). Whether exported fields may be changed after showing is not documented for Label; check the project convention before filing.
- widget/painter.go Shadow assumes a positive axis-aligned scale (m.A, m.D > 0); a mirrored transform would build an empty mask. No caller uses one today.

## Pass-4 fixes spot-checked
`go test -count=1 ./platform/wayland/... ./internal/x11 ./internal/ibus ./text`: all ok (pass-4 UIPROTO regression tests included). Widget bughunt_f4 tests pass in the race run below.

## Race runs
- `go test -race -count=1 ./window`: ok (2.4 s).
- `go test -race -count=1 ./widget`: no DATA RACE reported, but the default 10 min timeout hit inside TestMonkeyRich (slow under -race, not a hang: it was painting).
- `go test -race -count=1 -timeout 25m -skip Monkey ./widget`: ok (548 s).
- `go test -race -count=1 ./internal/ibus`: ok.

## Coverage
| Area | Depth |
|---|---|
| platform/wayland/staging staging.go 150-408 (background effect, KWin blur, sessions) | read fully |
| platform/wayland/xkb xkb.go parser sections (types, compat, symbols, keyBody, helpers) | re-read for the noted defaults |
| internal/ibus client.go | read fully (Connect, call queue, writer, reader, match, reply, signal, timeouts) |
| text rich.go, font.go, system.go | read fully |
| text face.go | shaping, itemize, pick, presentation read; layout.go, measure.go, render.go, color.go beyond pass 4 not read (fuzzed in pass 2) |
| widget paralayout, painter, image, label, bars, valuelist, flex, region, shortcut, matchstyler, tooltip, icon, events | read fully |
| widget richtext.go | layout, paint, pictures, text/selection helpers read |
| widget codeeditor.go Paint | read; rows/codelong/IME internals, textinput and colorpicker paint, docview paint not read |
| widget split, slider, spin, table, tabbar, calendar, dialog, commandpalette | not re-read (pass 3 read them) |
| widget/spellcheck, widget/syntax, widget/icon, internal/icons | not read |

Not done: fuzzing, 386 runs, macOS/Windows paths, compositor or X server runs.

## Handoff
- **Status:** Done.
- **Role and task:** engineer-reviewer, Claude Opus 5.5; pass 5 confirming hunt, area P5UI.
- **Result:** 3 confirmed low bugs (P5UI-1..3), none high or medium; race runs clean.
- **Evidence:** commands above, run at 6c832071 in a worktree on linux/amd64 (container).
- **Not done or not verified:** P5UI-1's fatal-disconnect step is by libwayland trace, not run against a compositor; items in Coverage marked not read.
- **Next:** engineer-senior fixes P5UI-1..3 (a few lines each) with the repro tests as regression tests.
