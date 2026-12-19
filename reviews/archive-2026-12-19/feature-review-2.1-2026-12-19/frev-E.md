# 2.1 feature review, frev-E (radui-go, M-rated features)

Reviewer: engineer-reviewer on Claude Fable 5.2, medium effort. Dec 19 2026.
Base: radui-go origin/v2.1 at f59ad23, compared with v2.0.0. Worktree /root/wt-frev-E (removed).

Overall verdict: **Approve with two Should-fix bugs filed** (#295, #296, both in #193's widgets). No blocker.

## What was run

- `GOOS=windows|darwin|linux go vet ./window/ ./text/ ./widget/...` and `GOOS=windows GOARCH=386 go vet ./window/`: clean.
- `go test` with `-run` on the feature tests: widget (Action, GridView, ComboBox, TimePicker, TableEdit, Suggest, ThemeText), text (Gamma, Darken, Stem), window (Drop, DnD, Popup, Place), widget/widgettest (all): pass, also with `-race` (widget, text, widgettest) and `GOARCH=386`.
- `go run ./internal/apicompat -dir <worktree> -old v2.0.0 -only-breaks` (from radlib-go): 0 failing, 779 compatible additions. The 2.1 API is additive.
- 16 mutations of key lines; 11 killed, 5 survived (listed as test gaps below).
- Probe tests in the worktree (deleted after): combo box, time picker, grid, action, table edit, widgettest.

Platforms: Linux amd64 and 386 only, headless. Nothing was run on Windows, macOS or a real desktop.

## #49 windows: native popup windows: OK (static review only)

Read window/popup_windows.go, popup_place.go and the win32/winapp changes. Threading (newPopup and reposition run on the UI thread through ui.call), owner lifetime (destroyed owner returns ErrNoPopups; owned windows destroyed by Windows are marked destroyed), dismissal rules and the placement arithmetic hold up. popup_place.go is portable and its tests kill a placement mutation. No findings.
Not covered: any run on Windows or Wine. window/doc.go:130 says the backend has had little time on real Windows, which is accurate.

## #52 windows: drag and drop: OK (static review only)

Read window/dnd_win.go fully and dnd_windows.go (COM objects, drop target, data reads). Untrusted drop data is bounded (maxDropMem 64 MiB checked before unsafe.Slice, decoded size bounded, maxDropURL), parseDropFiles never reads past the block (a mutation removing the offset check is killed), files are never moved (a mutation is killed), COM reference counts are held across the yield to the app. No findings.
Not covered: any run on Windows; the IDropSource half and the 386 callback file were skimmed only. doc.go:144 says "untested on real Windows".

## #192 text: gamma-correct blending and stem darkening: OK

Gamma tables, level packing in glyphKey.adj (levels 1 to 9 in 4 bits), embolden and the darkening curve are correct as read; the glyph cache keys on the settings, so Theme switches need no flush (TestThemeTextRendering). Docs match the code (rotated, gradient and huge text are excluded, and say so).
- LOW, test gap: text/darken.go:63 (`if ppem > darkenFull`, the fade from 14 to 18 px) can be removed and every text test still passes. Add a test that darkenAmount at 16 ppem is between the 14 and 18 values.

## #193 widget: editable table cells, combo box, time picker: findings

Issues filed:
- **#295** MEDIUM. widget/suggest.go:401: a suggestion list that opens under a resting pointer highlights that row (Root.updateHover sends PointerEnter), so Enter replaces the typed text instead of submitting it. Affects TextField.Suggest and ComboBox.
- **#296** MEDIUM. widget/timepicker.go:312: on a daylight saving change day, stepping the hour into the missing hour is stuck (New York Up at 1, Berlin Down at 3), for keys, arrow buttons, wheel and assistive technology.

Table.OnEdit held up under probes (rows removed under the editor, column hidden under the editor, Tab past the last cell, rejected text).
- LOW, test gap: widget/combobox.go:164 (the "exact, only match offers nothing" rule) can be removed and the ComboBox tests still pass.

## #222 widget: Action: OK

Menus, buttons, palette commands and shortcuts all follow the action; an unreadable shortcut binds nothing (zero Shortcut never matches); modal layers block shortcuts (mutation killed).
- LOW, test gap: widget/action.go:471 (skip a disabled action in Root.actionShortcut) can be removed and the Action tests pass. With it removed a disabled action would swallow the key, so a second action on the same shortcut and Tab/Escape would stop working. Add a test with two actions on one shortcut, the first disabled.
- LOW, rule: widget/action.go:242 `Experimental: new in 2.1.` on SyncMenuItems is a per-symbol status marker in a Stable package (DECISIONS 2026-12-18, v2-233 review). The Bind... markers are Josh's stated exception; this one is not. Remove it or move it to the package Status.
- Note: a held key repeats the action (a checkable action flips on each repeat), the same as MenuItem shortcuts. Not filed.

## #223 widget/widgettest: OK

Fake clock, input helpers, Find through the accessibility tree and Golden work as documented; scale 1.5 and size 0 work; Settle ignores timers as documented; the package is isolated from the desktop (own host, no Clipboarder, bundled fonts).
- LOW, test gaps: widget/widgettest/golden.go:56 (`n > tol.Pixels` can be loosened by 2) and widgettest.go:278 (the advance that keeps Click a single click can be disabled) both survive the package's tests.
- LOW: Harness.Resize (widgettest.go:176) with a negative size panics in gfx.NewSurface; New treats sizes <= 0 as the default. Make Resize call tb.Fatalf or clamp.
- LOW, docs: Drag (widgettest.go:298) and MouseDown straight after a Click at the same place, with no Advance, count as a double click (the Drag then activates a row or selects a word). Say so on Drag, or have Drag advance the clock as Click does.

## #225 widget: GridView: OK

Geometry, virtualization (2,000,000,000 tiles: End, Page Up and paint take under 3 ms), selection, rubber band (mutation killed) and keyboard paths are correct as read and probed.
- LOW: with Tile widgets, SetCount that removes the tile holding the keyboard focus leaves Root.Focus nil: Refresh (gridview.go:256) moves every tile to the spare list before syncTiles looks for a focused tile, so the "grid takes the focus" rule of setTileKids never runs. Probe: focus a tile widget, SetCount(2), Frame: Root.Focus() is nil. Fix: check focusWithin in Refresh (or SetCount) and move the focus to the grid.
- LOW, docs: SetCount (gridview.go:219) says selections are dropped "without calling OnSelect", but it first calls endBand(false) (gridview.go:1001), which restores the selection from before the band and calls OnSelect when that differs. Argued from the code, not probed.
- LOW, rule: gridview.go:84 `Experimental: new in 2.1 ...` is a per-symbol status marker in a Stable package (same decision as above).
Not covered: sections (gridsections.go), drag and drop (gridview_dnd.go) and inline rename, which came with #275 and #270.

## Not covered overall

- Real Windows, macOS, X11 or Wayland sessions; screen readers.
- The README and example changes of each feature.
- widget/README.md was not read against the code.
