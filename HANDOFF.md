# Hand-off: radlib-go and radui-go

Both repos carry the same file. It holds a short "Start here", the work that stopped mid-way, and how to get access. Standing rules and decisions are in DECISIONS.md, roles in TEAM.md. To-do items live in Forgejo issues and milestones, not in markdown.

## Start here

**v1.2 / 2.0 lead state (2026-12-14 early morning CT; next lead starts here).** Josh (Dec 13 3:14 PM CT): "Start v1.2 and 2.0" in parallel while he runs his v1.1.1 machine checks; v1.1.1 (radlib milestone 48, radui 49) takes priority when his results arrive.
- **2.0 branch setup** (DECISIONS 2026-12-13 3:40 PM CT): long-lived branch `v2` in each repo, module path `/v2`. 2.0 branches are named `v2-<issue>-<slug>` (a `v2/...` name is impossible next to branch `v2`). Merge main into v2 after each 1.x batch: take main's side of conflicts, then re-run the `/v2` import rewrite (`perl -pi -e 's#git\.radon\.win/radon/radlib-go(?!/v2)(?=[/\]"` ]|$)#git.radon.win/radon/radlib-go/v2#g'` on .go files). apicompat on v2 strips `/vN` (run radlib v2's tool; radui uses `-dir`). v2 now: radlib 090b530 (#195 text/intern, #192 notify/tray New(ctx, *Options)), radui b223d20 (#97). Still on v2.0.0: nothing else filed.
- **Merged to main (all reviewed, reports in project files `reviews/`):** radlib 8059834: #204 #199 #200 #161 (linux/386 ffi; CI installs libc6:i386) #206 #207 #208 #209 #201 #202 #210 #176/PR177, PRs #129 #142 #136 #141 #162 #132. radui 012b786: #27 (slices 1-2) #112 #28 #29 #94 (Experimental until Mac run) #107/#80 (go.mod pins radlib main pseudo-version; re-pin to radlib v1.2.0 before tagging radui) PRs #41 #42 #44 #45 #46 #66.
- **Pushed, fix round done, need a re-review then merge** (reviews in `reviews/`, each has a "Fix round" section): radlib `takeover/133-fileop` @ 62e5f707 (Fable re-review of the fix-round-3 delta 4ec9df29), `takeover/163-shape-variations` @ b6996b7f then `takeover/166-color-variations` @ 0a88bf41 (Fable), `test/170-386-length-seeds` @ 1e569f5a (now also fixes mimesniff isMP4 on 386), `fix/203-urilist-filepath` @ 342e7515; radui `feat/108-inline-images` @ be924b5 (new const MaxInlineImageSide), `fix/113-textarea-stripe` @ f2b3370, `feat/27-rtl-slice3` @ b868c97 (Calendar now follows window direction: decision card to Josh, recommended yes).
- **Josh's machine checks for v1.2:** project file `testing/v1.2-needs-josh-testing.md` (add steps from #108, #27 slice 3, #113, #133, #203, #129 Mac float32 when merged).
- **Open v1.2.0 items not started:** radlib #98 #96 #54 (docs/test sweeps), #211 #212 (markdown), #51 #15 #49 #52 (need Josh); radui #114 (code editor long lines), multi-cursor question for #28 (ask Josh). Release: notes, gates, tag plan to Josh (radlib v1.2.0 first, then radui re-pin + v1.2.0).
- **Lead workflow:** worker rules in a scratch dir (worker/review/fix/takeover briefs); one branch per slice; Opus authors and reviewers, Fable for parsers/security/data-loss reviews, Sonnet for small items; full `go test -short ./...`, `-race` + `GOARCH=386 -short` on touched packages and apicompat on the combined merge before each push; `.git/info/attributes` has `DECISIONS.md merge=union` and `PLAN.md merge=union`. App PRs whose authors went quiet are finished on `takeover/<pr>-<slug>` branches (author commits kept), then the PR is closed.

