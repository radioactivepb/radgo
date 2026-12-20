# Bug hunt 4 - radui-go WCORE (widget core)
Model: Claude Sonnet 5.5 (claude-sonnet-5-5). Base main 812973c, worktree /root/w/wt-wcore.

## Hunt-3 fix verification
Ran the hunt-3 repro file (copied to widget/zz_b4_wcore_test.go): `go test -count=1 -run TestWcore ./widget` -> ok (all 8 tests incl. stress). Fixes read in diff 6da7588..812973c:
- #137 WCORE-1 HOLDS (root.go runAnims detaches list, appends new anims).
- #138 WCORE-2 HOLDS (menu.go uses len(Submenu)>0 everywhere; empty submenu is no submenu).
- #139 WCORE-3 HOLDS (access.go HandleAccess checks r.inScope(w)).
- #140 WCORE-4 HOLDS (split.go and table.go handle PointerCancel).
- #141 WCORE-5 HOLDS (list.go SetCount clamps anchor, pick clamps b).

## Findings
| ID | Severity | Labels | Title |
|---|---|---|---|
| WCORE-1 | Low | bug | widget: a11y SetValue with NaN stores NaN in SplitView.Ratio and ColorPicker HSV |

### WCORE-1 - Low - bug
Where: widget/access.go:970 (splitHandle.AccessRequest -> split.go:173 SplitView.moveTo), colorpicker.go:331 (colorPlane SetValue), :507 (colorSlider.set), colorpicker.go:109 setHSV; geom.go:70 clamp.
Wrong: `clamp(NaN, lo, hi)` returns NaN (both comparisons false). Slider and SpinBox guard NaN in clampValue, these three do not. moveTo: pos NaN -> r NaN != Ratio -> `s.Ratio = NaN`, OnChange(NaN), layout with NaN sizes. ColorPicker: setHSV handles NaN only for H, so S/V/Alpha become NaN (colorPlane SetValue, hue/alpha sliders via clamp), Color() then yields NaN channels.
Trigger: AT/automation client sends a11y.Request{Kind: SetValue, Number: NaN} (JSON-less in-process clients, buggy AT) to the divider or colour plane.
Impact: corrupt layout (NaN rects) until the user drags the divider; invalid colour reported to OnChange. No crash found.
Evidence: repro/tests/widget/zz_b4_wcore_test.go
```
$ go test -count=1 -run TestB4Wcore ./widget
--- FAIL: TestB4WcoreNaNSplit  zz_b4_wcore2_test.go:17: Ratio is NaN
--- FAIL: TestB4WcoreNaNColor  hsv has NaN: {H:0 S:NaN V:0.0039 Alpha:0.0039}
```
Fix: in clamp (geom.go) map NaN to lo, or guard NaN in moveTo, colorPlane/colorSlider.set and setHSV.
Duplicate check: #139, #146 and the Slider/SpinBox NaN guards are close but different widgets; no existing issue.

## Checked, no bug (beyond hunt-3 list)
Hunt-3 stress tests (empty smoke, fuzz model, fuzz layers) still pass. Slider/SpinBox access Number paths NaN-safe; access requests respect Disabled and modal scope.
