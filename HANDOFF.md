# Hand-off: radlib-go and radui-go

Both repos carry the same file. It holds a short "Start here", the work that stopped mid-way, and how to get access. Standing rules and decisions are in DECISIONS.md, roles in TEAM.md. To-do items live in Forgejo issues and milestones, not in markdown.

## Start here

**Tracking work (Josh, 2026-12-10; every lead, now and later; full text in DECISIONS.md "Tracking work"):**
1. **Issues are for bugs and fixes.** File every known bug as an issue. Teams on other repos open issues here when they hit bugs in radlib or radui. Check for new issues at session start and regularly, investigate, fix, and put each one on a milestone.
2. **Milestones are for future work.** Each release or goal is a milestone, with its features and goals listed under it. Milestones are how progress is measured.
3. **Issues and milestones are how Josh directs the work.** The project lead triages, prioritizes and assigns them. Keep them current as work moves: add items when found, comment with the branch while in flight, close with the commit when merged.
4. **Labels:** bug, security, feature, needs-josh, blocked.
5. **Security:** both repos are private, so security bugs are ordinary issues with the security label. If a repo goes public, keep unshipped security issues private until the fix ships, then disclose.
6. **Docs:** this file is for halted work plus this short section. TASKS.md is retired.
7. **Lead handoff at about 350K tokens of context** (Josh, 2026-12-10). Keep this file current during a sprint, not only at handoff.

