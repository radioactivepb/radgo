# Hand-off: radlib-go and radui-go

Both repos carry the same file. It holds a short "Start here", the work that stopped mid-way, and how to get access. Standing rules and decisions are in DECISIONS.md, roles in TEAM.md. To-do items live in Forgejo issues and milestones, not in markdown.

## Start here

### State at Dec 14, 2026, 8:45 AM CT (lead going idle on Josh's word)

- **Heads.** radlib main 78de2ace, v2 22029d60. radui main f490ae3, v2 77ea005, which pins radlib v2 22029d6. All four have passed the gates: build, vet, short tests, 386 short, and apicompat with 0 failing.
- **Done today.**
  - Bug hunt 2 is done. Reports are in /mnt/project-files/reviews/bughunt2-*.md: 35 findings, all fixed with regression tests, reviewed, and merged to main and v2.
  - The big review is done (reviews/bigreview-*.md). The v1.2.0 and v2.0.0 notes were rewritten.
  - The unfreeze items are merged to v2: radlib #178, #213 encoding/ics, #214 sys/trash with Move(ctx, path), and #120 linux/arm64 ffi (qemu only). radui #117, #118 and #123.
  - Also merged: radlib #54 tests (main), review lows, sys/win32 CoInitializeEx export (v2), and radui #104 docs.
- **Held for v1.2.1 (do not merge before the v1.2.0 tag).**
  - radui `feat/115-editor-big-files` is approved.
  - radui `feat/115-big-files-2` needs changes:
    - an a11y design fix: long-line clipped TextLine.Start breaks AT-SPI line reading. The proposal is an additive `a11y.TextLine.XStart`.
    - a ReplaceAll cost decision.
    - the nil-pattern fix from reviewer commit 2445cca in the reviewer worktree, which auto mode blocked from being pushed.
  - radlib `fix/115-buffer` (76425366) is approved and must merge first; then re-pin radui.
  - Reviews: reviews/radui-go-feat-115-*.md, reviews/radlib-go-fix-115-buffer.md.
- **Follow-ups not done.**
  - radui v2 `window/com_windows.go` can switch to radlib `win32.CoInitializeEx`.
  - `asm_test` should cover the fakecgo .s files.
  - TestStaticWithoutDynlink should skip under PIE.
  - CI has no arm64 qemu job.
  - CommandPalette has no `Command.Checked` or live Disabled (needs API).
  - radui 2.0 release notes do not exist yet.
  - radui #76 is retitled to 3 low X11 items.
- **Next.** Josh's smoke tests (testing/v1.2.0-smoke-tests.md, needs refreshing with today's manual steps) → v1.2.0 tag plan (radlib v1.2.0, radui re-pin + v1.2.0) → pre-2.0 testing list → 2.0.

