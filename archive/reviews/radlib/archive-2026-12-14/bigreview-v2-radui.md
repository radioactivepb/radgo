# Big review: radui-go v2 vs main

Reviewer: engineer-reviewer (Opus 5.5), 2026-12-14. Brief: ~/work/rules/bigreview.md.
Scope: `git diff origin/main...origin/v2` (v2 9d3b6c4, main merge base via 179105d), leaving out the mechanical `/v2` import rewrite and go.mod/go.sum. Covered: the locked breaks as built (#97 Tree.Label, #119 radlib-go/v2, #120 Grid.ColGrow, #121 NewDialog), CommandPalette (#118), TabBar reorder (#117), SpinBox locale (#123), apps/notes, README/PLAN/DECISIONS/api-breaks.txt.
Fix branch: `review/v2-big` off origin/v2 (pushed, c17814a).

## Verdict

**Approve with fixes.** The four locked breaks match the lock list exactly: apicompat shows 3 allowed API breaks plus the module line, 0 failing, and no break outside the list. NewDialog's rebuild of Alert, Confirm and Prompt keeps their behaviour. apps/notes matches radlib v2's `notify.New` and `tray.New` contracts. The new widgets work, but I found two real bugs (CommandPalette sizing, TabBar drag after Insert/Remove) and a README snippet that corrupts the app's data. I fixed all three on the branch. Still open: a screen-reader gap in CommandPalette, and **radui has no 2.0 release notes**.

## Findings

| # | Sev | File:line (v2) | What | Fix |
|---|-----|----------------|------|-----|
| 1 | High (docs that lie) | README.md:373 (TabBar reorder snippet) | `docs = slices.Insert(slices.Delete(docs, from, from+1), to, docs[from])` reads `docs[from]` after Delete has shifted the slice. Moving tab 0 to 2 in a,b,c,d gives b,c,b,d: it duplicates one document and loses another. Apps will copy this line. | **Fixed** 1d806d2: read `d := docs[from]` first. The same snippet is now on `OnReorder`'s doc. TestTabBarReorderSnippet tries every from/to pair. |
| 2 | Medium | widget/commandpalette.go:186-196 (refilter) | The list's height (MaxRows × row height) is set in refilter, which runs while the palette is detached. With no theme, List falls back to 28 px rows, so it is right only when ControlHeight is 30 (the test theme). At ControlHeight 44 the palette showed 5.3 rows instead of 8, and the height did not follow SetTheme. | **Fixed** 8d72c28: `sizeList()` also runs in Measure. TestPaletteRowsFollowTheme fails without the fix. |
| 3 | Medium (a11y) | widget/access.go List.Access; commandpalette.go | Result items left out the shortcut and the Disabled state that menu items expose (access.go menu items: Description and Disabled). A screen-reader user could not tell a disabled command from an enabled one. | **Fixed** 8d72c28: an unexported `List.accessHook`, alongside ListOf's hooks, is set by the palette. TestPaletteAccessRows. |
| 4 | Medium | widget/tabbar.go Insert/Remove | A drag holds the pressed tab's index. If Insert or Remove runs during a drag (for example, the app closes a tab on a timer or remote event), the release moves the wrong tab: dragging b in abcd after `Insert(0,"z")` moved a. | **Fixed** c17814a: Insert and Remove call `cancelDrag()`. TestTabBarRemoveDuringDrag fails without the fix. |
| 5 | Medium (a11y, not fixed) | widget/commandpalette.go:89 | Keyboard focus stays in the search field, and Up/Down only change the hidden List's selection. radui's a11y layer has no active-descendant or announcement path for that, so Orca and VoiceOver say nothing while the user arrows through results. They only hear the field's text. | Needs design, so it is not a small fix. Options: (a) add an additive a11y "active descendant" (AT-SPI `ActiveDescendantChanged` on the list, with the macOS announcement path already in nsax_darwin.go); or (b) for now, set the field's accessible Description to the selected command's title, so ATs re-read it. Mark CommandPalette's screen-reader support "untested/partial" in the 2.0 notes. |
| 6 | Medium (API consistency, documented) | widget/tabbar.go OnReorder vs list.go OnMove/MoveRows | `TabBar.OnReorder(from, to)` gives `to` as the tab's **new index**. `List.OnMove(rows, to)` gives `to` as a **gap counted before the move**, and `MoveRows` takes that gap. Using `MoveRows(docs, []int{from}, to)` for tabs is off by one when moving right. Changing this is not a break (additive API on v2 only, not released), but the lock forbids nothing here and the DECISIONS line chose the index form. | **Documented** 1d806d2 (OnReorder doc, README, DECISIONS). Optional before 2.0 (Josh/lead): switch OnReorder to the gap form to match List. It is unreleased, so it is not an API break. |
| 7 | Medium (docs missing) | release/ | **No release/v2.0.0-notes.md exists.** README has the `/v2` go get line and the NewDialog/CommandPalette/TabBar text. api-breaks.txt is right. PLAN.md's 2.0 section left out #97, #117, #118 and #123. | PLAN fixed in 18d4962, which also records that the notes are missing. engineer-release must write 2.0 notes: the 4 breaks with migration lines, the radlib-go/v2 requirement, the additive items, the radlib 2.0 behaviour changes apps see (CallTimeout zero value), and "untested on real machines" for everything new. |
| 8 | Low (docs) | DECISIONS.md:221 (Josh's lock line) | It lists "#119 (Grid.Grow), #120 (NewDialog buttons), #121 (radui v2 imports radlib-go/v2)". The real issues are #119 radlib/v2, #120 Grid, #121 NewDialog. | Correction line appended (18d4962). I did not edit Josh's line. |
| 9 | Low (docs) | DECISIONS.md:216, 228 | Two lines are stale. #119 says notes bounds `notify.New` by a 5 s ctx, but 31589c1 passes Background plus a zero CallTimeout. #123 says "a group separator counts only with 2+ digits after it", but c3c38a8 made the last group exactly 3. | Correction lines appended (18d4962). |
| 10 | Low | widget/commandpalette.go:341 | In an LTR layout the title is laid out with `Dir: bidi.LeftToRight` forced. A Hebrew or Arabic command title in an English UI gets LTR paragraph direction, and punctuation lands in the wrong place. | Use the first-strong rule as TextField does (DECISIONS feat/27 S1), or leave Dir unset. |
| 11 | Low | widget/commandpalette.go:416-430 | `MenuCommands` snapshots `Disabled` and drops `Checked`. A palette built once and reused shows stale enabled states, and toggle items lose their state. | Doc: call `MenuBar.Commands()` each time before `ShowCommandPalette`. A Checked suffix could be added later. |
| 12 | Low | widget/tabbar.go:424 | Releasing any button ends a left-button tab drag and applies it (left drag, then a right click, drops there). List has the same shape. | Apply only on `e.Button == ButtonLeft`. Cancel on other buttons. |
| 13 | Low | widget/calendar.go:240 via spinfmt.go:187 | A detached SpinBox with LocaleFormat resolves the locale from `LC_TIME`, not `LC_NUMERIC`. It is reformatted on attach (ThemeChanged), so the effect is brief. | Pass the category, or ignore. |
| 14 | Low | widget/spinfmt.go:72, parse | Swiss `’` grouping: if the user types ASCII `'`, both the locale parse and the ASCII fallback fail and the value reverts. Middle groups of 2 digits are accepted in every locale ("1,23,456" in en-US gives 123456). | Accept U+0027 for U+2019 and U+2018. Harmless otherwise. |
| 15 | Nit | widget/spinfmt.go:104 | The comment said the *last* decimal separator splits. The code uses the first, and a second one fails. | **Fixed** 8d72c28. |

Checked and fine:
- **#97:** Tree.Label is removed, RowLabel is the only row namer, and no docs mention the old field.
- **#120:** Form uses ColGrow, `grid.Grow = 1` is Base.Grow (TestGridGrowIsBase), and no stale `Grid.Grow` docs remain.
- **#121:**
  - AddButton and AddCancelButton close the dialog. The rebuilt Alert, Confirm and Prompt close before the callback (a double Close is a no-op, since Root.Pop ignores a layer that is gone). Default goes to the first primary button and Escape goes to the cancel button, as before.
  - The notes shortcuts dialog and the examples custom dialog are migrated. The root.go OnClose example uses the new form.
- **#119:** the go.mod pin is radlib v2 79be488. In apps/notes, `notify.New(context.Background(), &…)` matches radlib v2 notify.New's doc: each backend gets 5 s when ctx has no deadline and CallTimeout is 0. `tray.New(ctx, &…)` is right too.
- **CommandPalette:** focus is trapped in its layer (focusScope), Escape and click-outside close it, Run is called after close, and RTL row layout is mirrored.
- **TabBar:** drag works in RTL through logical coordinates, the Escape no-restart is fixed, and Ctrl+Shift+Page Up/Down stay in logical order.
- **SpinBox:** opt-in, the zero value is unchanged, ThemeChanged reformats only text the user has not edited, and the Arabic sign comes from CLDR.

## What I fixed (branch review/v2-big, pushed)

- 8d72c28 widget: CommandPalette sizes its list by the theme's row height, and results expose shortcut and disabled state (findings 2, 3, 15)
- 1d806d2 docs: the TabBar.OnReorder snippet read docs[from] after Delete had shifted it (findings 1, 6)
- 18d4962 docs: v2 PLAN lists #97, #117, #118 and #123 and notes that the 2.0 notes are missing; DECISIONS corrections (findings 7, 8, 9)
- c17814a widget: TabBar Insert and Remove end a tab drag (finding 4)

## Gates (on c17814a unless noted; HOME and XDG_* redirected, DISPLAY, WAYLAND_DISPLAY and DBUS unset)

- `CGO_ENABLED=0 go build ./...`: ok. `GOOS=darwin GOARCH=arm64` and `GOOS=windows` builds: ok.
- `CGO_ENABLED=0 go vet ./widget/ ./apps/notes/...`: ok.
- `CGO_ENABLED=0 go test -short -count=1 ./...`: all ok (no failures).
- `CGO_ENABLED=1 go test -race -count=1 ./widget/`: `ok … widget 371.024s`. On 8d72c28, apps/notes and brand under -race: ok.
- `CGO_ENABLED=0 GOARCH=386 go test -short -count=1 ./widget/`: `ok … 45.030s`. apps/notes under 386: ok (on 8d72c28).
- apicompat, from a radlib v2 79be488 worktree: `go run ./internal/apicompat -dir ../rev-v2-big -only-breaks` gives `summary: 0 failing, 3 allowed, 0 experimental (not failing), 145 compatible; allowlist: 1 behaviour-only lines (not checked), 0 unused API lines` (allowed: Tree.Label, Grid.Grow, NewDialog).
- New tests fail without their fixes: TestPaletteRowsFollowTheme (224 vs 336), TestPaletteAccessRows, TestTabBarRemoveDuringDrag (insert case).

Not run: anything on a real machine. CommandPalette, TabBar drag and SpinBox locale are untested with Orca, VoiceOver, Wayland, macOS and Windows.
