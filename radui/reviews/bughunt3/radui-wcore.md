# Bug hunt 3 - radui-go - area WCORE (widget package core)

Reviewer: Claude Sonnet 5.5 (model claude-sonnet-5-5). Base: radui-go main 6da7588 (copy at ~/work/w-wcore, read-only hunt, nothing pushed).
Scope read: root.go, widget.go, events.go, scroll.go, list.go, menu.go, nativemenu.go, popup.go, popover.go, dialog.go, access.go (HandleAccess and context), accessconn.go, flex.go, grid.go, tree.go, table.go, tabbar.go, tabs.go, split.go, expander.go, toast.go, tooltip.go, button.go, label.go, datepicker.go, calendar.go (core parts), colorpicker.go (events), valuelist.go, run.go (Step).
Repro tests (all in one file): ~/work/w-wcore/widget/wcore_bug_test.go. Run with
`export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOFLAGS=-mod=mod; cd ~/work/w-wcore/widget; go test -count=1 -run 'TestWcore<Name>' -v .`
Besides the five failing repros there are three passing stress tests in that file (TestWcoreEmptySmoke: 17 container/list widgets x 3 window sizes (0x0, 1x1, 300x200) x all navigation keys x clicks/scroll/right-click; TestWcoreFuzzModel: 300 random sequences of SetCount/Select/ScrollToRow/expand/resize/drag/wheel on List, Tree, Table, TabBar in a SplitView; TestWcoreFuzzLayers: 300 random sequences of dialogs, popovers, menus, hide/disable and focus moves, checking focus stays in the tree and inside the top modal). They found no crash and no focus/modal-stack violation, so the focus and modal stack code held up.

Summary: 5 findings, 5 confirmed with a failing test.

| ID | Severity | Title |
|---|---|---|
| WCORE-1 | Medium | widget: Root.Animate called from inside an animation callback is silently dropped (Spinner/ProgressBar in scrolled List rows never spin) |
| WCORE-2 | Medium | widget: menu panics (index out of range) when an item has an empty non-nil Submenu |
| WCORE-3 | Medium | widget: assistive-technology requests bypass modal dialogs (HandleAccess has no modal-scope check) |
| WCORE-4 | Low | widget: SplitView divider and Table column resize stay in drag mode after PointerCancel |
| WCORE-5 | Low | widget: List selects rows past Count() after SetCount shrinks below the shift-selection anchor |

---

## WCORE-1 - Medium - bug

**Title:** widget: Root.Animate called from inside an animation callback is silently dropped

**Where:** widget/root.go:1248-1262 (runAnims), with the callers widget/slider.go:248 (ProgressBar.animate), widget/spin.go:320 (Spinner.animate), widget/scroll.go:184, widget/list.go:596.

**What is wrong:** runAnims filters in place:
```go
keep := r.anims[:0]
for _, a := range r.anims {
    if !a.dead && a.fn(now) { keep = append(keep, a) }
}
...
r.anims = keep
```
If `a.fn` calls `r.Animate(...)`, Animate appends the new `*anim` to `r.anims`, but the range loop iterates the old slice header and at the end `r.anims = keep` overwrites the slice, so the new animation is lost. runTimers does not have this problem (it detaches `due` before running them).

**Trigger:** any widget that starts an animation from Attached while an animation callback runs. Realistic case: a List with a `Row` builder that returns a `Spinner` or indeterminate `ProgressBar`, scrolled with the mouse wheel. The wheel glide is an animation (scrollState.scrollBy); each step calls setOffset -> onScroll -> List.syncRows -> Row() -> attach -> `Spinner.Attached` -> `Root.Animate`. Those animations are dropped, but `s.stop` is already set, so `animate()` (`b.stop != nil` guard) will never start it again: the spinner stays frozen for the life of the widget. Same for a ProgressBar created from a glide, and any app code that starts an Animate from an animation callback (chained animations).

**Impact:** frozen spinners/progress bars in virtualized lists, lost chained animations; no crash.

**Evidence:**
```
$ go test -count=1 -run 'TestWcoreAnimFromAnim|TestWcoreSpinnerRowDuringGlide' -v .
--- FAIL: TestWcoreAnimFromAnim (0.00s)
    wcore_bug_test.go:26: animation started from an animation callback never ran
=== RUN   TestWcoreSpinnerRowDuringGlide
    wcore_bug_test.go:104: offset 240, rows with a running animation handle: 10; anims registered: 2
    wcore_bug_test.go:106: 10 spinners think they animate but only 2 animations are registered
--- FAIL: TestWcoreSpinnerRowDuringGlide (0.00s)
```
(first test: `r.Animate(func(){ if !started { started=true; r.Animate(inner) }; return false })`, then `runAnims` five times; inner never runs.)

