# 2.1 feature review: frev-J (radui-go #251, #224)

Reviewer: engineer-reviewer on Fable 5.2, high effort. Date: Dec 19 2026.
Base: radui-go origin/v2.1 at f59ad23. Post-merge review, read-only; probe tests ran in a detached worktree that is now removed.

## Verdicts

| Feature | Verdict |
|---|---|
| #251 observable values, data binding, Bind slots, Table.OnColumnsChange | Findings: 1 medium filed (#311). The core (echo and loop rules, re-entrancy, unbind, PostSet) held under every probe. |
| #224 variable-height virtualized list | Findings: 1 high and 2 medium filed (#308, #309, #310). The height and anchor core held under a random model test. |

## Issues filed (radui-go, label bug + size: S, milestone v2.1.0)

| Issue | Severity | From | What |
|---|---|---|---|
| #308 | high | #224 | `List.InsertRows`/`RemoveRows` do not move an open inline rename (`rename.row`, `slowRow`) or a running row drag (`dnd.outRows`). `OnRename` renames another item, a removed row's rename lands on its neighbour, `OnMove` moves another row. `SetCount` handles both; the new calls do not. |
| #309 | medium | #224 | A variable-height `Tree` cannot be scrolled: `NewTree` binds the scroll hook to `syncRows` (tree.go:93), not `List.scrolled`, so `applyAnchor` puts the view back. One-line fix, checked. |
| #310 | medium | #224 | `Table` draws stale cell text after `List().InsertRows`, `RemoveRows` or `RefreshRow`: the cell cache is keyed by row and never told. Workaround: `Table.Refresh()`. |
| #311 | medium | #251 | After a subscriber changes the Value during a user edit (docs/mvvm.md rule 2), the widget's `On...` callback gets the old value. `TextField.OnChange` is called with the new text first and the old text last. Proved by test on TextField, Slider and RadioGroup; 12 more widgets have the same code shape (by reading). Checkbox, Switch, Chip, SeekBar, VolumeControl, TransportControls and ColorPicker are right. |

Also: a comment on the open #294 (found by the bug hunt). Its first fix direction would overwrite the Value with a single-line field's sanitized text, which `BindText`'s doc, docs/mvvm.md and two tests rule out.

Each issue has a failing test inline. All four reproduce on f59ad23.

## #251 in detail

### What was checked and held

