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

Milestones: [radlib-go](https://git.radon.win/radon/radlib-go/milestones) (v0.5.1, v1.0.0, v1.1.0), [radui-go](https://git.radon.win/radon/radui-go/milestones) (v0.5.1, v1.0.0, v1.1.0). Tags (v0.5.1, v1.0.0) need Josh's explicit yes. Josh wants radlib and radui 1.0 together; the plan is in DECISIONS.md "1.0 plan" once written.

**State (project lead, 2026-12-10 about 12:45 AM CT):** radlib main has every v0.5.1 security and drawing fix merged and reviewed: gfx clip invariance and unbounded-mode shadows, matroska cue cap and CodecPrivate budget (R3, R1 residual), regex named groups (R4) and cost limits (R5-R7), timing-test fixes, doc nits. Still open on radlib v0.5.1: #13, #16, and the security re-check of R5-R7. radui v0.5.1 waits on the radlib v0.5.1 tag (radui #3, #4). govulncheck: standard-library findings only at go1.24.7, clean at go1.26.12 (radlib #27, radui #14). Sprint is on: many workers in parallel, one per issue.

**How the lead works:** workers build on short-lived branches; a reviewer who is not the author gates (QA for behaviour changes, the security auditor for security fixes); the lead merges with `git merge --no-ff` after the gates (`CGO_ENABLED=0 go build ./...`, vet and `go test -race` on touched packages, `go run ./internal/apicompat -old v0.5.0 -only-breaks` 0 failing), deletes the branch and closes the issue. Every role loads its `rad-engineering-team:engineer-<role>` skill.

## Halted work

None. (When work stops mid-way, list each item here: branch, last commit, state, next step, and its issue number.)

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
