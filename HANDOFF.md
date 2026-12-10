# Hand-off between the two lead teams

Two lead teams take turns on radlib-go and radui-go. Whichever team stops writes this file for the team that picks up. radlib-go and radui-go carry the same file.

## Git access (read first)

The token for git.radon.win is in the environment variable `RADON_GIT_TOKEN`. Use it through a git credential helper that reads the variable when git needs it:

```
git config --global credential.https://git.radon.win.helper '!f() { echo username=x; echo "password=$RADON_GIT_TOKEN"; }; f'
git ls-remote https://git.radon.win/radon/<repo>.git main   # check access
```

- Clone with the plain URL `https://git.radon.win/radon/<repo>.git`. Never put the token in a remote URL, a file, a commit or a message, and never print it or a remote URL.
- For Go module fetches, also set `GOPRIVATE=git.radon.win GOPROXY=direct`.
- If access fails, check that `RADON_GIT_TOKEN` is set (`[ -n "$RADON_GIT_TOKEN" ] && echo set`), clear any stored credentials for git.radon.win, and try again. If it still fails, tell the PM.

## Token rules (Josh, 2026-12-09; every team and project)

1. Fresh context: no session runs past about 150K tokens of context. At a clean point, update HANDOFF.md and TASKS.md, push, end the session, and start a fresh one from HANDOFF.md. Leads too.
2. Short-lived workers: one worker per batch or task. End it when done; don't keep idle workers.
3. Model fit: Sonnet or Haiku for docs, stale branches and mechanical work. Opus or Fable only for conflicts, review and security.
4. Small output: tests show failures only (`-run`, `| tail`, filtered `-json`). Don't dump full logs or diffs into context; read only the hunks you need.
5. No polling or sleep loops; wait for notifications.

## Halt and prepare for handoff (Josh's standing rule)

Josh (2026-12-09, verbatim): "if I say to halt and prepare for handoff, that will always mean to stop ASAP when a stopping point can be reached, and write to all the .md files necessary to brief the other team. You will also use this time to clean up stale .md files. Make sure this is known by the other team as well."

When Josh says "halt and prepare for handoff":
1. Every role stops at the nearest clean point.
2. Every role pushes its work in progress to its branch.
3. The lead updates HANDOFF.md ("Start here"), TASKS.md, DECISIONS.md and TEAM.md.
4. The lead sweeps stale .md files (deleted branches, closed tasks, gone sessions, old versions).
5. The lead runs `git push` and checks that each .md file is on origin/main.
6. The lead tells the PM (or Josh, if it reports to Josh directly) that it is done.

## Start here

**Fresh lead, read this first (project lead, 2026-12-10 about 3:00 AM CT):** Josh's scope: only radlib-go and radui-go; RadTrace and MentorSoft are out of scope (Josh 12-10, relayed: "Ignore everything but radlib-go and radui-go."). Both v0.5.0 releases are out. Post-release wave 1 merged on main (radlib 77641ed, radui 6e4d070): matroska DefaultMaxTracks (R1), regex class compile O(n log n) (R2), sys/serial EINTR retry, app/build devel tag fix, review-nits docs. The security re-check (release/sec-v050-audit.md Addendum 16) confirms R1 and R2 fixed and found R3 and R4 (TASKS L33-L35). Open branches: RL fix/gfx-clip-raster (needs review), RL fix/timing-tests (sent back, round 2), RU fix/partial-repaint-scale (waits on the gfx fix and a radlib v0.5.1; see TASKS L9). Next: review gfx, fix L28 round 2, build L33-L36, then propose v0.5.1 to Josh (tags need his yes). Work many workers in parallel (Josh's standing rule above); a new lead runs every rad-engineering-team role as short-lived workers. Everything below this paragraph in this section is history.

**Main-only reached and v0.5.0 released (project lead, 2026-12-10, about 12:30 AM CT):** every branch is merged or closed in both repos (RL 0, RU 0); Josh said "Once everything is down to just main on ui and lib. Release both as 0.5.0" (5:51 PM CT 12-09). radlib-go v0.5.0 is tagged first, then radui-go pins it in go.mod and is tagged v0.5.0. Release notes: release/v0.5.0-notes.md in each repo; security verdict TAG WITH KNOWN ISSUES (R1, R2; release/sec-v050-audit.md Addenda 14-15). Next work is TASKS.md L9-L19 and L28-L32, the "Needs Josh" list,. Everything above "Main-only reached" in this section is history.

**Project lead resumed (Josh, 4:21 PM CT, 2026-12-09):** "Handoff complete. You may read HANDOFF and begin work." One project lead (a claude.ai project thread, Opus) runs both repos and reports to Josh directly. It staffs every rad-engineering-team role as short-lived in-session workers (table in TEAM.md "Current roster").

