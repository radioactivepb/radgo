# Release review: radlib-go v1.3.0 and radui-go v1.3.0

Reviewer: engineer-reviewer (Opus 5.5, high effort), 2026-12-15. Read-only review.
Reviewed: radlib-go origin/main **3832f2f** and radui-go origin/main **46b8e59** (detached worktrees ~/work/rr-radlib, ~/work/rr-radui).

## Verdict: Ready with fixes

The code is ready: no API breaks, every gate is green on both repos, and the radui go.mod pin is good. The release notes, CHANGELOGs and smoke kit still describe radlib #51/#15 and radui #157 as open 1.3.0 items. Fix findings 1-3 (text only) before tagging. Findings 4-7 are small and can be fixed at tag time.

## Gates (all pass)

| Check | radlib 3832f2f | radui 46b8e59 |
|---|---|---|
| apicompat v1.2.0 -> main | 0 failing, 0 additions | 0 failing, 3 compatible additions |
| gofmt -l (non-testdata) | empty | empty |
| go vet ./... | pass | pass |
| go build linux/{amd64,arm64,386}, windows/{amd64,arm64,386}, darwin/{amd64,arm64}, CGO_ENABLED=0 | all pass | all pass |
| go test -short -count=1 ./... (linux/amd64) | pass | pass |
| CGO_ENABLED=1 go test -race -short on packages changed since v1.2.0 | pass (60 pkgs) | pass (9 pkgs) |
| git status after tests | clean | clean |

radui API additions: `a11y.TextLine.XStart` (field), `(*widget.CodeEditor).Find`, `(*widget.CodeEditor).ReplaceAll`. radlib adds no exported API.

## Findings

1. **Medium (fix before the radlib tag). radlib notes and CHANGELOG still list #51 and #15 as open v1.3.0 gaps.** Both issues are open with no milestone (moved off v1.3.0 today). The open v1.3.0 issues are now only #185, #50 and #49.
   - `radlib-go/release/v1.3.0-notes.md:52`: drop "#51 and #15 (cad/dwg calibration and lineweights)" and change "All five are **untested**" to "All three are **untested**". Optionally add: "#51 and #15 (cad/dwg calibration) were moved off v1.3.0 and are still unverified."
   - `radlib-go/CHANGELOG.md:7`: change "(#185, #50, #49, #51, #15)" to "(#185, #50, #49)".
   - Also at :52, #297 sits under the heading "open on the v1.3.0 milestone", but it has no milestone. Reword it to "Also open, not on the milestone: #297 ...".

2. **Medium (fix before the radui tag). radui notes and CHANGELOG still describe #157 as a 1.3.0 gap waiting on a design decision.** #157 is closed, milestone v2.0.0. The remaining half was fixed on v2 in abe129b and ships in 2.0 (issue comment, Dec 15 11:28).
   - `radui-go/release/v1.3.0-notes.md:60`: replace the line with: "#157 is only partly fixed in 1.3.0: server `new_id` and `delete_id` ids are checked, but a `delete_id` for a live client object still frees it. The rest is fixed on the v2 branch and ships in 2.0.0."
   - `radui-go/release/v1.3.0-notes.md:37`: change "(#157, partly, see Known gaps)" to keep its pointer, which now leads to the corrected line. No change is needed if line 60 is fixed.
   - `radui-go/CHANGELOG.md:7`: remove "#157" from "Real-machine checks still open: #94, #61, #81, #109, #85, #157". Keep "#157 only partly fixed" earlier in that line.