- **Echo and loop rules** (`widget/binding.go`). Read line by line, then mutation-tested: removing the `applying` guard, the `skip` of the changer, the view rule in `Set`, the subscriber credit in `edited`, the `running` switch in `newBinding`, the equality check, the restart on `again`, the unsubscribe on panic, and PostSet's coalescing each fail at least one existing test.
- **Re-entrancy.** Probes passed for: a normalizing subscriber (upper-case, truncate, clear, trim) on a Value bound to a TextField and a TextArea while typing, Backspace, Delete, word delete, Enter, Tab, undo, redo, cut, paste, line moves and list continuation (no panic, widget and Value equal after every step); a subscriber that unbinds the editing widget mid-edit; a subscriber that rebinds it to another Value mid-edit; a binding ended by an earlier subscriber in the same round (not applied); a clamp subscriber with a Slider and a SpinBox on one Value; a zero Value (no equality) with an `OnChange` that sets it (no loop).
- **Unbind and leaks.** `unbind` is idempotent, clears the slot only if it still holds that binding, and rebinding ends the old binding first. A binding holds the widget through the Value until unbind; this is documented in `Bind`, doc.go and docs/mvvm.md. `Action.Button` registers nothing on the Action, so a discarded view leaks only through bindings it did not unbind.
- **PostSet threading.** `pend` and `posted` are guarded by the mutex, `Set` runs only in the posted function. `go test -race -run 'TestBindingPostSet|TestBindingValue'` passes. A posted function that never runs is covered below.
- **Bind slots.** The 25 two-way slots (Label's is one way) have one notification point each, next to the `On...` call, and every user path (pointer, keys, accessibility actions) goes through it. Program setters do not fire the slot, except where the widget's 2.0 setter already called `On...` (TextField/TextArea/SearchField `SetText` and `Replace`, `Action.Run`), which the docs say.
- **Table.OnColumnsChange.** Fires for menu show/hide, edge drags and header moves, not for `ShowColumn`, `SetColumnOrder` or `MoveColumn`; tests fail when the drag call is removed.
- **MVVM readiness.** docs/mvvm.md matches the code: the snippets compile as `examples/mvvm`, its four tests pass, and the listed setters that call `On...` are right (`Tree.SetExpanded`, `Expander.Toggle`).
- **API.** Additive: apicompat against v2.0.0 reports 0 failing. The per-symbol `Experimental:` markers are a recorded decision (DECISIONS.md, 2026-12-18, Josh's request). 386 tests and `go vet` for windows and darwin pass.

### LOW and NIT (not filed)

1. **LOW, doc.** Calling a bound widget's own setter leaves the Value stale, and a later `v.Set(old)` is a no-op by equality, so the widget keeps the other value. Proved: `c.BindChecked(v); c.SetChecked(true); v.Set(false)` leaves the box checked with `v` false (`widget/toggle.go:211-217`; same for Slider, Tabs, `ListOf.SetItems`/`InsertItems`, `SeekBar.SetDuration`). The `Bind...` docs say "in step until unbind". Fix: one sentence in `Bind` and doc.go "Data binding": while bound, change the Value, not the widget.
2. **LOW.** `SeekBar.BindPosition`: a Value change that arrives while the knob is held is dropped by `SetPosition` (`widget/media.go:86-90`) and not applied on release. Proved: bar at 40s, Value at 10s after the drag, until the next change. Fix: apply the bound Value again on release, or say so in the doc.
3. **LOW.** `Value.PostSet` (`widget/binding.go:189-206`): if the Poster never runs the function (a Root whose loop has ended), `posted` stays true and every later PostSet of that Value is swallowed, also with a live Poster. Matters only when a Value outlives a loop. Fix: document it, or let PostSet take the Poster into the pending state.
4. **NIT.** `Value.gen` (`binding.go:34`, `:118`) is written and never read.
5. **NIT.** `newBinding` (`binding.go:267-270`) does not restore `v.running` when `apply` panics on an idle Value. Harmless today (a view is never credited, and the next `set` clears it); a `defer` would make it exact.
6. **NIT, test gap.** No test covers a subscriber or binding cancelled by an earlier subscriber in the same round (`binding.go:133`; removing the `s.dead` check passes the suite). `Subscribe`'s doc says "from the next change"; the code stops at once.
7. **NIT, doc.** `Table.OnColumnsChange` fires on every pointer move of a resize drag (`widget/table.go:797`), and not when a press on a header edge pins the earlier columns' widths (`table.go:846`). An app that saves on each call writes per pixel.

## #224 in detail

### What was checked and held

- **varRows** (`widget/varrows.go`): Fenwick append, rebuild, `index`, quantizing and the int32 counts read line by line; fine on 386.
- **Random model test**, 500 seeds x 120 steps x 2 modes (MeasureRow, Row widgets): inserts, removes, height changes with RefreshRow, wheel scrolls, ScrollToRow, ScrollToEnd, Select, window resizes and keys, with heights from 0 to 420 px and three estimates. After every step: no panic, offset in range, visible rows measured at the model's height, Row widgets bound to the right item at the right rect, rows cover the view, selection follows its items, a second layout does not move the view, StickToBottom stays at the end, and rows on screen stay within 1 px when the change is off screen. All passed.
- **Mutations** on the insert anchor shift, the pinned branch, Row rebinding in `remapRows`, the width/theme stale check, the fresh-row anchor and the deferred reveal each fail existing tests.
- **Table** scrolls in variable-height mode; `Root.hold`/`release` are nil-safe, so the calls work before the list is in a window.

### LOW and NIT (not filed)

1. **NIT.** ScrollToRow can leave the row cut by under 1 px (offset snapping): seen at 0.5 to 0.77 px in the random test. Not visible.
2. **NIT, test gap.** `RemoveRows` clamping `dy` when the anchor row is removed (`widget/listvar.go:149-151`) is untested (removing it passes the suite).
3. **LOW, by design but surprising.** `InsertRows(0, n)` on an unscrolled list hides the new rows above the view, also in an equal-height list and before the first layout. It is documented and tested; a file list that gets a new first item will not show it. Worth a line in the release notes.

## Not covered

- Real desktops: everything ran offscreen on linux/amd64 (plus 386 tests and windows/darwin vet). No Windows, macOS, Wayland or X11 session, no screen reader.
- IME composition with bound text fields and with variable-height rows.
- FindBar beyond its `OnChange` doc (it is a separate 2.1 feature), sticky section headers (#275) and TreeTable (#240) beyond what the List probes touch.
- Paint output (no snapshot comparison) and performance; the #224 benchmarks were not run.
- `-race` ran only on the PostSet and Value tests, per the shared-box rule.
- The full widget suite was not run, per the brief.

## Evidence

- `go test -short -run 'TestBinding|TestTableOnColumnsChange|Example'` ./widget and ./examples/mvvm: ok.
- `CGO_ENABLED=1 go test -race -short -run 'TestBindingPostSet|TestBindingValue' ./widget/`: ok.
- `GOARCH=386 go test -short -run 'TestVar|TestBinding|...' ./widget/`: ok. `GOOS=windows|darwin go vet ./widget/ ./examples/mvvm/`: clean.
- apicompat (`go run ./internal/apicompat -only-breaks -dir <radui worktree>` from radlib-go): 0 failing, 779 compatible.
