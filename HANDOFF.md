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

**State (project lead, 2026-12-10 about 10:45 PM CT, end of day):** v0.5.1 is tagged and released in both repos. radlib main is 34e7c3a, radui main is 59fe84d; CI should be checked at the start of the next session. Merged today on radlib: #100, #102-#107, #108 slices 1-2, #109 (dbus large messages), #110 (kv Windows lock), #112, an ogg Writer FlagContinued fix (found in #108 review, no issue), and doc slices 1-4 of #98 with Examples for #96. radui: #27 core RTL layout (issue stays open for the remaining widgets). Behaviour changes for the 1.0 notes are in release/v1.0.0-plan.md and PLAN.md "Release notes pending". Josh decided #33, #48, #15 and radui #5 on 2026-12-11 (DECISIONS.md); #33, #97 and radui #5 are now workable. Waiting on Josh: #15 calibration run (#51), real-machine checks (radui #7 #9 #18-#21, radlib #49 #50 #51), #52. Open and workable after the parked branches below: #108 remaining fields (cad/dwg, dxf, cleanup, web/wpt, crypto/pkcs12 with a security review) and its convention questions (comment 2450), #98 remaining domains (comment 2514), #54, radui #27 later slices, #28, #29.

**Long-term direction (Josh, 2026-12-11):** desktop only until 2.0. A far-off stretch goal is a Go application framework built on radlib + radui, in the spirit of Laravel. Don't build toward it now. Where it costs nothing, prefer API choices that keep that option open (DECISIONS.md, 2026-12-11).

**64-bit only (Josh, 2026-12-11):** 32-bit is not supported. 32-bit-only failures block nothing, 1.0 included, and there is no 32-bit step in the gates or CI (PROJECT.md, DECISIONS.md 2026-12-11).

**How the lead works:** workers build on short-lived branches; a reviewer who is not the author gates (QA for behaviour changes, the security auditor for security fixes); the lead merges with `git merge --no-ff` after the gates (`CGO_ENABLED=0 go build ./...`, vet and `go test -race` on touched packages, `go run ./internal/apicompat -only-breaks` 0 failing and no unused-line warnings; with no -old it compares against the latest v* tag reachable from HEAD, now v0.5.1), deletes the branch and closes the issue. Every role loads its `rad-engineering-team:engineer-<role>` skill.

**Halt (Josh, 2026-12-11 9:15 AM CT, then "wind down" at 11:34 AM CT):** no work and no workers until Josh says go. Nothing was running when the halt came. When he says go, start with radlib #33 (delete or move to internal/ the panic-only sketch packages, write the Experimental rule in README and API.md), #97, and radui #5 (a11y.Open(ctx, *Options), RunWith, Root.Step; record the break in api-breaks.txt), then the parked branches below.

## Halted work

Parked at the end of 2026-12-10 for Josh's day-end stop. Each branch is pushed; none is merged.

- **fix/108-negative-limits-3 @ c056a2c (#108 slice 3):** review comment 2526 asked for two doc fixes: the woff release-note wording (Options did not exist in v0.5.1; DecodeMetadata also changed) and the cbor MaxDepth wording (10,000 levels is encoding/json's limit, not "as deep as safe"), plus a DECISIONS line recording cbor as an exception to line 78. Next: author fixes, reviewer re-checks that diff, lead merges (release-plan conflict next to the dbus bullet: keep both).
- **fix/111-kv-closed @ 66eba77 (#111):** ErrClosed after Close everywhere, solaris/aix build tags, ErrLocked text, unlock before close on Stat failure. main is already merged in. Next: first review, then merge.
- **fix/109-dbus-followups @ 6214561 (#109 review 2495):** MaxMessage floor of 4096, no body reserve for skipped messages, FuzzReadSkip. Next: review (reviewer plus security auditor), then merge.
- **fix/woff-386-panic @ cf3fe0e (no issue):** fixes 32-bit-only panics on hostile WOFF/WOFF2 (woff.Decode, DecodeOptions, DecodeMetadata) and font/color (color.New CPAL, Font.PNG CBDT). Rated medium DoS by the author, but 32-bit is unsupported since 2026-12-11, so it blocks nothing and merging it is optional. A worker's attempt to open an issue was refused by the session's permission check, so no issue exists; Josh decides whether to file one. Next: security review, then merge.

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