**Run many workers at once (Josh, 4:35 PM CT, 2026-12-09, standing rule for every lead):** a lead may start multiple threads and multiple workers in parallel, one per independent task, each loading its `rad-engineering-team:engineer-<role>` skill. Use it to move faster; serialize only work that truly depends on other work. Every lead (this team or the other) staffs all the roles (senior, junior, reviewer, QA, security auditor, release), not only seniors.

**State at 2026-12-09 about 4:55 PM CT: RL 28, RU 2.** Merged and deleted since the resume: RU mrg/a11y-audit (c4b1c30) and ui/a11y-audit; RL fix/au-markdown-gfx-rb (85c9600) with au/markdown-gfx and mrg/au-markdown-gfx; RL fix/sys-desktop-rb (c651183) with au/sys-desktop. In flight is TASKS.md "Lead team pickup" (L20-L27). New pushed branches: lm/merge-batch-4 (replaces lm/merge-batch-3), exp/scan-2 (replaces exp/scan), fix/exp-stubs bd7d4cb.

**Handoff to the other team (about 4:20 PM CT, 2026-12-09):** Josh, via the PM: the other team takes over with a single RadLib/RadUI project lead. That lead reports to Josh directly (it cannot reach the PM). Work is still halted: resume when Josh says so. Then start from this section; don't wake the old sessions in TEAM.md.

- **PM changed:** the PM overseeing the projects is now session_0128EypYhQhMebtVi2q5Zima; it replaces session_0128EypZHUZTuPDtxcuxbtZt everywhere below and in TEAM.md. This team's last lead (session_0128EypaaFtNz9r39XEvoVPF) did docs only: no merges, no branch work.
- **Branch count (4:18 PM CT, after `git fetch --prune`): RL 30, RU 4.** `origin/HEAD` is not a branch; count it out. Nothing changed on any branch since the halt, so "Final state at the halt" below is current. Code mains: RL e209e0c, RU a0e53e6 (this docs commit sits on top).
- **Decided:** diff.ErrUnsupported wraps errors.ErrUnsupported, so `errors.Is(err, errors.ErrUnsupported)` works (lead call, approved by the PM; DECISIONS.md). This answers fix/exp-stubs' open question.
- **Suggested roster and first wave** (approved by the PM for this team; use it as-is or adapt it). Each worker is a fresh, short-lived session or in-session agent that loads its `rad-engineering-team:engineer-<role>` skill and ends when its task is done (token rules; Josh: every project uses the Rad Engineering Team skills):

| Role | Model | Task |
|---|---|---|
| lead | Opus | merges (`--no-ff`, gates below), deletes branches, keeps the .md files current, decides routine calls |
| senior A | Opus | rebuild lm/merge-batch-3 on main (exp/sketches-2, docs/p2c, docs/api-review), fix the api-review nit (line 226 cites e328c6d), all gates. Closes 18 RL branches |
| senior B | Opus | exp/scan fix round 2 of 2 (the blockers listed below). Not clean after it: park as EXPERIMENTAL with a known issue in TASKS.md |
| senior C | Opus | finish fix/exp-stubs: cross-platform vet, `-race`, 386, apicompat; wrap errors.ErrUnsupported |
| senior D (radui) | Opus | finish RU mrg/hidpi-keys: PLAN note, known-issue line, rebase after a11y-audit merges, `-race`, 386 |
| junior | Sonnet (Haiku for the list) | after each merge, `git cherry` every source branch and give the lead the delete list |
| reviewer 1 | Opus | fix/au-markdown-gfx-rb, fix/sys-desktop-rb, the rebuilt merge batch (not the session that wrote api-review), fix/exp-stubs, mrg/hidpi-keys |
| reviewer 2 | Fable | exp/scan re-review (untrusted image input, limits) |
| reviewer 3, clean-room | Fable | feat/dwg: a new agent that has never seen LibreDWG or the removed writer; send it the session policy only |
| QA | Opus (Sonnet for the full rerun) | verdicts on RL fix/regex-default-limit and RU mrg/a11y-audit, then fix/sys-desktop-rb and hidpi-keys; the full `go test` and `-race` on both mains (TASKS L1) |
| security auditor | Opus (Fable for exp/scan or feat/dwg) | confirm the matroska zlib fix and the regex default limit once merged |
| release | Sonnet | not started until only main is left |

First wave, in parallel: seniors A to D, QA's two verdicts, reviewer 1 on the two rebased branches, the clean-room reviewer.

