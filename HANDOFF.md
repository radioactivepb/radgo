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

**State (project lead, 2026-12-10 about 6:20 AM CT):** every v0.5.1 issue in radlib is closed; radlib main acd3cab and radui main a943f7c carry all v0.5.1 fixes, release notes (`release/v0.5.1-notes.md` in each repo) and CI follow-ups. Security gate for v0.5.1: TAG WITH KNOWN ISSUES, risk Low (Addendum 19). v0.5.1 tags wait on Josh's yes; after it: tag radlib, pin it in radui (#4) on fix/partial-repaint-scale (4636bcd, approved, also fixes #3), merge, tag radui, create both release pages through the API, and point the radlib notes header at the tagged commit. radui CI fails until Josh sets the RADON_GIT_TOKEN Actions secret on radui-go (#15). Next: the v1.0.0 plan, which waits on Josh's decisions #63, #33, #34-#45, radui #5 and #48.

**How the lead works:** workers build on short-lived branches; a reviewer who is not the author gates (QA for behaviour changes, the security auditor for security fixes); the lead merges with `git merge --no-ff` after the gates (`CGO_ENABLED=0 go build ./...`, vet and `go test -race` on touched packages, `go run ./internal/apicompat -only-breaks` 0 failing and no unused-line warnings; with no -old it compares against the latest v* tag reachable from HEAD, now v0.5.1), deletes the branch and closes the issue. Every role loads its `rad-engineering-team:engineer-<role>` skill.

## Halted work

Josh halted the sprint at 7:49 AM CT on 2026-12-10 for a lead handoff. No workers running.

### State of main

- radlib main d65899f: every v0.5.1 fix, notes (`release/v0.5.1-notes.md`), CI follow-ups, the 1.0 plan.
- radui main d9640d9: v0.5.1 fixes except #3/#4, notes, CI follow-ups, the 1.0 plan.
- Security gate for v0.5.1: TAG WITH KNOWN ISSUES, risk Low (release/sec-v050-audit.md Addendum 19).

### Halted work (pushed branches, none merged)

1. **radlib fix/ci-test-dublin-negdst @ 4a10646**, issue #70. Fixes the only CI test failure on main
   (intl/datetime TestExtra, Europe/Dublin negative DST on Debian's main-format tzdata). Reviewed twice,
   APPROVED (comment 1256). Fast-forward merge into main, then close #70 and check CI goes green.
2. **radlib api/34 ... api/45 (12 branches)**, issues #34-#45, the pre-1.0 API breaks. All APPROVED by a Fable
   reviewer after one fix round (pkcs12 errors on extra certs with ErrExtraCertificates; xz/zstd SeekableReader
   pointer receivers; sqlite errors on WAL without WALSize). Combined merge builds on 5 targets, apicompat 0 failing,
   radui builds against it. **Do not merge until Josh approves the breaks** (plan, decision table). Every merge after
   the first conflicts in PLAN.md and api-breaks.txt: keep all new lines and drop the old duplicated pdf/collate
   sentence; the reviewer's resolved copies are at /home/user/w/rev2-combined/ in the old container (may be gone).
   Fix at merge: PLAN.md line ~1056 still says "bzip2.NewWriter takes a level int".
3. **radui fix/partial-repaint-scale @ 4636bcd** (#3, approved): needs go.mod pinned to radlib v0.5.1 (#4) first.

### v0.5.1 tags

**Approved by Josh** (card tap 7:50 AM CT, confirmed in words 7:51 AM CT: "Consider the question about 0.5.1 to be
a yes"). Not started, so the next lead does it first: tag radlib v0.5.1 on main (merge #70 first if Josh wants CI green on
the tag; then update the notes header commit, currently fc6287d), release page via POST /api/v1/repos/radon/radlib-go/releases,
pin it in radui (#4) on fix/partial-repaint-scale, merge, tag radui v0.5.1, release page.

### Needs Josh

- Approve the 12 API breaks (#34-#45), #33 Experimental policy, #63 licence, radui #5 scope, #48 branch protection
  (recommendations in release/v1.0.0-plan.md).
- Set the RADON_GIT_TOKEN Actions secret (read-only, radlib-go) on radui-go; radui CI fails until then (#15).
- Consider resetting the Forgejo runner registration tokens: an earlier worker saw live ones in its output.

### New issues this session

- radlib #69: archive/sevenzip does not bound PPMd memSize from the archive (bug, security, v1.0.0).
- radlib #70: CI Dublin DST failure (fix above).

### Notes for the next lead

- Forgejo job logs: GET /api/v1/repos/radon/<repo>/actions/jobs/<job id>/logs (job ids from /actions/runs/<run id>/jobs;
  run ids from /actions/runs). Returns 404 until the log is stored.
- CI cancels a running job when main gets a new push; the radlib test job takes about 11 minutes.
- apicompat counts an api-breaks.txt line only if its text matches apiChangeRE in internal/apicompat/allow.go.
- Keep worker scratch scripts in task-unique paths, not a shared /home/user/w/scripts.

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