**Suggested fix:** in runAnims take the list first (`list := r.anims; r.anims = nil`), run it, and then `r.anims = append(keep, r.anims...)` so animations added during the pass survive.

---

## WCORE-2 - Medium - bug

**Title:** widget: menu panics (index out of range) when an item has an empty non-nil Submenu

**Where:** widget/menu.go:378 (menu.setHover), also openSub at menu.go:394.

**What is wrong:** `setHover` compares `m.child.items[0] != m.items[i].Submenu[0]` whenever a child menu is open and the hovered item has `Submenu != nil`. openSub treats `Submenu != nil` as "has a submenu" and happily opens a child menu with zero items (`[]*MenuItem{}`, for instance a "Recent files" submenu that is empty right now). Then either `m.child.items[0]` (child empty) or `m.items[i].Submenu[0]` (hovered item's submenu empty) is out of range. (The native menu path uses `len(it.Submenu) > 0`, so the two paths disagree about what an empty submenu is.)

**Trigger:** a popup menu or menu-bar menu with two items having submenus, one of them `Submenu: []*MenuItem{}`; hover the first (child opens), move the pointer to the other. Also hover an item with a real submenu and then move to the empty-submenu item.

**Impact:** panic on the UI goroutine (crashes the app) from ordinary mouse movement on a dynamically built menu.

**Evidence:**
```
$ go test -count=1 -run TestWcoreMenuEmptySubmenu -v .
--- FAIL: TestWcoreMenuEmptySubmenu (0.00s)
panic: runtime error: index out of range [0] with length 0 [recovered, repanicked]
git.radon.win/radon/radui-go/widget.(*menu).setHover(...)  menu.go:378
git.radon.win/radon/radui-go/widget.(*menu).Event(...)     menu.go:509
```
Test: items `{Label:"Recent", Submenu: []*MenuItem{}}` and `{Label:"Other", Submenu: {{Label:"a"}}}`, `r.PopupMenu(items, ...)`, move pointer over row 0, then row 1.

**Suggested fix:** treat `len(it.Submenu) == 0` as no submenu in openSub/activate/Event/Measure/Paint (use `len(...) > 0`), and compare the child by identity (e.g. store the item the child was opened for) instead of `items[0]`.

---

## WCORE-3 - Medium - bug, security (UI-lockout bypass)

**Title:** widget: Root.HandleAccess lets assistive-technology requests act on widgets covered by a modal layer

**Where:** widget/access.go:330-342 (HandleAccess), accessLive at :345.

**What is wrong:** mouse and keyboard input respect modal layers (hitTest stops at a Modal layer, Push clears focus below it, `inScope`), but HandleAccess only checks that the widget is in the tree and `accessLive` (not hidden or disabled). The accessibility tree (AccessTree) still lists r.content under a modal dialog, so a screen reader / automation client can invoke Click, Expand, SetValue, SetText... on any widget behind an open dialog, and `Focus` moves the focus under the modal (the `Focus` branch calls `Base.Focus` -> SetFocus, which has no scope check).

**Trigger:** open any modal dialog (Root.ShowDialog / Confirm / Alert) and send `a11y.Request{Kind: DoAction, Action: Click}` for a button in the window content.

**Impact:** the "must answer this dialog first" guarantee (e.g. unsaved-changes or delete confirmation) can be bypassed by an AT client, and the app may run actions it never expected while a dialog is up (re-entrancy into state the dialog assumed frozen). Also the focus can end up outside the modal scope, where keys then reach the covered widget.

**Evidence:**
```
$ go test -count=1 -run TestWcoreAccessBypassesModal -v .
    wcore_bug_test.go:133: clicked=1 (modal open: true)
    wcore_bug_test.go:135: button under a modal dialog was clicked through the accessibility API
--- FAIL: TestWcoreAccessBypassesModal
```
(Button in content, `r.ShowDialog(...)`, `r.AccessTree("w")`, then `r.HandleAccess(Request{Kind: DoAction, Action: Click, Node: aid<<32})`; OnClick ran.)

**Suggested fix:** in HandleAccess return early unless `r.inScope(w)` (the existing helper: at or above the top modal layer), and ideally also mark covered nodes Disabled/Blocked in AccessTree.

---

## WCORE-4 - Low - bug

**Title:** widget: SplitView divider and Table column resize stay in drag mode after PointerCancel

**Where:** widget/split.go:193-232 (splitHandle.Event; `s.dragging` set at :215, only cleared on PointerUp), widget/table.go:307-380 (Table.Event; `t.drag` set at :353, only cleared on PointerUp).

**What is wrong:** Root ends a capture without a release by sending PointerCancel (root.go:890 SetHidden/SetDisabled, :951 StartDrag, :2038 popup closed; documented at events.go:23). List and scrollState handle it, but splitHandle and Table keep their private drag flag, so after a cancel the flag stays set. The following hover PointerMoves (no button held, Root delivers them to the widget under the pointer) are treated as drag moves.

**Trigger:** press on a table header edge (or on a SplitView divider) and, while the button is still down, something disables or hides the table or one of its ancestors (e.g. app disables a panel while a background task starts, a popup closes under the press); the release never arrives. Move the mouse: the column keeps resizing (or the divider keeps moving, and OnChange fires) until the next click.

**Impact:** layout follows the mouse with no button pressed; OnChange fires spuriously. Cosmetic/state bug, self-heals on next press/release over the widget.

**Evidence:**
```
$ go test -count=1 -run 'TestWcore(Split|Table)Cancel' -v .
    wcore_bug_test.go:74: divider moved from 0.5 to 0.5050890585241731 with no button held
--- FAIL: TestWcoreSplitCancel
    wcore_bug_test.go:349: drag=0 width 100 -> 130
    wcore_bug_test.go:351: column resized with no button held
--- FAIL: TestWcoreTableCancel
```
(Table test: press on edge, `tb.SetDisabled(true); tb.SetDisabled(false)`, move +30px without a button.)

**Suggested fix:** handle `case PointerCancel:` like PointerUp (`s.dragging = false` / `t.drag = -1`, Invalidate). Alternatively drop the private flags and use `Base.Pressed()`, as Slider and ColorPicker do.

---

## WCORE-5 - Low - bug

**Title:** widget: List.SetCount leaves anchor past the end; the next Shift selection selects rows >= Count()

**Where:** widget/list.go:117-133 (SetCount clamps `cursor` but not `anchor`), list.go:421-427 (pick, Shift case uses `anchor` as a range end without clamping).

**What is wrong:** after the model shrinks, `anchor` can still be >= count. A Shift+arrow/Shift+click then fills `selected[min(anchor,i)..max(anchor,i)]`, so `Selected()`/`IsSelected()` report rows that do not exist, and OnSelect fires with them.

**Trigger:** Multi list of 10 rows, click row 9 (anchor 9), app calls SetCount(5), user presses Shift+Up. Typical for a live list that filters.

**Impact:** `Selected()` returns indices >= Count(); apps that index their slice with them (`items[i]` for i in `Selected()`, the documented usage; ListOf and Tree guard it, plain List and Table do not) panic. Later `Selected` entries also survive until the next SetCount.

**Evidence:**
```
$ go test -count=1 -run TestWcoreListShrinkShift -v .
    wcore_bug_test.go:38: selected [3 4 5 6 7 8 9] count 5
    wcore_bug_test.go:41: selected row 5 out of range (count 5)
--- FAIL: TestWcoreListShrinkShift
```

**Suggested fix:** in SetCount also `l.anchor = min(l.anchor, max(0, l.count-1))`, and in pick clamp `b` to `l.count-1`.

---

## Checked, no bug found (so nobody repeats it)
- Focus/modal stack: Push/Pop (incl. out-of-order close, popover and dialog focus restore), hiddenChanged/SetDisabled focus hand-off, moveFocus - randomized stress test, focus always in tree and within the top modal.
- Scroll math (scrollState max/snap/reveal/bars), List virtualization with Row recycling and focus row, Tree/Table with empty or shrinking data, TabBar Insert/Remove selection, Tabs, Expander, Flex/Grid with zero size, hidden children and empty children, Toast stack, DatePicker/Calendar open/close, Access (accessconn.go) goroutine handling: Close waits for the opener goroutine, pending adapter closed, callbacks only Post.
- Timers: Root.After/Animate are UI-goroutine only by design; Post is mutex-protected. No leak found for tooltip, menu auto-scroll and toast timers (all stop on detach/close).

## Minor, not reported as findings (API misuse / cosmetic)
- `Base.Add(w)` of a widget already a child appends it twice; `Root.Push(l)` of an already pushed layer duplicates it.
- Dialog.Measure indexes `d.children[0]` (zero Dialog documented as unusable); TabBar.PointerUp could pass a stale index to OnClose between Remove and the next layout.
