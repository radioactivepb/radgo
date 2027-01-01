> Historical copy of the root `TEAM.md`, removed from main on 2026-12-30. Kept for
> background; the current records are one folder up. Links were repointed.

# Rad Libraries team

The team that builds radgo (RadLib and RadUI, one repo and one module). It runs on the Rad Engineering Team skills: every member loads its role's skill (`rad-engineering-team:engineer-<role>`), works only in that role, replies in the shared handoff format (Status, Role and task, Result, Evidence, Not done, Risks, Next) and never merges its own work. If a session cannot load the skill (the plugin is not enabled everywhere), it reads the same text from [team/](../../team/) (copied from rad-engineering-team 2.2.0 on 2026-12-09; radui-go carried a copy of 2.1.0) and follows it exactly. Set up 2026-12-09 ~10:30 AM CT on Josh's instruction via the lead PM: "All 7 roles minimally. All hooked into one another." Decisions are logged in [DECISIONS.md](DECISIONS.md); the plan is [PLAN.md](PLAN.md).

## Above the team

- **Josh**: owner. Approves every tag, in the lead's session.
- **Lead PM** (session_0128EypYhQhMebtVi2q5Zima, since 4:15 PM CT 2026-12-09; was session_0128EypZHUZTuPDtxcuxbtZt). From the 4:20 PM handoff the other team runs with a single RadLib/RadUI project lead that reports to Josh directly. The PM coordinates the three teams (Rad Libraries, RadTrace, MentorSoft). Its confirmations count as Josh's yes. Only the lead contacts it, and only for tags, blockers or things that need Josh.
- **App teams**: RadTrace PM (session_0128Eypc6aoWcfnc9pxh8wSa) and MentorSoft PM (session_0128EypbEospCgxrnfd4V47g, paused). They report library bugs to the lead; the library team fixes them. The library team does not plan or ship app releases.

## Current roster (project lead, from 4:21 PM CT 2026-12-09)

