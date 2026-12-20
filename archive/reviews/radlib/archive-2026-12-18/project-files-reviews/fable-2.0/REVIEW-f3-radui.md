# Review: radui-go fix/f3-radui (e92035a) against origin/v2 (499a558)

Reviewer: engineer-reviewer, Fable 5.2 (author: Opus 5.5). 2026-12-17. Read-only review.

## Verdict: Changes required (one blocker, a 3-line fix; everything else is fit to merge)

## Blocker

**B1. #203 sibling path: New Note after a failed save edits the unsaved note and leaves a stray file.** `apps/notes/app.go:770-782` (`newNote`).
`newNote` calls `flush`, then `store.Create`, then `open(rel)`, then `a.editor.Focus(); a.editor.Select(2, 2+len("Untitled"))`. With the new guard, `open` returns early when `saveErr != nil`, but `newNote` does not know: it has already created `Untitled.md` on disk (a second press makes `Untitled 2.md`, and so on), and it then selects bytes 2..10 of the note that failed to save. The user pressed Ctrl+N to type a title; the first key replaces eight bytes of the very text the fix is meant to protect. The issue names New Note as one of the affected paths.
Confirmed with a throwaway test (same set-up as `TestOpenAfterFailedSaveLosesEdits`, then `a.newNote()`): returned `"Untitled.md"`, `cur="sub/a.md"`, `saveErr` set, selection `2,10` in `"alpha\nan hour of typing\n"`, `Untitled.md` present in the folder.
Fix: in `newNote`, after `a.flush()`, `if a.saveErr != nil { return "" }` (before `Create`); or have `open` report whether it opened and return before Focus/Select. Add a test: after a failed save, `newNote` returns "", creates no file, and leaves the editor's text and selection alone.

## Should fix (not blocking)

- `apps/notes/app.go:419-432` (`mayClose`): every close request while the save keeps failing pushes another Confirm dialog (close button pressed twice gives two stacked dialogs). Keep the dialog and return early if it is showing. No test covers `mayClose`/quit or the `chooseFolder` guard; only `open` and the stale `saveErr` are tested.
- `widget/root.go:856-858` comment says a commit queued by the cancel handler "is delivered after the tree change". The hold only spans the one `Event` call, so `release()` delivers it inside `forget`, mid-detach, unless the caller already holds. No built-in handler queues a commit on PointerCancel, so no bug today; correct the comment. The DECISIONS line for #202 is worded accurately.

## Per issue

| # | Result | Notes |
|---|---|---|
| 194 | Closes (trace) | `heldRelease` looks for the exact button first, then left-up ends a held right press. Traced: [L,R]+leftUp -> L; [R(ctrl-click)]+leftUp -> R; [L]+rightUp -> none. `leave()` condition unchanged. `TestHeldRelease` compiles for darwin/arm64; not run (no Mac). |
| 195 | Closes (trace) | `takePosted` after the drain and before the return test, same place as wayland/x11/win32; it takes `pmu`, so safe against `Post` from other goroutines. E2E test is gated by RADUI_E2E; not run. |
| 196 | Closes | Cells from date parts via noon + `dayOf`; Selected/Today/Cursor/`cellOf` compare dates. Key navigation goes through `moveCursor` -> `dayOf`, so it was already safe. |
| 197 | Closes | `Copysign(Step, Max-Min)`; doc updated. |
| 198 | Closes | NaN/Inf rejected on both the locale and plain parse paths. |
| 199 | Closes | Move drops a drag whose column is gone; press bounds `edgeAt`/`colAt` by `len(Columns)`. Up/Cancel never index Columns. |
| 200 | Closes | Drag ended and `pressRow` cleared on a count change only (DECISIONS states the same-count choice). |
| 201 | Closes | SpinBox stops on PointerCancel and the repeat does not re-arm when `press` was cleared in OnChange; RichText drops drag and pressed span. |
| 202 | Closes | `forget` clears capture, then sends PointerCancel. Checked all built-in PointerCancel handlers (List, TabBar, Table, SplitView, scroll bars, SpinBox, RichText): none re-enters the tree or calls app code. Other cancel sites clear `capture` before detach, so no double cancel. |
| 203 | Partly | `open`, quit, close button, folder change and stale `saveErr` are fixed; delete of the open note still proceeds (cur is cleared first, intended). New Note is not: B1. |
| 204 | Closes | Same Root: no-op; other Root: closed there first; stale layer (popped by other means): new layer. `Close` clears `d.layer`; the only other reader (`access.go:514`) is nil-safe. |

## Evidence (linux/amd64, go1.26.12, detached worktree of e92035a, removed afterwards)

- `go build ./...`, `GOOS=windows go build ./...`: ok. `go vet ./widget ./window ./apps/notes`: clean. `GOOS=darwin GOARCH=arm64 go vet ./window` and `go test -c ./window`: ok.
- `go test -count=1 ./widget ./window ./apps/notes`: ok (62.2s, 0.5s, 0.7s).
- `go test -count=1 -race -short ./widget ./window ./apps/notes`: ok (551s, 2.1s, 3.9s), run once.
- New tests alone (`-run 'F3|Fable3|TestMonkeyRich|Bughunt' ./widget`): ok, 12.5s; random input is seeded (`rand.NewSource(seed)`), no sleeps or wall-clock waits.
- `go run ./internal/apicompat -dir <worktree> -old origin/v2 -new e92035a` (radlib-go): 0 failing, 0 compatible additions on linux/amd64, linux/386, darwin/arm64, windows/amd64. No exported API change. (Three unused allowlist lines are warnings that predate this branch.)
- gofmt clean; go.mod/go.sum unchanged; no cgo, no new dependency.
- DECISIONS.md: the eight new lines match the code.

## Not verified

- #194 and #195 at run time on macOS (trace and cross-compile only). `TestHeldRelease` and `RADUI_E2E=1 TestCocoaPostWakesE2E` need a Mac run before release.
- Whether each new widget repro test fails without its fix (not re-run against origin/v2).

## Next

engineer-senior: fix B1 with a test on fix/f3-radui, then back to review (notes package only). engineer-qa: run the two cocoa tests on a real Mac.