**HALTED for handoff (Josh, about 3:55 PM CT, 2026-12-09):** "let's stop", then "get ready for handoff". The sweep stopped mid-way; every role was told to stop at a clean point, push work in progress to its branch (never main) and go idle. Do not resume until Josh or the lead PM says so. When work resumes, start a fresh lead from this file; don't wake old sessions.

Halt handled by the lead session session_0128EypZXGX76s7xYQbtmkmz (took over from session_0128EypZtoaAzXnzsSL2NX6U at 3:50 PM CT). At the halt it merged the PM's docs/ot-handoff (829c2e8; the other team's files were already on main under release/handoff/2026-12-09-ot-*.md, so the duplicate release/handoff-ot/ copies were dropped) and deleted that branch. Branch count at the halt: RL 30 (including lm/merge-batch-3 and fix/exp-stubs), RU 4 (`git fetch --prune` and recount before acting).

Written by the Library Manager (lead) session session_0128EypZtoaAzXnzsSL2NX6U, Wednesday 2026-12-09, about 3:50 PM CT, for a fresh lead session. Picked up from the other team's 3 PM hand-off.

**Goal (Josh):** only `main` left in radlib-go and radui-go. Each branch is merged (fixes, tests, docs), merged labelled EXPERIMENTAL, WORK IN PROGRESS (paused features and sketches), or deleted once nothing unique is lost (logged in DECISIONS.md). At most two fix rounds per branch; after that, park the unique work as EXPERIMENTAL or log a known issue in TASKS.md and close the branch. No new tasks, refactors or polish until only main is left. No release or tag talk until then. Report `RL n, RU n` to Josh about every 45 minutes, plus blockers (the PM, session_0128EypYhQhMebtVi2q5Zima, if your session can reach it). Decide routine things yourself.

**What goes where:** see TEAM.md "What goes where". Josh's decisions and tests are in TASKS.md "Needs Josh".

