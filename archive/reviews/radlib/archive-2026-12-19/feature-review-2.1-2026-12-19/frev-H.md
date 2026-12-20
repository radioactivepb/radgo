# 2.1 feature review: frev-H (radui-go, Dec 19 2026)

Reviewer: engineer-reviewer on Fable 5.2, medium effort. Base: origin/v2.1 f59ad23. Post-merge review, read from the repo diff against v2.0.0. Probes ran in a detached worktree (removed afterwards); nothing was pushed.

Overall verdict: **Changes required** for #269, #272 and #273 (one issue each); the other four are OK with low findings.

## Issues filed (radui-go, bug, milestone v2.1.0)

| Issue | Severity | Feature | What |
|---|---|---|---|
| #317 | HIGH | #273 | DiffView.SetPatch writes one '\n' per skipped line: a 48-byte patch with hunk start 1<<30 builds two 1 GiB strings (probe at 50,000,000: 100 MB kept, 479 MiB allocated) |
| #318 | MEDIUM | #272 | Touch and gesture positions skip Root.fromHost: under UI zoom a finger pans the wrong view or nothing, by the wrong distance |
| #319 | MEDIUM | #269 | TextField clear/reveal buttons ignore PointerCancel: btnDown stays set, moves are swallowed, a later release on the cross empties the field |

## Per feature

### #267 window show/hide/activate/keep-above; single instance in RunApp: OK
Read window/showhide.go, the four backends, widget/app.go glue. Wayland hide destroys the toplevel role and every later use of top/xsurf/deco is nil-guarded; present paths check hidden; Hide unlocks the pointer and closes popups first. serveInstance ends with inst.Close; a message posted after the loop ended gets Close's empty reply.
- LOW widget/app.go startInstance: when Send to the running copy fails (it hangs for 30 s, or its socket is stale) the error still matches instance.ErrRunning, so main exits silently as if the hand-over worked. The docs say only "returns an error matching ErrRunning". Fix: say so in AppOptions.SingleInstance, or return a distinct wrapped error the app can tell apart.
- Not covered: Windows and macOS backends were read and vetted only, not run.

### #269 TextField and TextArea depth: findings (#319)
- Probed: a growing TextArea (MaxLines) settles its layout in Column, Row, Row with Grow, SplitView, ScrollView and padded parents over 6 widths x 47 text lengths (no relayout loop).
- LOW test gap, widget/textinput.go buttonEvent PointerUp: replacing `if at == down` with `if true` fails no test. Add: press on the cross, release elsewhere, text stays.

### #272 user UI scale: findings (#318)
Pointer, button, scroll, drop, IME caret, popup anchors, damage rects, title bar areas and a11y bounds are converted; touch is the gap. Mutating fromHost fails TestUIScaleLayoutAndInput.

### #273 DiffView: findings (#317)
Word diff is bounded (diffMaxWordLine, diffWordWork), lines are cut at DiffMaxLineBytes, styles are clamped to the shown text, layout cache is trimmed.
- LOW widget/diffview.go pointer(): btnPress holds a row index; SetSideBySide between a press and its release on a hunk button rebuilds rows, so the release can run the action for another hunk. Fix: store the hunk index, or reset btnPress in SetSideBySide.
- NIT shownLine cuts at a rune boundary and appends "…"; a styler range that starts inside those 3 bytes splits the ellipsis into invalid UTF-8 spans (cosmetic).

### #275 sticky section headers (List, GridView), GridView sections and rename (#270): OK
Read liststicky.go, gridsections.go, the List/listvar/access changes. Headers are trimmed on SetCount, skipped by selection, type-ahead, keyboard moves and a11y actions; GridView section state is dropped with its section.
- LOW widget/gridview.go SetCount: after a shrink the cursor is clamped to count-1 but may land in a collapsed section (hidden cursor) until the next key. Fix: `if g.hidden(g.cursor) { g.cursor = g.shownFrom(g.cursor, -1) }`.
- Not covered: drag reorder across section headers, Table/Tree lists given section headers through Table.List(); inline rename in GridView only by its tests (List rename vs InsertRows is #308).

### #276 NavView, PageStack, Wizard: OK with low findings
- Hunter's note (BindSelected before pages stays on page 0): confirmed by probe (NavView shows 0, Value stays 2), judged LOW, not filed. It is documented ("as Select: values outside the destinations are ignored") and Tabs.BindSelected, the 2.0 neighbour, behaves the same (probe: tabs sel=0 value=2). The cost is a Value and a view that disagree until either changes. Fix if wanted, for both widgets together: in AddItem/AddTab, after adding, apply the bound Value's current value when it now names a page; else add one doc sentence "bind after adding the pages".
- LOW widget/wizard.go Next(): it refuses while `w.task != nil` but not while `w.pending` (first page has Work, wizard not yet in a Root). A programmatic Next() before the wizard is shown moves to page 1; page 0's Work never runs, pending stays true (attachHook only starts Work for the current page), and Back/Next stay disabled for good. Probe: `next=true cur=1 pending=true nextDisabled=true`. Fix: treat pending as busy in Next and Back (`w.task != nil || w.pending`), or clear pending in enter().
- Not covered: screen reader behaviour (marked Experimental and untested in the docs, which is accurate).

### #279 pointer lock, relative motion, custom cursors: OK
Read window/pointerlock.go and the X11 backend; cursor images are size-checked and copied, scaled cursors are capped (8x), X11 upload is chunked by PutImageRows, lock ends on focus loss, hide, close and popup grab.
- Not covered: Wayland, Windows and macOS lock backends were vetted, not read line by line; the docs already mark Windows and macOS untested.

## Checks run
- `GOOS=windows|darwin|linux go vet ./window/ ./widget/` and `GOARCH=386 go vet`: clean.
- `CGO_ENABLED=1 go test -race -short -run 'Diff|Nav|PageStack|Wizard|Sticky|Section|UIScale|Clear|Reveal|AppInstance' ./widget/`: ok. `-race -run 'Lock|Cursor|Hide|Show|Activate|KeepAbove' ./window/`: ok. `GOARCH=386 go test -short -run 'Diff|Nav|PageStack|Wizard|Sticky|Section|UIScale|Zoom|TextField|TextArea' ./widget/`: ok.
- apicompat from radlib with -dir: 0 failing, 779 compatible (5 unused allowlist lines, warnings only).
- Mutations: NavView bound.edited removed, Wizard done flag removed, List sticky pin test, fromHost, DiffView Minimal check: each fails a test. TextField `at == down`: survives (see #269).

## Cross-cutting note
The new symbols carry per-symbol "Experimental: ..." paragraphs (NavView, PageStack, Wizard, DiffView, LockPointer, NewCursor, SingleInstance). The brief says no per-symbol status markers in Stable packages; this is the same convention all 2.1 features use, so it is one decision for the lead, not a finding per feature.