**Released (2026-12-13, 2:10 PM CT, Josh's yes): radlib v1.1.0 (460f64b) and radui v1.1.0 (8d8d2b4, requires radlib v1.1.0), release pages made, v1.1.0 milestones closed.** Open leftovers moved: Josh's machine checks (radlib #185 #50; radui #61 #81 #109 #85) to new milestone v1.1.1 (radlib 48, radui 49); app/RadTerm PRs, radui #64 #36 to v1.2.0. Next: v1.1.1 from Josh's runs of /mnt/project-files/testing/v1.1-needs-josh-testing.md, then v1.2.0. The block below is the pre-tag state.

**Current state (2026-12-13 afternoon, after the wave 2, #205 and API-review merges; docs batch by engineer-release).** Josh (9:20 AM CT): ship 1.1 today, fully stable; do everything that doesn't need him and keep one list of his real-machine checks. Scope (Josh-approved): bug fixes and small additive API on v1.1.0 (radlib milestone 11, radui 14); big features on v1.2.0 (radlib 44, radui 45); breaking items on v2.0.0 (radlib 42, radui 43). Standing (Josh, 2026-12-13): one real-machine run per OS on his machines (MacBook Air M-series, Windows 11 ARM Lenovo 83ED, Fedora 45 KDE Plasma Wayland x86-64) counts for that OS; GNOME and X11 are never tested by him.

- **Tags out:** radlib v1.0.1 (98e23be) and radui v1.0.1 (7f61578).
- **Merged** (each branch reviewed; reports in project files `reviews/`): waves 1 and 2, radlib #205 (doc/markdown `MaxPaddedCells`) and radlib fix/v110-api-names (the renames from `reviews/v1.1.0-api-release-review.md`): radlib main **7668f99**. radui main **13299e8**; radui fix/v110-api-names (a0c4e93, review S2-S7, approved in `reviews/radui-go-fix-v110-api-names.md`) is about to merge. radui go.mod still pins radlib pseudo-version v1.0.2-0.20261213170511-42eb9f8980e2 (wave 1).
- **Docs batch:** branch `docs/v1.1.0` in each repo (draft `release/v1.1.0-notes.md` with the new names and #205, DECISIONS lines for the API review, PLAN behaviour-change lines, `api-breaks.txt` emptied of v1.0.0 lines so apicompat shows no unused warnings, this block). Merged with main (radlib 7668f99, radui 13299e8); not merged into main yet. radui's notes already describe fix/v110-api-names.
- **Open on v1.1.0:** radlib #185 (windows/amd64 app/build step) and #50 (real desktop), both needing Josh; app PRs #129 #132 #133 #136 #141 #142 #162 wait on their authors. radui #61 #81 #109 (fixed on main, wait for Josh's Mac checks), #85 (unproven fix, Josh's Windows retest), #36 #64 and RadTerm PRs #41 #42 #44 #45 #46 #66 (move to v1.2 if not approved before the tag).
- **Waits on Josh:** his real-machine list, project file `testing/v1.1-needs-josh-testing.md` (Mac: radui #61 #81 #82 #83 #109, radlib #183; Windows: radui #83 #84 #85 #86, radlib #184 #185 #186; Fedora KDE: radui #83 #87 #88 #89 #90 #102, radlib #187 #188); and the yes for both tags.
- **Next:** (1) merge radui fix/v110-api-names; (2) merge `docs/v1.1.0` in both repos (radui's after (1); if main moved, merge main into it first); (3) release gates on radlib main, then the tag plan to Josh; after his yes tag radlib v1.1.0; (4) re-pin radui go.mod to radlib v1.1.0, run radui gates, then the radui tag plan (radui v1.1.0 requires radlib v1.1.0). Tags need Josh's yes. (5) File the v1.2.0 follow-up from the #205 review: doc/markdown has no total node budget (about 350-500 bytes allocated per input byte), so its security paragraph should advise an input cap or it should gain a budget (listed as a known issue in radlib's notes, no issue yet).
- **Model rule (Josh, 2026-12-13 9:32 AM CT, permanent):** use Fable only for the hardest work and key reviews (security-sensitive parsers, public API, release reviews); Opus, Sonnet or Haiku for everything else. Tell every new lead and worker.

**Tracking work (Josh, 2026-12-10; every lead, now and later; full text in DECISIONS.md "Tracking work"):**
1. **Issues are for bugs and fixes.** File every known bug as an issue. Teams on other repos open issues here when they hit bugs in radlib or radui. Check for new issues at session start and regularly, investigate, fix, and put each one on a milestone.
2. **Milestones are for future work.** Each release or goal is a milestone, with its features and goals listed under it. Milestones are how progress is measured.
3. **Issues and milestones are how Josh directs the work.** The project lead triages, prioritizes and assigns them. Keep them current as work moves: add items when found, comment with the branch while in flight, close with the commit when merged.
4. **Labels:** bug, security, feature, needs-josh, blocked.
5. **Security:** both repos are private, so security bugs are ordinary issues with the security label. If a repo goes public, keep unshipped security issues private until the fix ships, then disclose.
6. **Docs:** this file is for halted work plus this short section. TASKS.md is retired.
7. **Lead handoff at about 350K tokens of context** (Josh, 2026-12-10). Keep this file current during a sprint, not only at handoff.

Milestones: [radlib-go](https://git.radon.win/radon/radlib-go/milestones) (v0.5.1, v1.0.0, v1.1.0), [radui-go](https://git.radon.win/radon/radui-go/milestones) (v0.5.1, v1.0.0, v1.1.0). Tags (v0.5.1, v1.0.0) need Josh's explicit yes. Josh wants radlib and radui 1.0 together; the plan is in `release/v1.0.0-plan.md` (same file in both repos).

**1.0 (2026-12-12 evening):** Josh approved the radlib v1.0.0 tag. Security delta pass Addendum 21 done (#179, all fixed). Release-candidate gates green on 5a8f683. Notes: release/v1.0.0-notes.md; plan and post-tag steps (radui pin, milestone moves): release/v1.0.0-plan.md. #129/#132 on v1.1.0.

**State (project lead, 2026-12-12 about 10 AM CT):** CI freeze lifted (Josh, 9:29 AM CT) after main went green. Keep `-race` jobs to one or two per runner host, and batch merges into one push so runs don't stack.
- **Cancelling a run:** `POST /api/v1/repos/radon/<repo>/actions/runs/{id}/cancel` with header `Authorization: token $RADON_GIT_TOKEN` returns 204. `{id}` is the run's `id` from `GET /actions/runs` (for example 1101), not its `index_in_repo`/web number (67), which gives 404; task (job) ids are a third, separate number space. Forgejo does not record who cancelled. Job logs: `GET /actions/runs/{id}/jobs`, then `GET /actions/jobs/{job_id}/logs`.
- **CI hang (#143):** nothing deadlocked. Four `-race` jobs on one host made packages 8-16x slower and `go test` prints a package only when it ends. Fix c6276b1: jobs 25 min, `go test -race -timeout 20m`, 386 `-short -timeout 20m`, heaviest tests use smaller inputs under `testutil.RaceEnabled` (race run reaches the same blocks as the normal run), docs-only `paths-ignore` (narrow patterns; testdata .md goldens and api-breaks.txt still trigger CI). Run 1160 green in 11m53s. radui got the same change (ci/timeouts, merged 57c830b). radui PR 39 (xkb keysym runes, #38) merged 2026-12-12 for the v0.5.2 tag RadTerm needs.
- **No leftover test files (#172, Josh, standing, all repos):** tests use `t.TempDir()`/cleanup that runs on failure, write nothing outside their temp dir, and redirect HOME/XDG_* for tools they start. Fixed in dc89211.

**Merged 2026-12-12:** #167 (sfnt directory), #168 (xz index size), #165 (32-bit length wraps, incl. ogg XiphUnlace) with review nits applied. Follow-ups filed: mp4 pasp int overflow on 32-bit, xz large-index memory. Also merged: fix/143-timing-bounds (af71bb8; no fixed wall-clock bounds in tests, follow-up #175) and app PRs #138, #139, #140 (main d2064c9, CI run 1226 green). App teams were told on each open PR and radterm#32 that the freeze is lifted; #129/#132/#133/#136/#141/#142/#162 wait on author pushes, #163/#166 are stacked on #162 and unreviewed.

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

**How the lead works:** workers build on short-lived branches; a reviewer who is not the author gates (QA for behaviour changes, the security auditor for security fixes); the lead merges with `git merge --no-ff` after the gates (`CGO_ENABLED=0 go build ./...`, vet and `go test -race` on touched packages, `GOARCH=386 go test -short`, `go run ./internal/apicompat -only-breaks` 0 failing and no unused-line warnings; with no -old it compares against the latest v* tag reachable from HEAD, now v1.0.1), deletes the branch and closes the issue. Every role loads its `rad-engineering-team:engineer-<role>` skill.

**1.0 push (Josh, 2026-12-11 about 4:04 PM CT):** Josh wants radlib shored up and ready for 1.0 first, then radui. #15 is deferred to v1.1.0, and its API is frozen with the codes marked provisional. No tag without Josh's yes.

## Halted work

None. Waves 1 and 2, #205 and radlib fix/v110-api-names are merged (radlib 7668f99, radui 13299e8). In flight: radui fix/v110-api-names (about to merge) and the `docs/v1.1.0` branches (2026-12-13).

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
