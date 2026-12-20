# Pass 4, area UIWIDGET: radui-go v2 a5f43427

Reviewer: engineer-reviewer, Claude Opus 5.5 (medium effort). Read-only; Linux container, amd64.

Verdict for the area: no confirmed high or medium bugs. 2 confirmed low.

## Findings

### UIWIDGET-1 (radui-go, low, bug): widget: Tree skips the #200 fix, so a reorder drag outlives a change to the hierarchy and OnMove reports rows that no longer exist
- File: widget/tree.go:128 (`flatten` sets `t.count`), tree.go:99-110 (`Refresh` then calls `List.SetCount`), list.go:121-126.
- What's wrong: `Tree.flatten` writes `t.count = len(t.flat)` itself. `Refresh` calls `t.List.SetCount(len(t.flat))` after that, so SetCount sees `n == l.count` and skips the reset added for #200 (UI-7): `finishDrag(false)` and `pressRow = -1`.
- Trigger: a Tree with `Reorderable` and `OnMove`. Start dragging a row, then change the hierarchy (`SetRoots`, `Refresh`, `SetExpanded` by keyboard or accessibility, or from the app) so the tree has fewer rows, then release.
- Impact: `OnMove([8], 1)` on a 3-row tree. If the app indexes its model with that, it panics or moves the wrong node. A deferred multi-select pick on release can also land on whatever node now has the old index.
- Fix: in `Tree.flatten`, don't write `t.count`; let `Refresh` → `SetCount` do it (`NewTree` and `Attached` need `t.count` set, so they should call SetCount or set it themselves). Another way: have `Refresh` end the drag and clear `pressRow` itself.
- Evidence: `go test -count=1 -run TestP4UIWidgetTreeRefreshDuringDrag ./widget`
  ```
  zz_p4_uiwidget_test.go:40: drag survived SetRoots (List.SetCount would end it, #200)
  zz_p4_uiwidget_test.go:47: OnMove([8], 1) with Count() = 3: row 8 does not exist
  ```

### UIWIDGET-2 (radui-go, low, bug): widget: a focus move made from a focus-out handler (SpinBox.OnChange) leaves two widgets Focused()
- File: widget/root.go:653-685 (`setFocusReveal`).
- What's wrong: `setFocusReveal` sends `FocusEvent{false}` to the old widget, which runs user code. SpinBox commits its typed text on focus-out (spin.go:65-68) and calls `OnChange` (spin.go:127). If that code calls `Focus()` on another widget X, the nested call focuses X. The outer call then sets `r.focus = w` and marks w focused, but never unfocuses X. X keeps `focused=true`, its focus ring and its caret blink, and it never gets `FocusEvent{false}`.
- Trigger: `spin.OnChange = func(float64){ other.Focus() }` (for example, validation that moves the focus). Type in the spin box, then click a third field.
- Impact: two fields show focus and a caret, and accessibility reports the wrong state. Keys still go to `Root.Focus()`.
- Fix: after the old widget's FocusEvent returns, check whether `r.focus` changed (`r.focus != nil`). If it did, either let the nested move win and return, or unfocus the nested target before focusing w. Do the same check after `w.Event(FocusEvent{true})`.
- Evidence: `go test -count=1 -run TestP4UIWidgetFocusMoveFromFocusOut ./widget`
  ```
  zz_p4_uiwidget_test.go:84: after the click 2 widgets report Focused() ([a b]); Root.Focus() is b: true
  ```

Repro tests: repro-tests/radui-go/widget/zz_p4_uiwidget_test.go (package widget).

## Suspected / notes (not confirmed, not in JSON)
- root.go:1328-1332: `Layout` sets `needLayout = false` and only then calls `r.Layout()` for the promised second pass, so the inner call returns at once and no second pass runs. `Frame` loops up to three times, so only direct `Layout()` callers (tests, offscreen hosts) see this. Probe: one Layout ran Arrange once although Arrange asked for another pass.
- scroll.go:180-205 and codeeditor.go:1565-1580: `stopAnim` and `idleStop` are cleared only by a callback on the old Root. A widget moved to another window while it is gliding, or while lazy styling is running, and whose old window never runs another frame (it was closed), keeps them non-nil. Smooth scrolling then sets only the target, and lazy styling stops. This is a trace only: moving widgets between windows is rare.
- expander.go:70-79: `SetContent` leaves the replaced content with `hidden=true` when the expander was closed, so a caller who reuses that widget finds it invisible. The docs say nothing about this.
- button.go and docview.go `docLinkImage`: `keyDown` is not reset when the widget is detached while it has the focus, because `forget` sends no FocusEvent. The pressed look stays until the next focus-out. Cosmetic.

## Spot check of pass-3 fixes
The 9 tests in widget/bughunt_f3_test.go (UI-3 to UI-9 and UI-11 regressions) pass at a5f43427. TestMonkeySink passes.

## Coverage
| Area | Depth |
|---|---|
| widget/tree.go, toast.go, popover.go, expander.go, toggle.go, button.go, grid.go, nativemenu.go, codefind.go, styler.go (to CombineStylers), scrollblit.go | read fully |
| widget/widget.go (tree ops, attach/detach, theme) | read lines 107-546 |
| widget/root.go | read 380-482, 530-850 (layers, focus, forget, hiddenChanged, endComposition, hold), 1274-1480 (Layout, Frame), 1650-2140 (Handle, hit test, hover, buttons) |
| widget/scroll.go | read 150-240 and 300-587 (ScrollView, bar drag, reveal, keys) |
| widget/docview.go | read 93-320 (SetBlocks diff, finish), 640-840 (link images, async image loads) |
| widget/markdown.go | read fully (MarkdownBlocks, mdSpans, task toggle) |
| widget/htmlblocks.go | read 218-760 (the part pass 3 did not read) |
| widget/menu.go | read item hit test, submenus, activate, popupMenu, MenuBar |
| widget/access.go | read HandleAccess, List/Tree/Tabs/menu/MenuBar/Table AccessRequest |
| widget/codeeditor.go | read public API 225-450, blink and lazy-style timers, key handling 1586-1755; not read: rows/paint/IME internals (pass-2/3 monkey tested) |
| widget/colorpicker.go, textinput.go | events and IME paths read; painting skimmed |
| widget/flex.go, painter.go, paralayout.go, codelong.go, label.go, image.go, bars.go, valuelist.go, icon, spellcheck, syntax | not read (monkey tested by pass 3, or out of focus) |
| text/ | bitmapcache.go read; decodePNG/reduce in color.go read; system.go/font.go file handling grepped; layout/measure/render/face not read (pass-2 fuzz) |
| gfx/ | only alias.go (generated) and an empty gpu/ design doc remain beyond pdfcanvas: nothing to read |
| apps/ | only apps/notes exists (out of scope) |
| examples/ | `go vet ./examples/...` clean; desktop-smoke log list and wlsolid buffers read for index and leak bugs: none |

Not done: -race (no new goroutine code in scope besides docLoad, which is mutex-guarded), 386 runs, fuzzing, and any macOS or Windows paths.