Milestones: [radlib-go](https://git.radon.win/radon/radlib-go/milestones) (v0.5.1, v1.0.0, v1.1.0), [radui-go](https://git.radon.win/radon/radui-go/milestones) (v0.5.1, v1.0.0, v1.1.0). Tags (v0.5.1, v1.0.0) need Josh's explicit yes. Josh wants radlib and radui 1.0 together; the plan is in `release/v1.0.0-plan.md` (same file in both repos).

**State (outgoing project lead, 2026-12-11 about 8:45 PM CT; Josh replaced this lead, handoff on his order):**

**CI FREEZE IS ON (Josh, 2026-12-11 ~8:26 PM CT).** Start no CI test runs on the shared runners, push nothing to main, and open or update no PRs (main pushes and PRs trigger CI; plain branch pushes do not) until Josh's main-channel supervisor clears it. Report to the coordinator, then wait.
- Cancelled at freeze, all with `POST /api/v1/repos/radon/radlib-go/actions/runs/{id}/cancel` and header `Authorization: token $RADON_GIT_TOKEN`, each returning 204: runs 1101 (queued push to main) and 1076, 1077, 1082, 1084, 1085 (PRs). `{id}` is the run's `id` from `GET /actions/runs`, not its `index_in_repo` (for example 1101, not 67); using the index number gives 404. radui-go had nothing running. Job logs: `GET /actions/runs/{id}/jobs`, then `GET /actions/jobs/{job_id}/logs`.
- **Cause (#143 comment 5350):** nothing deadlocks. The `-race` suite is CPU-bound, and four `-race` jobs on one runner host made every package 8 to 16 times slower. `go test` prints a package only when it ends, so the logs went silent; compress/lzma TestRoundTrip hit the 45m limit in run 1076. Locally the whole radlib `-race` suite passes in 11m27s on 4 idle cores. Earlier failures were a full runner disk (f88654f) and all runners dropping at 6:06 PM CT.
- **Fix, pushed, not reviewed, not merged:** `fix/ci-hang` in radlib (463f9c5) and radui (07ff031).
  - Josh's numbers: test job `timeout-minutes: 25`, `go test -race -timeout 20m`, 386 `-short` step bounded.
  - Lighter lzma, ppmd and sevenzip under `-race`, with coverage kept.
  - `paths-ignore` for doc-only changes (Josh: doc-only changes need no CI).
  - Next: a reviewer, then send the cause and the fix to Josh, and wait for his OK before opening PRs or merging. If 25 min overruns under load, the options are in the 5350 handoff (one test job per host, or split the six slowest packages out of `-race`).
- main has its own fix from earlier (`fix/143-ci-green`, merged, timeouts 120/90). The `fix/ci-hang` numbers replace it.

**Waiting to merge once CI is cleared** (each reviewed; merge `--no-ff`, run the gates on the result including `GOARCH=386 go test -short ./...`, delete the branch, close the issue):
- `fix/167-sfnt-directory` @ ff06469: approved with nits (#167 comment 5118). Take the `m == 0` guard first.
- `fix/168-xz-index-size` @ 2d79d95: approved with nits (#168 comment 5119). The parseIndex comment got misplaced.
- `fix/165-32bit-length-wraps` @ 7bd86ba: round 2 pushed (#165 comment 5117) and **needs a re-review** against comment 5070.

**radlib 1.0 status (tracker #143, milestone v1.0.0):** main is 6241bf1.
- The API is locked: the #97 sweep, #108, #111, #114, #33, and #15 frozen.
- The security pass is merged (Addendum 20 in release/sec-v050-audit.md). #164 is merged.
- govulncheck is clean: use `GOPROXY=https://proxy.golang.org`, since direct fails on go.googlesource.com.
- The QA full gate passed apart from the flake fixed in fix/143-ci-green.
- **Remaining for the tag:**
  - merge #165, #167, #168 and fix/ci-hang;
  - CI green on the tag commit;
  - release notes (release/v1.0.0-plan.md and PLAN.md; mark anything never run on real Mac or Windows);
  - the tag plan to Josh.
- **Decided:** #161 (no 386 FFI backend) moves to v1.1 (Josh, ~8:30 PM CT). Josh also said to make calls like that without asking.

**App PRs** (the #52 thread reviews the Experimental ones; this lead reviewed the Stable ones; labels are "review: ready to merge" or "review: changes requested"):
- Merged to main by the #52 thread with Josh's yes: #130, #131, #134, #135, #137.
- **Held:** #133 (fileop, waiting on its author).
- **Ready, held until after the 1.0 tag:** #138 and #139 (resolve the docs conflicts) and #140 (milestone v1.1.0).
- **Changes requested:**
  - #129 (rebase, plus the doc.go Status line) and #132 (rebase, the IsDefined nil guard, the DecodeError copy). These two are 1.0 candidates on v1.0.0.
  - #136 (GraphemeState should become uint32).
  - #141: blocker comment 4873; it also needs a lead call on its API against fontset P1.
  - #142: the "may be used by applications" wording **needs Josh's yes**.
  - #162: gvar budget blocker, comment 4888. Before it freezes, decide `NormalizedCoords` and `Style().Italic`.
- Release-note bullets for PRs on v1.1 must move out of release/v1.0.0-plan.md if they merge after the tag.

**radui:** main is be6952f. The desktop thread ("Make RadUI work on all desktops") has reviewed desk/* branches ready (ci-matrix, win-live-resize, fix-55, fix-56, smoke, x11-core). They are held by the freeze, then merge with Josh's yes. Still to do:
- Fable API review of feat/5-a11y-open-ctx @ c946b14.
- RadTerm PRs #39 and #41-#46.
- Copy radlib API.md's intl by-value Options sentence.
- Pin radlib v1.0.0, run the gates, write the notes, and bring the tag plan.

**Other new issues:** v1.1 #144-#160, #169, #170; #161 moved to v1.1.

**Long-term direction (Josh, 2026-12-11):** desktop only until 2.0. A far-off stretch goal is a Go application framework built on radlib + radui, in the spirit of Laravel. Don't build toward it now. Where it costs nothing, prefer API choices that keep that option open (DECISIONS.md, 2026-12-11).

**32-bit is required (Josh, 2026-12-11 5:43 PM CT):** this reverses the 64-bit-only rule from earlier that day. `GOARCH=386` build, vet and `go test -short` are in CI and the release gate, and must pass for 1.0. Note: sys/ffi has no 386 backend yet (only darwin and linux/amd64).

**Doc-only changes need no CI (Josh, 2026-12-11 ~8:22 PM CT).** Code changes still go through CI.

**Delete merged branches (Josh, 2026-12-11 about 6 PM CT):** server storage is low. Delete each branch on the server right after it merges, app-team PR branches included.

**Issues and milestones are the tracker (Josh, 2026-12-11 about 6:10 PM CT, firmly):** every piece of work, by every lead and worker, has an issue or a milestone item that is kept current, so Josh can check progress there without asking. Reviews set the labels "review: ready to merge" or "review: changes requested" on PRs.

**App projects contribute by PR (Josh, 2026-12-11 5:20 PM CT):** RadTerm and other app projects (gurl, radlux, radlink, icloud-mount, RadMusic) send library pieces as PRs to radlib/radui. Never copy code from app repos; wait for the PR and review it. Work closely with the RadTerm lead through PRs and issues in each other's repos. #52 is a candidate list only.

**How the lead works:** workers build on short-lived branches; a reviewer who is not the author gates (QA for behaviour changes, the security auditor for security fixes); the lead merges with `git merge --no-ff` after the gates (`CGO_ENABLED=0 go build ./...`, vet and `go test -race` on touched packages, `GOARCH=386 go test -short`, `go run ./internal/apicompat -only-breaks` 0 failing and no unused-line warnings; with no -old it compares against the latest v* tag reachable from HEAD, now v0.5.1), deletes the branch and closes the issue. Every role loads its `rad-engineering-team:engineer-<role>` skill.

**1.0 push (Josh, 2026-12-11 about 4:04 PM CT):** Josh wants radlib shored up and ready for 1.0 first, then radui. #15 is deferred to v1.1.0, and its API is frozen with the codes marked provisional. No tag without Josh's yes.

## Halted work

None. Every parked branch from 2026-12-10 has merged.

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
3. Model fit: Sonnet or Haiku for docs and mechanical work; Opus for building and review; Fable for hard review and security.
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