3. **Medium (fix before Josh runs it). The smoke kit has stale lines** (`radlib-go/testing/v1.3.0-smoke-tests.md`):
   - `:5`, `testing/runners/run-smoke.sh:18-19` and `testing/runners/run-smoke.ps1:22-23` pin radlib 0215e9f6 and radui 353b755b. Main is now radlib 3832f2f and radui 46b8e59. Between radui 353b755b and 46b8e59 only docs changed. Between radlib 0215e9f6 and 3832f2f the only code change is the compress/lzma encoder fix (#328, plus btstep_test.go); the rest is docs and the kit itself. Either re-pin to the tag commits, or add after :5: "radlib main after 0215e9f6 adds only the compress/lzma encoder fix (#328), which has unit tests and no smoke item."
   - `:102` (F10 "radui #157 #20") and `:113`: these still work, because the merged half of #157 is in 1.3.0. Optionally reword to "radui #157 (first half; the rest ships in 2.0)".
   - `:711`: "radui #157, second half ... waits for a design decision" is wrong. Replace it with "fixed on v2 (abe129b), ships in 2.0.0; not part of 1.3.0."
   - `:709`: "radlib #51 and #15" needs "(moved off v1.3.0)" added, so they don't read as 1.3.0 gaps.

4. **Low. radui Behavior changes leaves out #138.** DECISIONS 2026-12-15 records "an empty non-nil MenuItem.Submenu means no submenu (#138)" as Josh-approved behaviour. Fixes (:27) mentions it, but `## Behavior changes` (:46-55) does not. Add: "- An empty, non-nil `MenuItem.Submenu` is treated as no submenu (#138)."

5. **Low. The ranges and commit counts are out of date.** `radlib-go/release/v1.3.0-notes.md:5` says "main 74130d8 (126 commits)" (now 134 at 3832f2f), and :11 says the apicompat run was on 74130d8. I re-ran it on 3832f2f: same result, 0 failing, 0 additions. `radui-go/release/v1.3.0-notes.md:3` says "64 commits" (now 67). Update both to the tag commit when tagging. The radlib notes' gates paragraph (:3) also needs filling in at tag time.

6. **Low (optional). radlib CHANGELOG.md:7 does not mention the high-severity LZMA encoder fix (#328).** The notes do. Suggest "... bug hunt 4 (#299-#327) fixes and the LZMA encoder fix (#328) ...".

7. **Info. The radui go.mod pin is correct.** `v1.2.1-0.20261215091526-0215e9f651fd` is radlib main 0215e9f, which has all the hunt-3/4 and text/buffer (#115) changes. radui does not import compress/lzma, so the only later code change does not matter to it. radui builds and tests green against this pin. At release, re-pin to `v1.3.0` (`go get git.radon.win/radon/radlib-go@v1.3.0 && go mod tidy`). Then rerun build, vet and test, and fix line 3 of the radui notes, which describes the pseudo-version.

## Spot-checks that passed (no action)
- CodeEditor.Find/ReplaceAll: the signatures match the notes (widget/codefind.go:105, :159). A nil re finds nothing and returns 0. Find searches a line at a time without copying the buffer. The ReplaceAll godoc gives its cost on large buffers.
- a11y.TextLine.XStart (a11y/a11y.go:268): zero means X starts at Start, as before. TextLine has only exported fields, so the note that unkeyed literals will not compile is accurate. apicompat counts the field as compatible, which follows the Go 1 convention.
- #147: `replaceKeep` now clears readOnly around `replace`, and a replace that changes nothing returns before the caret, anchor or undo history are touched (widget/editor.go). The docs say so. This matches the notes.
- #148: `oneLine` (widget/editor.go:367) is applied to typed and pasted input, IME input, a11y SetValue/insert (access.go:585), SetText and Replace. This matches "from every input path". Nit: notes :49 lists CR, NEL, U+2028 and U+2029 but not LF/CRLF, which also become one space.
- radlib behaviour changes checked against the code: odf ErrTooLarge text, xlsx maxFormatCode 1024, woff 1032:1, jose/cose 16384 bits, http3 maxInterim 100, ssh known_hosts 1 MiB line, highlight maxNest 1000. All match. Every DECISIONS 2026-12-15 radlib behaviour line appears in the notes.
- Diff skim since v1.2.0, non-test .go files in both repos: no new fmt.Print, println, log.Print, TODO, FIXME or panic(. The new test file writes I sampled (net/ssh, sys/autostart, sys/fswatch, storage/kv, apps/notes) go to t.TempDir paths, and the worktrees were clean after the test and race runs.

## Not verified
- radui CI's GOARCH=386 `go test` step and the darwin/windows test runs (I ran linux/amd64 tests only; the other targets were build-only).
- No real-machine runs. The smoke kit has not been run by Josh.
- I checked the new test file writes in sampled files only, not every test.
