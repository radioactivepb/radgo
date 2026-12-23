# 2.1 feature review, frev-G (engineer-reviewer, Fable 5.2, medium)

Repo radui-go, base origin/v2.1 f59ad23, Dec 19 2026. Post-merge review of #237, #239, #240, #241, #242, #246, #252.
Probe tests ran in a detached worktree (removed). All in package `widget`.

Gates run on the features' own tests (`-run`, not the whole suite): `go test -short` ok, `GOARCH=386 go test -short` ok,
`GOOS=windows` and `GOOS=darwin go vet ./widget` clean, `CGO_ENABLED=1 go test -race` ok on the Document, App/OpenWindow, Keymap and ShortcutEditor tests.
Mutation check, one key line per feature (document `c.then = then`, keymap MaxSavedShortcuts check, Tween's ReducedMotion check,
table `case moving`, settings `userHidden`, appwindows `r.retire()`, codemarks deco start bias): all seven made a test fail.

## Verdict per feature

| Issue | Feature | Verdict | Filed |
|---|---|---|---|
| #237 | App.OpenWindow, more windows from RunApp | OK | none |
| #239 | SettingsView | OK | none |
| #240 | TreeTable, column reorder by drag | Findings | #315 MEDIUM |
| #241 | CodeEditor marks, decorations, bracket match, go to line, completion | Findings | #316 MEDIUM, 1 LOW |
| #242 | DocumentController | Findings (hunter's suspicion confirmed) | #314 MEDIUM |
| #246 | Animation helpers, transitions | OK | none, 1 NIT |
| #252 | Keymap, ShortcutEditor | OK | none |

## Issues filed (radui-go, bug, size: S, milestone v2.1.0)

- **#314 MEDIUM** DocumentController: a second ConfirmClose while the Save As file dialog of the first is open (second close, OpenPath from a second launch) shows a second "Save changes?". Saving there opens a second file dialog; answering both writes a second file after the window closed. Variant: the second question stays up for a document that is no longer modified. `widget/document.go` ConfirmClose Save button (answered() clears confirm before the async save ends). Two failing probes in the issue.
- **#315 MEDIUM** TreeTable: the arrow (and check box) hit test in `Tree.Event` (`widget/tree.go:403-428`) is not limited to the tree column, so when a node's indent is wider than the column a click in the next column toggles the node, and also fires OnCellClick on a Clickable column. Failing probe in the issue.
- **#316 MEDIUM** CodeEditor.ShowCompletions (`widget/codecomplete.go:150-156`): an item range whose End is past the asked offset is not moved by what was typed before an asynchronous answer, so accepting leaves the word's tail ("foxtroto"). Docs promise "End moving on with what is typed after". Failing probe in the issue.

## LOW / NIT (not filed)

- LOW #241 `widget/codemarks.go:372-392` (lineBands): a WholeLine decoration whose text was deleted (Start == End) still fills its line, while SetDecorations' doc says an emptied range "shows nothing". Probe: decoration [3,7) WholeLine over "bbbb", delete it, `lineBands` still returns the colour for line 1. Fix: either skip `d.end == d.start` in lineBands, or say in the doc that a WholeLine decoration keeps its line (a debugger's "stopped here" on a line start with Start == End may want that; pick one and test it).
- NIT #246 `widget/anim.go:214-218` (motion.run): `t == 1` is taken as "the Tween ended", but an Easing may return exactly 1 before the end; `running()` is then false for the remaining frames. With the built-in easings this needs the last microsecond of the duration, so no user effect today; compare against a "last call" flag if motion ever takes app easings.
- NIT #241: the task line named "comment toggle" for #241. Issue #241 does not ask for it and no such code exists on v2.1 (`grep -i togglecomment widget/` is empty). Nothing to review; say so if it was expected.
- NIT #237: #313 (filed by another reviewer) already covers the macOS Quit/OnClose ordering that touches `rootSet.quitAsked`; not repeated here.

## What I checked and found sound

- #237: slice growth during the Step loops (OpenWindow from a callback), shedClosed and retire with Post from the instance goroutine (`retired` under postMu, race run clean), serveInstance posting to a closed first window, Quit and ctx paths cancelling tasks, Access add/remove for windows opened later.
- #239: app-hidden rows and sections versus the search filter, SetPage/SetQuery/sidebar selection loop, rows added before their section is on a page.
- #240: `ord()` repair after Columns changes length, `isColumnOrder` on saved state (bounded allocation), drag versus click-to-sort, RTL drop position, resize after a reorder, StateKeeper order round trip.
- #241: mark and decoration offsets through edits (codeAdjust biases), limits (100 000 marks, 4 KiB tips, 5000 completions), MatchingBracket at text edges and with no match, go-to-line with a huge column (clamped to the line), 386.
- #242: beyond #314, the latest-then rule while the question shows, undo stack clean mark, recent queue goroutine ends, tests never touch the desktop's recent list.
- #246: paintTree Save/Restore balance with fade (0, partial, 1), Tween under ReducedMotion, CubicBezier with NaN/Inf and Newton fallback, Expander clip restore, Tabs fade when a page changes mid-fade.
- #252: every recordable key and modifier set round-trips through `shortcutSpec` -> `window.ParseShortcut` (probe, both mac and non-mac spellings), Restore limits on untrusted state, recorder takes keys before Root actions.

## Not covered

- No real desktop: nothing here ran on Windows, macOS, Wayland or X11 windows (offscreen hosts only). OpenWindow's e2e test, completion list in a native popup, file dialogs and reduce-motion from the desktop are untested by me.
- Screen reader output of SettingsView, TreeTable rows and ShortcutEditor: only read the Access code, not exercised.
- README/API.md text for these features: not compared line by line with the code; apicompat not run (post-merge, the merge gates list it as 0 breaks).
- CodeEditor: long-line chunked layout with decorations (restyleLong path) and tips timing were read, not probed. Fuzzing not run.
- One mutation run (`-run Test` for the Tween mutant, and `TestCode`) ran more of the widget package than intended; no other full-suite runs.
