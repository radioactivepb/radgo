# Review: F2 fix branches (2026-12-17)

Reviewer: engineer-reviewer, Opus 5.5 (author: Fable 5.2). Read-only review; full diffs read from the repos (`git diff origin/v2...<branch>`), issue bodies read from the tracker.

## Verdicts

| Branch | Head | Base (origin/v2) | Verdict |
|---|---|---|---|
| radlib-go fix/f2-radlib | b3b7b35 | 2b54363 | **Approve, ready to merge.** No blockers. |
| radui-go fix/f2-radui | dde8852 | b093a4a | **Approve, ready to merge.** No blockers. |

## radlib-go fix/f2-radlib (#335-#339)

- **#335 text/highlight:** `changed` now stores the end state of the last line the edit replaced (`carry`) on the last new line. `advanceTo` sets the next line to not up to date whenever a line's new end state differs from the stored one. I checked the invariant by induction: a line marked up to date was tokenized from the stored end of the line before it. It holds for edits, partial repaints and the skip-ahead loop. `State.Equal(nil, nil)` is true, so the skip loop stops right away at fresh lines. The new `end <= l` early return only covers an edit past the table's end, which cannot happen. The random model test uses fixed PCG seeds.
- **#336 encoding/sqlite:** ASC/DESC in a table-level PRIMARY KEY no longer blocks the rowid alias. The column-constraint form `INTEGER PRIMARY KEY DESC` still does (sqlparse.go:394). `desc` has no other use.
- **#337 encoding/sqlite:** header encoding 0 is read as UTF-8, and schema format 0 is accepted. `SchemaFormat` is not used anywhere else. A 0-byte file is still `ErrFormat`, as DECISIONS.md says.
- **#338 net/punycode:** `b <= 0` matches the RFC 3492 section 6.2 fix, and net/idna inherits it. Encode never emits a leading delimiter for a non-empty basic part.
- **#339 sys/tray:** ids now count up across `SetMenu`. Root id 0 is kept, and the counter wraps past 0. `GetGroupProperties` with no ids now walks the tree. Before, it assumed ids ran 0..n-1, which is no longer true, so this sibling path was found and fixed.
- **API:** `go run ./internal/apicompat -old 2b543638 -new b3b7b35` gave 0 failing (exit 0).
- **DECISIONS.md:** all 5 lines match the code.

## radui-go fix/f2-radui (#179-#184)

- **#179:** `preeditDisplay` replaces `toDisplay(caret+1)`. It is used for both the underline and the caret inside the preedit (the second was the byte-offset sibling bug).
- **#180/#184:** `textChanged` is the single entry point for `replace`, undo/redo and `setText`. Every `ed.text =` write goes through it (grep). `CodeEditor.watch` sees every buffer change. Switching to drag by characters is sound, and release still resets `dragUnit` to 0. `RADUI_MONKEY_SEEDS=300 go test -run TestMonkeyEditors ./widget` passes.
- **#181:** group sizes are read from the formatter's output. With the default sizes (3/3 and 3/2) the bounds are the same as before, so no locale that passed before changes.
- **#182:** the `shaperDrops` set is the same as radlib font/shape `isDefaultIgnorable`. The gap fill and `Index` walk the same grapheme boundaries, so every boundary that `Index` tries has a caret position.
- **#183:** the old truncate set held literal U+2028/U+2029 (checked with od). The new one is the same set plus `\v\f`. `oneLine` is updated to match.
- **API:** `apicompat -dir <radui> -old b093a4ae -new dde8852` gave 0 failing.
- **DECISIONS.md:** accurate. The monkey-test line says "fails at seeds 166 and 211 ... needs an issue". That is out of date on the branch head, but the later #184 line on the same branch says it is fixed (non-blocking).

## Tests run (detached worktrees, removed afterwards)

Environment: `GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOTOOLCHAIN=go1.26.12 GOTMPDIR=$(mktemp -d)`, linux/amd64 only.

- **radlib @b3b7b35:**
  - `go vet` and `go test -count=1` on text/highlight, encoding/sqlite, net/punycode, net/idna and sys/tray: all ok.
  - `-race` on highlight and tray: ok.
  - `go test -short` on direct importers (net/psl, net/url, highlight/grammars, highlight/themes): ok.
- **radui @dde8852:**
  - `go vet` and `go test` on ./text and ./widget: ok.
  - `go test -short ./...`: ok.
  - `-race -short` on widget and text: ok.
  - Monkey tests: 1.6 s and 1.0 s, fixed seeds.
- **radui against the radlib branch** (temporary `-modfile` replace to the radlib worktree): `go test -short` on widget/..., text/... and window/... all ok, including widget/syntax, which uses the Highlighter.
- **Not tested:** Windows, macOS, a real SNI host or a real IME.

## Non-blocking notes

- radui `editor.fromDisplay` ignores the preedit in password fields (an older bug, not part of this change). It does not panic: the result is snapped inside the text.
- ws `/root/work/radui-go`: during the review I briefly moved HEAD to origin/v2 by mistake and then restored `main`. Nothing was modified.