**Coordination files stay in the repo (Josh, standing rule):** HANDOFF.md, TASKS.md (with Josh's list under "Needs Josh"), TEAM.md, DECISIONS.md and PLAN.md are committed and pushed to main, never kept only in a workspace.

**How the lead works:** the lead merges (`git merge --no-ff`, gates: `CGO_ENABLED=0 go build ./...`, vet on touched packages, `go test -race` on touched packages, `go run ./internal/apicompat -old v0.4.0 -only-breaks` with 0 failing), deletes the branch, and updates the .md files. Workers build; the reviewer (and QA for behaviour changes) gates. Worker sessions are listed in TEAM.md; the lead may run short in-session agents (Sonnet for mechanical work, Opus for conflicts and review). Auth: RADON_GIT_TOKEN through the git credential helper; never print it or remote URLs.

**Branches left at hand-off (RL 28, RU 4) and where each stands:**

| Branch(es) | State | Next |
|---|---|---|
| RL exp/sketches-2 (9ed9734): batch of sketch/displaylist, font-match, image-ico-bmp-incremental, web-csp, web-dom, web-layout, js-engine, be/sketch-eventloop, be/sketch-wpt, be/httpencoding, be/fetch-core | review fixes done; re-review was running in the old lead's in-session reviewer | Re-review (any reviewer; gate below) → merge → delete the batch and its 11 source branches plus be/sketch-httpencoding (same tree as be/httpencoding), after `git cherry` shows each empty |
| RL docs/p2c (67f908d): jr/docs-p2c plus doc comments; covers au/docs-p2c-cleanup, -drawing, -pdf | review fixes done; re-review pending | Re-review → merge → delete docs/p2c, jr/docs-p2c, au/docs-p2c-* (check `git cherry`) |
| RL docs/api-review (a8b68d7): api-review/radlib.md from au/api-review | fixes done; one nit: rv/mentorsoft-sys is merged as e328c6d | Re-review (not the main reviewer session, which wrote the file) → merge → delete it and au/api-review |
| RL fix/regex-default-limit (cc2118b) | with the reviewer for re-review | Merge after lgtm; paste the PLAN note and DECISIONS line from release/handoff/2026-12-09-lm-merge-notes.md |
| RL exp/scan (789069a): feat/scan as EXPERIMENTAL (image/docscan, image/vectorize, text/ocr) | in the reviewer's queue | Review → merge → delete exp/scan and feat/scan. Training-font licence is a question for later, before any model is merged |
| RL fix/au-markdown-gfx-rb; mrg/au-markdown-gfx, au/markdown-gfx | an Opus agent in the old lead session was rebasing mrg/au-markdown-gfx onto main | If fix/au-markdown-gfx-rb is complete (spec-test counts unchanged), review → merge → delete all three. Otherwise re-brief a senior |
| RL au/sys-desktop; fix/sys-desktop-rb (dd00738) | fix/sys-desktop-rb was pushed at the halt (au/sys-desktop merged in, then main merged in taking main's portal call) | Review fix/sys-desktop-rb → merge → delete it and au/sys-desktop |
| RL feat/dwg | the DWG clean-room senior (TEAM.md) is rebasing and labelling it EXPERIMENTAL and adding Josh's answer to PROVENANCE.md; it reports to the lead | Review by a fresh clean-room reviewer: a new agent that has never seen LibreDWG or the removed writer (not the main reviewer, not either security auditor). Merge, delete. Send the DWG session policy only, never DWG technical facts |
| RL fix/exp-stubs (not pushed yet) | Toolkit senior: exp stubs that silently return input unchanged (msgpack Append*, Valid, IsNil; jsonc Valid, Decoder.More) panic or return an error, and their docs match | Review → merge |
| RU mrg/a11y-audit (5cdbdaf) | radui senior fixed review items; with the reviewer for re-review, then QA | Merge → delete it and ui/a11y-audit (its only commit is inside) |
| RU mrg/hidpi-keys | radui senior fixing review items; rebases after a11y-audit merges | Review → QA → merge → delete it and ui/hidpi-keys |

**Final state at the halt (worker replies, 3:52-3:53 PM CT; these override the table above):**
- RL lm/merge-batch-3 (8f26b52, old lead): exp/sketches-2, docs/p2c (PLAN conflict kept both sides) and docs/api-review merged with all gates green, but based on 275eed7, not on main. Re-merge or rebase onto main, fix the api-review nit (line 226 should cite e328c6d), merge, then delete the batch, its sources (table rows 1-3) and lm/merge-batch-3.
- RL fix/au-markdown-gfx-rb (8e57086) and fix/sys-desktop-rb (dd00738): complete, merge cleanly into 01b5481 and pass all gates (old lead's agent), not reviewed yet. After merge delete au/markdown-gfx, mrg/au-markdown-gfx, au/sys-desktop.
- RL fix/regex-default-limit (cc2118b): reviewer lgtm with nits; QA stopped partway (no verdict).
- RL exp/scan (789069a): reviewer sent back, review partial. Blockers: docscan/page.go:30 and gray.go:71 panic on a *image.Gray SubImage with Stride > width or non-zero origin; int64(Dx)*int64(Dy) can wrap for huge dims and bypass the pixel limit (docscan.go:113, vectorize.go:112, ocr builtin.go:96, windows.go:239). Also: docscan output size not capped by MaxPixels, docs describe hysteresis/Otsu but the code differs, no Examples or fuzzers, Process(nil)/Trace(nil) nil-deref. Next: back to the author (a senior).
- RU mrg/a11y-audit (5cdbdaf): reviewer lgtm; QA stopped partway (no verdict).
- RU mrg/hidpi-keys (b5aeb85): radui senior's WIP; most review items fixed, one PLAN note and a known-issue line pending, then rebase after a11y-audit merges; -race and 386 not run.
- Junior reported jr/bidi-zero-result (4c8331e) and jr/segment-crlf (4941bc9) as held; neither is on the remote at the halt.
- QA's full `go test` / `-race` run on both mains (TASKS L1) did not finish (stalled on a permission prompt): no results, no failures recorded.
- Security auditor: clean, nothing open except confirming the matroska zlib fix and the regex default limit once they land.
- RL fix/exp-stubs (8e2c415, toolkit senior): unfinished; all 11 exp packages have their silent stubs fixed (panic or ErrUnsupported) with tests, build and go test passing on linux/amd64; cross-platform vet, -race, 386 and apicompat not run. Open question: should diff.ErrUnsupported wrap errors.ErrUnsupported. fix/mkv-strip-zlib (ff51f45) is merged.
- RL feat/dwg (615dd33, DWG clean-room senior, relayed by Josh because its messages to the lead were blocked): clean, rebased onto main cf8ab36 with EXPERIMENTAL labels, all checks pass; ready for a clean-room reviewer (one that has never seen LibreDWG or the removed writer). Its handoff to the previous lead did not get through.

**Also in flight:** QA is running the full `go test` and `go test -race ./...` on both mains (TASKS L1). Josh's first steps are otherwise done: the security re-check of F2-F4 passed with heap and time measured (release/sec-v050-audit.md, Addendum 13).

**Done today (details in DECISIONS.md and git log):** about 40 branches merged or deleted; fix/pkcs12-no-mac, the matroska fixes, rv/mentorsoft-sys, exp/sketches-1, the security and release records, the other team's and the PM's hand-off notes (release/handoff/), the radui docs and sketch designs.

**Old lead's in-session agents:** results that arrive after the restart are forwarded to the new lead by the old session, if it is still running. Don't wait for them; check the branches directly.