**Lead state (2026-12-14 ~1:30 AM CT; next lead starts here).**
- **State:** radlib main 4ede687, radui main 15feb36 (checked 2026-12-14 by the v1.2 readiness review): v1.2.0 content complete (includes the former v1.1.1 fixes; no v1.1.1 release or tag), waiting on Josh's smoke tests, then release gates and tags. radlib v2 d645313, radui v2 2f4126a: the 2.0 locked breaks are all done; fold-ins net/socks, net/netrc, auth/sasl, net/ftp, sys/pty, encoding/terminfo and text/vt are merged into v2. radui v2 requires radlib-go/v2 and its CI apicompat clones radlib v2. Branch setup (DECISIONS 2026-12-13 3:40 PM CT): long-lived `v2` in each repo, module path `/v2`, 2.0 branches `v2-<issue>-<slug>`; merge main into v2 after each 1.x batch (main's side of conflicts, then re-run the `/v2` import rewrite).
- **Standing rules from Josh, Dec 13-14** (full text in DECISIONS.md; the older rules below still hold except where noted):
  - **FEATURE FREEZE** in both repos: only finish v1.2.0 and 2.0, plus bug-hunting reviews and fixes. Tags only on Josh's yes.
  - **Smoke tests only for 1.x releases** (one list: project file `testing/v1.2.0-smoke-tests.md`). Before 2.0: a thorough bug hunt, every bug it finds fixed and merged into 2.0 before the tag.
  - **The `idea` label is the single place for feature ideas.** Nothing new goes on a release milestone during the freeze.
  - **2.0 API breaks are LOCKED** (project file `reviews/v2.0.0-api-break-list.md`; radlib #192 #195 #222, radui #97 #119 #120 #121). No other breaking change goes into 2.0.
  - **Fold-in PRs from other projects (RadTerm, gurl, ...):** contributors only hand code over. The team pulls each into a side branch `v2-<pr>-<slug>` off v2, reworks it to our API itself, keeps it rebased on v2 regularly until the freeze lifts, and merges into v2 only.
  - **EFFICIENCY is top priority:** run independent work in parallel; use the cheapest model that fits (Sonnet or Haiku for mechanical work, nits, docs and small reviews; Opus only for genuinely hard work); NO Fable unless a release is about to ship and it is absolutely needed (Josh, Dec 13 11:24 PM CT; this replaces the older Fable rule); don't redo work or re-read what this file covers; keep review and CI loops tight.
- **Open:** Josh's smoke tests (v1.2.0, including the former v1.1.1 items radlib #185 #50 and radui #61 #81 #109 #85); follow-up branches fix/fileop-fold-nits, v2-219-vt-followup, v2-218-ftp-nits and radui fix/repin-radlib-main may be in flight. The CI runner is root without CAP_SYS_ADMIN (tests needing mount namespaces must skip on EPERM). `-race` needs CGO_ENABLED=1.
- **Next:** after Josh's smoke results, fix what he finds; release gates; tag plan (radlib v1.2.0, then radui re-pin to it + v1.2.0; radui go.mod pins a radlib main pseudo-version until then); then the pre-2.0 bug hunt. Draft notes: `release/v1.2.0-notes.md`.
- **Lead workflow:** one branch per slice; full `go test -short ./...`, `-race` + `GOARCH=386 -short` on touched packages and apicompat before each push; `.git/info/attributes` has `DECISIONS.md merge=union` and `PLAN.md merge=union`. Reviews and reports are in project files `reviews/`.

**Released (2026-12-13, Josh's yes): radlib v1.1.0 (460f64b) and radui v1.1.0 (8d8d2b4); v1.0.1 tags: radlib 98e23be, radui 7f61578.** Josh folded v1.1.1 into v1.2.0 (2026-12-14, 1:05 AM CT): the v1.1.1 milestones (radlib 48, radui 49) are closed and their items moved to v1.2.0; there is no v1.1.1 tag. Last tags: radlib v1.1.0, radui v1.1.0 (and v1.0.1).

**Tracking work (Josh, 2026-12-10; every lead, now and later; full text in DECISIONS.md "Tracking work"):**
1. **Issues are for bugs and fixes.** File every known bug as an issue. Teams on other repos open issues here when they hit bugs in radlib or radui. Check for new issues at session start and regularly, investigate, fix, and put each one on a milestone.
2. **Milestones are for future work.** Each release or goal is a milestone, with its features and goals listed under it. Milestones are how progress is measured.
3. **Issues and milestones are how Josh directs the work.** The project lead triages, prioritizes and assigns them. Keep them current as work moves: add items when found, comment with the branch while in flight, close with the commit when merged.
4. **Labels:** bug, security, feature, needs-josh, blocked.
5. **Security:** both repos are private, so security bugs are ordinary issues with the security label. If a repo goes public, keep unshipped security issues private until the fix ships, then disclose.
6. **Docs:** this file is for halted work plus this short section. TASKS.md is retired.
7. **Lead handoff at about 350K tokens of context** (Josh, 2026-12-10). Keep this file current during a sprint, not only at handoff.

Milestones: [radlib-go](https://git.radon.win/radon/radlib-go/milestones) (v0.5.1, v1.0.0, v1.1.0 done; v1.2.0 and 2.0 open), [radui-go](https://git.radon.win/radon/radui-go/milestones) (same). Every tag needs Josh's explicit yes. The 1.0 plan is in `release/v1.0.0-plan.md` (historical; same file in both repos).

**CI notes (2026-12-12):** keep `-race` jobs to one or two per runner host and batch merges into one push. Cancel a run: `POST /api/v1/repos/radon/<repo>/actions/runs/{id}/cancel` with header `Authorization: token $RADON_GIT_TOKEN` returns 204; `{id}` is the run's `id` from `GET /actions/runs`, not its web number. Job logs: `GET /actions/runs/{id}/jobs`, then `GET /actions/jobs/{job_id}/logs`. CI jobs have a 25 min limit, `go test -race -timeout 20m`; the heaviest tests use smaller inputs under `testutil.RaceEnabled`. Docs-only changes are skipped by `paths-ignore`.
**No leftover test files (#172, Josh, standing, all repos):** tests use `t.TempDir()`/cleanup that runs on failure, write nothing outside their temp dir, and redirect HOME/XDG_* for tools they start.
**No fixed wall-clock bounds in tests** (#143).

**Long-term direction (Josh, 2026-12-11):** desktop only until 2.0. A far-off stretch goal is a Go application framework built on radlib + radui, in the spirit of Laravel. Don't build toward it now. Where it costs nothing, prefer API choices that keep that option open (DECISIONS.md, 2026-12-11).

**32-bit is required (Josh, 2026-12-11 5:43 PM CT):** this reverses the 64-bit-only rule from earlier that day. `GOARCH=386` build, vet and `go test -short` are in CI and the release gate, and must pass for 1.0. sys/ffi has a linux/386 backend since #161 (v1.2); CI installs libc6:i386.

**Doc-only changes need no CI (Josh, 2026-12-11 ~8:22 PM CT).** Code changes still go through CI.

**Delete merged branches (Josh, 2026-12-11 about 6 PM CT):** server storage is low. Delete each branch on the server right after it merges, app-team PR branches included.

**Issues and milestones are the tracker (Josh, 2026-12-11 about 6:10 PM CT, firmly):** every piece of work, by every lead and worker, has an issue or a milestone item that is kept current, so Josh can check progress there without asking. Reviews set the labels "review: ready to merge" or "review: changes requested" on PRs.

**App projects contribute by PR (Josh, 2026-12-11 5:20 PM CT; fold-in process since Dec 13-14 above):** RadTerm and other app projects (gurl, radlux, radlink, icloud-mount, RadMusic) send library pieces as PRs to radlib/radui. Never copy code from app repos; wait for the PR and review it. Work closely with the RadTerm lead through PRs and issues in each other's repos. #52 is a candidate list only.

## Halted work

None. See "Open" under the lead state above for branches that may be in flight.

## Git access (read first)

The token for git.radon.win is in the environment variable `RADON_GIT_TOKEN`. Use it through a git credential helper that reads the variable when git needs it:

```
git config --global credential.https://git.radon.win.helper '!f() { echo username=x; echo "password=$RADON_GIT_TOKEN"; }; f'
git ls-remote https://git.radon.win/radon/<repo>.git main   # check access
```

- Clone with the plain URL `https://git.radon.win/radon/<repo>.git`. Never put the token in a remote URL, a file, a commit or a message, and never print it or a remote URL.
- For Go module fetches, also set `GOPRIVATE=git.radon.win GOPROXY=direct`.
- If access fails, check that `RADON_GIT_TOKEN` is set (`[ -n "$RADON_GIT_TOKEN" ] && echo set`), clear any stored credentials for git.radon.win, and try again. If it still fails, tell the PM.

## Token rules (Josh; every team and project)

1. Fresh context: hand off at about 350K tokens of context (Josh, 2026-12-10; was 150K). At a clean point, update this file and the issues, push, and start a fresh lead from this file.
2. Short-lived workers: one worker per task. End it when done; don't keep idle workers.
3. Model fit: Sonnet or Haiku for docs and mechanical work; Opus only for genuinely hard work and review; no Fable unless a release is about to ship and it is absolutely needed (Josh, Dec 13).
4. Small output: tests show failures only. Don't dump full logs or diffs into context.
5. No polling or sleep loops; wait for notifications.

## Halt and prepare for handoff (Josh's standing rule)

Josh (2026-12-09, verbatim): "if I say to halt and prepare for handoff, that will always mean to stop ASAP when a stopping point can be reached, and write to all the .md files necessary to brief the other team. You will also use this time to clean up stale .md files. Make sure this is known by the other team as well."

When Josh says "halt and prepare for handoff":
1. Every role stops at the nearest clean point.
2. Every role pushes its work in progress to its branch.
3. The lead updates HANDOFF.md ("Start here" and "Halted work"), DECISIONS.md and TEAM.md, and brings the issues and milestones up to date.
4. The lead sweeps stale .md files (deleted branches, closed tasks, gone sessions, old versions).
5. The lead runs `git push` and checks that each .md file is on origin/main.
6. The lead tells the PM (or Josh, if it reports to Josh directly) that it is done.
