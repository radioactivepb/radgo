# Hand-off: radlib-go and radui-go

Both repos carry the same file. It holds a short "Start here", the work that stopped mid-way, and how to get access. Standing rules and decisions are in DECISIONS.md, roles in TEAM.md. To-do items live in Forgejo issues and milestones, not in markdown.

## Start here

**Current state (2026-12-13 ~11:45 AM CT, 1.1 lead handing off).** Josh (9:20 AM CT): ship 1.1 today, fully stable; do everything that doesn't need him and keep one list of his real-machine checks. Scope (Josh-approved): every bug fix and small additive API item stays on v1.1.0 (radlib milestone 11, radui 14); big features moved to v1.2.0 (radlib 44, radui 45); breaking items on v2.0.0 (radlib 42, radui 43). Josh (9:29 AM CT): run everything parallelizable in parallel, each change with its own reviewer. Standing (Josh, 2026-12-13): one real-machine run per OS on his machines (MacBook Air M-series, Windows 11 ARM Lenovo 83ED, Fedora 45 KDE Plasma Wayland x86-64) counts for that OS; other architectures and desktops are assumed the same; GNOME and X11 are never tested by him.

- **Patch tags out:** radlib v1.0.1 (98e23be: #187, #188) and radui v1.0.1 (7f61578: #88, #83), CI runs 1315/1316 green, release pages made (Josh's yes, 9:22 AM CT).
- **Wave 1 merged** (each reviewed; reports in project files `reviews/`): radlib main 42eb9f8 = #184 gitattributes, #185 Windows bugs + test portability, #186 lzma 32-bit dictionary cap, #183 instance socket fallback, #89 CFF2 variable fonts (new API Axis, Font.Axes, Font.Instance; Fable review B1-B4 fixed and re-reviewed). radui main f09f72a = #84, #85 (unproven, issue stays open for Josh's retest), #86 COM apartment, #87/#82/#102 test fonts + paragraph gap + session isolation, #90 portal dialog, #89 CJK weights, plus fix/90-portal-test-bus (portal test on testutil.StartBus). **radui go.mod pins radlib pseudo-version v1.0.2-0.20261213170511-42eb9f8980e2: re-pin to radlib v1.1.0 before tagging radui v1.1.0.** CI for these pushes was not yet checked at handoff.
- **Josh's real-machine list:** project file `testing/v1.1-needs-josh-testing.md`, grouped by machine with steps and expected results. Add to it as fixes land.
- **Next (wave 2, all parallel, each with its own reviewer):** the remaining open v1.1.0 issues. radui: #95 #96 #98 #99 #100 #101 #91 #92 #93 #61 #64 (branch fix/64-zombie-fds) #36 #78-#81 #103 #105; RadTerm PRs #41 #42 #44 #45 #46 #66 (review comments posted; move to v1.2 if not approved before the tag). radlib: #144-#160 #171 #173-#175 #180 #182 #189-#191 #193 #194 #196-#198; app PRs #129 #132 #133 #136 #141 #142 #162 wait on their authors. Then v1.1.0 gates, release notes (include: archive modes now set by role 0755/0644; lzma 32 MiB dictionary on 32-bit; 64-axis cap), and the tag plan to Josh (tags need his yes).
- **Model rule (Josh, 2026-12-13 9:32 AM CT, permanent):** use Fable only for the hardest work and key reviews (security-sensitive parsers, public API, release reviews); Opus, Sonnet or Haiku for everything else. Tell every new lead and worker.

**Tracking work (Josh, 2026-12-10; every lead, now and later; full text in DECISIONS.md "Tracking work"):**
1. **Issues are for bugs and fixes.** File every known bug as an issue. Teams on other repos open issues here when they hit bugs in radlib or radui. Check for new issues at session start and regularly, investigate, fix, and put each one on a milestone.
2. **Milestones are for future work.** Each release or goal is a milestone, with its features and goals listed under it. Milestones are how progress is measured.
3. **Issues and milestones are how Josh directs the work.** The project lead triages, prioritizes and assigns them. Keep them current as work moves: add items when found, comment with the branch while in flight, close with the commit when merged.
4. **Labels:** bug, security, feature, needs-josh, blocked.
5. **Security:** both repos are private, so security bugs are ordinary issues with the security label. If a repo goes public, keep unshipped security issues private until the fix ships, then disclose.
6. **Docs:** this file is for halted work plus this short section. TASKS.md is retired.
7. **Lead handoff at about 350K tokens of context** (Josh, 2026-12-10). Keep this file current during a sprint, not only at handoff.

**Current state (2026-12-12 ~11 PM CT, 1.0 lead): both 1.0s are out. Work is paused.** radlib-go v1.0.0 is on e7df09a and radui-go v1.0.0 on e1c8bd8 (release page created, milestone v1.0.0 closed, #7/#9 and the six unapproved RadTerm PRs #66 #41 #44 #46 #42 #45 plus issues #36/#64 moved to v1.1.0). Per Josh's plan (PLAN.md "Plan after 1.0"), no 1.1 work on radlib or radui starts until his real-machine testing notes arrive; then 1.1, a team-built sample app, and 2.0 API milestones from his feedback. Open follow-ups when work resumes: radui #78-#81 (security Low), radlib #182 (font/color Extents cost), the six RadTerm PRs (review comments posted; #42 goes to a new Experimental package), radui desk/* Windows branches (waiting on Josh's Windows test). Security report: release/sec-v100-audit.md.

Milestones: [radlib-go](https://git.radon.win/radon/radlib-go/milestones) (v0.5.1, v1.0.0, v1.1.0), [radui-go](https://git.radon.win/radon/radui-go/milestones) (v0.5.1, v1.0.0, v1.1.0). Tags (v0.5.1, v1.0.0) need Josh's explicit yes. Josh wants radlib and radui 1.0 together; the plan is in `release/v1.0.0-plan.md` (same file in both repos).

**State (project lead, 2026-12-12 about 10 AM CT):** CI freeze lifted (Josh, 9:29 AM CT) after main went green. Keep `-race` jobs to one or two per runner host, and batch merges into one push so runs don't stack.
- **Cancelling a run:** `POST /api/v1/repos/radon/<repo>/actions/runs/{id}/cancel` with header `Authorization: token $RADON_GIT_TOKEN` returns 204. `{id}` is the run's `id` from `GET /actions/runs` (for example 1101), not its `index_in_repo`/web number (67), which gives 404; task (job) ids are a third, separate number space. Forgejo does not record who cancelled. Job logs: `GET /actions/runs/{id}/jobs`, then `GET /actions/jobs/{job_id}/logs`.
- **CI hang (#143):** nothing deadlocked. Four `-race` jobs on one host made packages 8-16x slower and `go test` prints a package only when it ends. Fix c6276b1: jobs 25 min, `go test -race -timeout 20m`, 386 `-short -timeout 20m`, heaviest tests use smaller inputs under `testutil.RaceEnabled` (race run reaches the same blocks as the normal run), docs-only `paths-ignore` (narrow patterns; testdata .md goldens and api-breaks.txt still trigger CI). Run 1160 green in 11m53s. radui got the same change (ci/timeouts, merged 57c830b). radui PR 39 (xkb keysym runes, #38) merged 2026-12-12 for the v0.5.2 tag RadTerm needs; desk/* merges follow, run by the desktop thread.
- **No leftover test files (#172, Josh, standing, all repos):** tests use `t.TempDir()`/cleanup that runs on failure, write nothing outside their temp dir, and redirect HOME/XDG_* for tools they start. Fixed in dc89211.

**Merged 2026-12-12:** #167 (sfnt directory), #168 (xz index size), #165 (32-bit length wraps, incl. ogg XiphUnlace) with review nits applied. Follow-ups filed: mp4 pasp int overflow on 32-bit, xz large-index memory.

**radlib 1.0 status (tracker #143, milestone v1.0.0):**
- The API is locked: the #97 sweep, #108, #111, #114, #33, and #15 frozen.
- The security pass is merged (Addendum 20 in release/sec-v050-audit.md). #164 is merged.
- govulncheck is clean: use `GOPROXY=https://proxy.golang.org`, since direct fails on go.googlesource.com.
- The QA full gate passed apart from the flake fixed in fix/143-ci-green.
- **Remaining for the tag:**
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

None. All wave-1 branches are merged and deleted (2026-12-13 ~11:45 AM CT). Wave 2 has not started.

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