All workers are short-lived in-session agents of the project lead thread; each loads its role skill and ends when its task is done. Many run in parallel (Josh's standing rule, HANDOFF.md).

| Role | Model | Task |
|---|---|---|
| lead | Opus | plan, merges, branch deletes, .md files |
| senior | Opus | merge-batch-4, exp/scan-2, fix/exp-stubs; then batch-4 fetch fix-ups, DWG fixes (clean-room), hidpi-keys |
| junior | Sonnet / Haiku | regex 386 test fix; delete lists from `git cherry` |
| reviewer | Opus; Fable for exp/scan-2 and feat/dwg (clean-room) | each branch before merge |
| QA | Opus; Sonnet for reruns | regex, a11y-audit (signed off), full mains (green, L28 flakes) |
| security auditor | Opus | matroska zlib fix and regex default limit, exp/scan-2 limits |
| release | Sonnet | v0.5.0 notes and checklist kept current with merges (no tag) |

## Roster

This is the halted team's roster (3:45 PM CT). Those sessions are idle; don't wake them (HANDOFF.md). An incoming lead builds its own roster from the skills; HANDOFF.md "Start here" has a suggested one.

| Role | Who | Session | Model | Reports to | Hands off to | Status (2026-12-09 3:45 PM CT) |
|---|---|---|---|---|---|---|
| lead | Library Manager | session_0128EypZXGX76s7xYQbtmkmz | Opus | lead PM, Josh | release (merged work), reviewer (briefs) | active: branch sweep to main-only, Josh's first steps |
| senior, radlib | Toolkit worker | session_0128EypahN2CMmLG41tETSrW | Opus | lead | reviewer | active: fix/regex-default-limit, fix/mkv-strip-prefix |
| senior, radui | UI/GPU worker | session_0128EypZjh9CBmyAh3n1Nm6Q | Opus | lead | reviewer | idle until the branch triage assigns radui work |
| senior, clean-room DWG | DWG clean-room | session_0128EypbJT9kjh9QQMQib9oQ | Opus | lead | reviewer (one that has never seen LibreDWG) | idle (feat/dwg waits for its own review) |
| junior | RadLib Junior | session_0128EypZpwekBsBMMg1LKvk5 | Sonnet (Haiku for mechanical work) | lead | reviewer | active: .md staleness sweep, EXPERIMENTAL labels |
| reviewer | Browser Engine worker (browser work paused) | session_0128EypYwjRFdjr1veqG3Qpq | Fable medium (Opus for small diffs) | lead | QA | active: branch reviews for the sweep |
| QA | Audits worker | session_0128EypYXmWnvU9SSvzWQuuP | Opus | lead | lead (sign-off to merge) | active: full test and -race run on both mains |
| release | RadLib Release | session_0128EypZjsoFa5NY7yXzouvV | Sonnet | lead | security-auditor, lead | idle (no release work until only main is left) |
| security-auditor | RadLib Security Auditor | session_0128EypaemzbDx2SsYF8DbDC | Fable (Opus for small diffs) | lead | lead (tag verdict), release | active: re-check of F2-F4 and today's audit-branch merges |

Only the branch sweep to main-only and Josh's first steps run (Josh, 3:20 PM CT); RadTrace and MentorSoft are paused; everything else is idle. A role with nothing on that plan is marked idle here and its session stops at a clean point (WIP pushed to its branch). The lead updates this column when work starts or stops; the lead adds a session or a thread in its own session for a role whenever that helps (Josh: "I dont care if lib lead makes new sessions.").

The lead may also run short-lived threads inside its own session for one task each (an Opus senior or reviewer). They follow the same skills and flow, and are named in the handoff that uses them. A worker session may run its own builder and reviewer threads; the reviewer of a change is never its author and never a weaker model than the author.

## Flow

1. **Lead** writes a brief (goal, files, rules, model, definition of done) and assigns it to a senior or the junior. Small, clearly defined tasks go to the junior; design and hard fixes to a senior.
2. **Senior / junior** builds on a branch (`<prefix>/<topic>`), runs the checks in PLAN.md "Checks before pushing", pushes, and hands off to the **reviewer**, copying the lead.
3. **Reviewer** reviews the diff (`git diff main...<branch>`), runs the checks, and either sends findings back to the author (copying the lead) or approves and hands off to **QA**. Two bounces between author and reviewer: the lead steps in.
4. **QA** tests behaviour changes (edge cases, `-race`, 386, platforms it can reach; untested platforms are named) and signs off to the **lead**. Doc-only and test-only changes skip QA.
5. **Lead** verifies the evidence, merges with `--no-ff` and deletes the branch. Only the lead merges to main.
6. **Release** keeps the release checklist and notes for the next tag up to date with what merged, runs the pre-tag checks (diff against the last tag with every commit reviewed, full `go test -race ./...`, vet on five targets, API compatibility check, matched major.minor), and hands the candidate to the **security-auditor** and the lead.
7. **Security-auditor** audits each release range (untrusted-input parsers, fail-open defaults, limits, credentials, history and licences) and gives the lead a verdict: block, tag with known issues, or clear. Findings become senior tasks through the lead.
8. **Lead** asks the lead PM for Josh's yes, then tags both repos and publishes the releases. Release finishes the checklist (Gitea releases, notes, telling the app teams through the lead).

Bugs found anywhere (QA, reviewer, security-auditor, app teams) come to the lead, who files them as tasks for a senior or the junior.

## Contact

Roles message each other with the claude-code-remote `send_message` tool, by session id. Only handoffs and blockers: no progress chatter (Josh asked to save tokens). Only the lead contacts the lead PM, the app PMs or Josh.

## Halt and prepare for handoff (Josh, standing rule)

"if I say to halt and prepare for handoff, that will always mean to stop ASAP when a stopping point can be reached, and write to all the .md files necessary to brief the other team. You will also use this time to clean up stale .md files. Make sure this is known by the other team as well." Every role stops at the nearest clean point and pushes its work in progress; the lead updates HANDOFF.md ("Start here"), TASKS.md, DECISIONS.md and TEAM.md, sweeps stale .md files, runs `git push` and checks each file is on origin/main, and reports to the lead PM. See [HANDOFF.md](HANDOFF.md).

**Coordination files stay in the repo (Josh, standing rule):** HANDOFF.md, TASKS.md (with Josh's list under "Needs Josh"), TEAM.md, DECISIONS.md and PLAN.md are committed and pushed to main, never kept only in a workspace.

## What goes where (lead PM, 2026-12-09)

Every coordination file lives in the repo, committed and pushed to main; nothing lives only in /mnt/project-files, a scratchpad or a workspace.

- **HANDOFF.md**: the incoming team's "Start here" (state, work in flight, first steps) and one short section per role. Long role reports go in release/handoff/<date>-<role>.md, linked from it.
- **TASKS.md**: every open task with owner, state and what it waits on, plus "Needs Josh" (decisions and tests for Josh, in plain English). Finished items are removed; their history is in git log and DECISIONS.md.
- **DECISIONS.md**: settled decisions and Josh's standing rules, dated, quoted verbatim where Josh said them.
- **PLAN.md**: goals, tier order and roadmap.
- **TEAM.md**: roster, flow and this file map.
- **release/**: release notes, checklists, test plans, security and audit reports, branch inventories.

## Token rules (Josh, 2026-12-09; every team and project)

1. Fresh context: hand off at about 350K tokens of context (Josh, 2026-12-10). At a clean point, update HANDOFF.md and the issues, push, and start a fresh lead from HANDOFF.md.
2. Short-lived workers: one worker per batch or task. End it when done; don't keep idle workers.
3. Model fit: Sonnet or Haiku for docs, stale branches and mechanical work. Opus or Fable only for conflicts, review and security.
4. Small output: tests show failures only (`-run`, `| tail`, filtered `-json`). Don't dump full logs or diffs into context; read only the hunks you need.
5. No polling or sleep loops; wait for notifications.
