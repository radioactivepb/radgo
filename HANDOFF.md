# Hand-off between the two lead teams

Two lead teams take turns on radlib-go and radui-go. Whichever team stops writes this file for the team that picks up. radlib-go and radui-go carry the same file.

## Token rules (Josh, 2026-12-09; every team and project)

1. Fresh context: no session runs past about 150K tokens of context. At a clean point, update HANDOFF.md and TASKS.md, push, end the session, and start a fresh one from HANDOFF.md. Leads too.
2. Short-lived workers: one worker per batch or task. End it when done; don't keep idle workers.
3. Model fit: Sonnet or Haiku for docs, stale branches and mechanical work. Opus or Fable only for conflicts, review and security.
4. Small output: tests show failures only (`-run`, `| tail`, filtered `-json`). Don't dump full logs or diffs into context; read only the hunks you need.
5. Shorthand is mandatory for messages, reports, briefs and end-of-turn text. Reasoning may use shorthand for routine work; reviewers and security auditors reason in normal language.
6. No polling or sleep loops; wait for notifications.
7. Codes: only those in SHORTHAND.md; add a new one there first.

## Halt and prepare for handoff (Josh's standing rule)

Josh (2026-12-09, verbatim): "if I say to halt and prepare for handoff, that will always mean to stop ASAP when a stopping point can be reached, and write to all the .md files necessary to brief the other team. You will also use this time to clean up stale .md files. Make sure this is known by the other team as well."

When Josh says "halt and prepare for handoff":
1. Every role stops at the nearest clean point.
2. Every role pushes its work in progress to its branch.
3. The lead updates HANDOFF.md ("Start here"), TASKS.md, DECISIONS.md and TEAM.md.
4. The lead sweeps stale .md files (deleted branches, closed tasks, gone sessions, old versions).
5. The lead runs `git push` and checks that each .md file is on origin/main.
6. The lead tells the lead PM it is done.

## Start here

**Coordination files stay in the repo (Josh, standing rule):** "Make sure it is known that all md files like tasks handoff morning shorthand etc will stay in the repo!" HANDOFF.md, TASKS.md (with Josh's list under "Needs Josh"), SHORTHAND.md, TEAM.md, DECISIONS.md and PLAN.md are committed and pushed to main, never kept only in a workspace.

Written by: the Library Manager's team (lead session session_0128EypZtoaAzXnzsSL2NX6U), Wednesday 2026-12-09, 3:40 PM CT. Picked up from the other team's 3 PM hand-off.

**Goal (Josh, 3:20 PM CT):** "We are trying to reach a point where the only branch left is main." Every branch is merged (fixes, tests, docs), merged labelled EXPERIMENTAL, WORK IN PROGRESS (paused features and sketch code), or deleted once nothing unique is lost. No release or tag talk until only main is left. Only radlib-go and radui-go are worked on; RadTrace and MentorSoft are paused.

**What goes where:** see TEAM.md "What goes where". Josh's decisions and tests are in TASKS.md "Needs Josh" (MORNING.md was folded in there).

**Read next:** SHORTHAND.md (the only shorthand reference; all session output is shorthand), TEAM.md, TASKS.md (lead-team pickup L1-L6 and the branch log), PLAN.md, DECISIONS.md (settled; don't reopen).

**Done since the 3 PM hand-off:**
- 15 radlib branches already on main were deleted (list in DECISIONS.md, 3:30 PM CT).
- fix/pkcs12-no-mac merged in radlib (92a319d), after review and a QA spot-check of the 2M total-iteration budget and PBMAC1.
- Role skills refreshed to rad-engineering-team 2.2.0 in radlib team/.

**The other team's hand-off notes:** release/handoff-2026-12-09.md and release/handoff/2026-12-09-ot-*.md in radlib (recovered from outside the repo; their open items are in TASKS.md).

**In flight:** see TASKS.md "Lead team pickup" for owners and state.

**First steps for the team that picks up:** pull both mains, read TASKS.md, and continue the branch sweep from the branch log there.
