# 2.1 feature review, frev-F (Fable 5.2, medium), radui-go, Dec 19 2026

Base: origin/v2.1 f59ad23, diffed against v2.0.0. Post-merge review of #226, #228, #229, #230, #234, #235, #236.
Verdict overall: **Changes required** (4 MEDIUM issues filed, no HIGH). No API breaks.

## Checks run for all seven
- Read the full non-test code of each feature (table.go/tablecell.go, zoomview.go, panes.go, findbar.go, badge.go, breadcrumb.go, emptystate.go, drag.go, list_dnd.go, gridview_dnd.go, tabbar_dnd.go, the Root drag/drop paths, a11y check.go, announce.go, the AT-SPI/NSAX Announce and state mapping, keepstate.go's Table/Panes parts).
- `GOOS=windows` and `GOOS=darwin go vet ./widget ./a11y`: clean. `GOARCH=386 go vet ./widget`: clean.
- `CGO_ENABLED=1 go test -race -short ./widget -run 'TestDnd235|TestPanes|TestZoom|TestFind|TestBadge|TestChip|TestBreadcrumb|TestEmptyState|TestTableCell|TestAnnounce|Announce'`: ok (39 s). `./a11y -run 'Announce|Check'` with -race: ok.
- apicompat (radlib internal/apicompat, `-old v2.0.0 -new origin/v2.1 -only-breaks`): 0 failing, 779 compatible additions.
- Mutation checks (one key line each, targeted tests): 8 of 11 killed; 3 survived (listed under LOW).
- Random-operation probes (in a detached worktree, removed): ZoomView 4000 mixed user/app operations, Panes 300 layouts x 60 operations: no NaN, no overflow of the room, zoom stays in range, with sane inputs.

## #226 Table custom cells and column show/hide: findings
- Filed **#297 MEDIUM**: `ColumnMenuItems` items capture the column state when built; kept in a View menu (which the doc and example recommend) they show a stale check mark, cannot show a column again, and can hide every column.
- OK: hidden columns in layout, hit testing, resize, editing, a11y row text, StateKeeper restore (caps, NoHide, never all hidden), PaintCell clip and RTL, TableCell painters with NaN/negative sizes.
- NIT: `Table` doc still says "the zero Table has no rows" while a literal has no list (pre-existing).

## #228 ZoomView: OK
- NaN/Inf guarded on every app and user entry; zoom range, clamp, rotation and fit held under the random probe.
- LOW `widget/zoomview.go:76-80`: changing `MinZoom`/`MaxZoom` takes effect only at the next layout or zoom; the doc does not say to call Relayout. Fix: one sentence in the field doc.
- LOW `widget/zoomview.go:607` (PinchUpdate): the centre is moved by `g.Delta` before `ZoomAt`; if `pinchZoom*s` is not finite ZoomAt returns early and the centre stays unclamped until the next event. Needs a non-finite scale from the backend, which the line above already filters, so only overflow reaches it. Fix: clamp after the move.
- Not covered: real pinch/touch (the Status says so).

## #229 Panes: OK
- Layout, drag, collapse, reset, keys, a11y value, StateKeeper restore read and probed.
- LOW `widget/panes.go:196` (`SetSizes`): any finite size is taken; sizes near 1e308 give NaN layouts (free room -Inf times a 0 share), and `moveDivider` (`panes.go:483`) can scale a collapsed Fill pane's share to +Inf when the expanded shares sum to a denormal. StateKeeper caps at 32768, so only an app's own absurd values reach it. Fix: cap SetSizes at MaxSavedPane as well.
- LOW: an app's SetSizes/SetCollapsed during a pointer drag is undone by the next move (the drag restores its snapshot). Fix: end the drag in the setters, or document.

## #230 FindBar: OK
- Find, count, Replace and ReplaceAll all match per whole line with the same non-empty-match rule, so Replace's expansion cannot miss; `$` is literal outside regexp mode; CRLF TextArea probe passed; read-only targets refuse.
- LOW (test gap): removing the leading `\b` of WholeWord (`findbar.go:525`) fails no test.
- LOW `findbar.go:1023, 1197`: a second FindBar on the same TextArea/DocView takes the single hook, and closing the first then clears the second's hook (the comment admits the takeover, not the clearing). Fix: clear only if the hook is still its own.
- NIT: `docFind.cur` keeps the last RichText alive after the DocView rebuilt its blocks.
- Not covered: timing on a 10 MB buffer (the doc's claim), real desktop.

## #234 Breadcrumb, EmptyState, Badge, Chip: findings
- Filed **#300 MEDIUM**: the editing Breadcrumb's text field has no accessible name, and the app cannot give it one.
- OK: fold/overflow, RTL, edit focus hand-over (Enter, Escape, focus away, submit that changes segments), Chip pointer/keys/remove, Badge count/Max, List/Table placeholder focus and child handling.
- LOW (test gap): dropping the more button's width from the fold test (`breadcrumb.go:327`) fails no test.
- NIT: Chip, Breadcrumb and EmptyState `Measure` panic outside a Root; Button does too, so it is the house rule, but Badge guards it.

## #235 drag and drop between views: findings
- Filed **#298 MEDIUM**: a Tree drag's default `Items` are row indices, which the Tree itself shifts when a node springs open under the drag; the drop then names other nodes.
- OK: session id check on drops that come back from the desktop, foreign drops (urilist parse, no dragMime), Escape and focus-loss cancel, target change/leave order, auto-scroll and spring timers re-check the pointer and stop with the drag, reorder of own rows.
- LOW (test gap): the refusal of a drop onto a row the drag itself carries (`list_dnd.go:107`) fails no test when removed.
- LOW `widget/drag.go:259` (`BeginDrag`): `d.noOut` is not reset, so a reused `*Drag` that the desktop refused once never leaves the window again. Fix: reset with the other fields.
- Not verified (no proof, so not filed): a Root whose window closes while its drag is with the desktop, and a backend that never sends DragEndEvent, would leave `r.drag`/`dragSession.d` set. Worth one test with the fake host.
- Not covered: the hand-over to a real desktop on any platform (the Status says so), Windows OLE path.

## #236 a11y Announce, invalid/busy, Check: findings
- Filed **#299 MEDIUM**: `a11y.Adapter.Announce` does not exist on Windows (the UIA adapter landed separately), so direct callers do not build there; UIA serves neither Invalid nor Busy, and the doc's platform mapping skips Windows.
- OK: queue cap and blank-text handling, order after the tree update, 1024-byte cut on a rune boundary, AT-SPI invalid-entry state and event, Busy no longer sets indeterminate on non-progress nodes, Check's cycle guard and item naming.
- NIT: the issue asked for the checker "also usable from widgettest"; there is no helper, tests call `a11y.Check(root.AccessTree(title))` directly, which is fine but undocumented in widget.
- Not covered: Orca and VoiceOver (the docs say untested).

## Not covered overall
Real desktops (X11, Wayland, Windows, macOS), screen readers, performance claims, and features outside the seven that share these files (Table editing #193, column reorder #251, TreeTable).
