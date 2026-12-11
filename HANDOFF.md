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

**State (project lead, 2026-12-11 morning CT):** v0.5.1 is tagged and released in both repos (radlib 7847ac0, radui 079274f). radlib main is 19ce2c3. Since v0.5.1 on radlib main: the 12 pre-1.0 API breaks #34-#45 (Josh approved), MIT (#71), api-breaks.txt (#46), dwg.Read (#72) with hardening (#94, #95), OCR FindText (#73), context/options APIs (#53), vectorize 1 px strokes (#100), intl unknown-locale and per-service fallback to en-US as V8 does (#102, #104, #107), zero-means-default for ogg/sse/rtp limits (#103, #105), hpack MaxString docs (#106), negative-means-no-limit per DECISIONS line 78 for ogg, sse, webp/apng/gifanim, web/dom (#108), ogg Writer FlagContinued fix for packets of 65,025 bytes or more (found in #108 review; no issue was filed), doc-accuracy slices 1-3 (#98) and Examples slices 1-3 (#96). Behaviour changes for the 1.0 notes are listed in release/v1.0.0-plan.md and PLAN.md "Release notes pending". radui main: MIT (#25), Primary+ shortcuts (#17, #26), api-breaks.txt (#12), macOS Expand/Collapse (#9). Waiting on Josh: #33 Experimental policy (and #97), #48 branch protection, radui #5 a11y.Open scope, #15 DWG lineweights, Mac/Windows/desktop checks (radui #7 #9 #18-#21, radlib #49 #50 #51), #52 fold-ins. Open and workable: #108 follow-up (~45 fields listed in comment 2403, plus convention questions), #98 remaining domains (cad, compress, doc, hash, storage, sys, app, video, Experimental image/net/text), #96 remaining Examples, #54 table tests, radui #27 #28 #29 (v1.1 features). Plan: release/v1.0.0-plan.md.

**How the lead works:** workers build on short-lived branches; a reviewer who is not the author gates (QA for behaviour changes, the security auditor for security fixes); the lead merges with `git merge --no-ff` after the gates (`CGO_ENABLED=0 go build ./...`, vet and `go test -race` on touched packages, `go run ./internal/apicompat -only-breaks` 0 failing and no unused-line warnings; with no -old it compares against the latest v* tag reachable from HEAD, now v0.5.1), deletes the branch and closes the issue. Every role loads its `rad-engineering-team:engineer-<role>` skill.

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
