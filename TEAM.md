# Rad Libraries team

The team that builds radlib-go and radui-go. It runs on the Rad Engineering Team skills: every member loads its role's skill (`rad-engineering-team:engineer-<role>`), works only in that role, replies in the shared handoff format (Status, Role and task, Result, Evidence, Not done, Risks, Next) and never merges its own work. If a session cannot load the skill (the plugin is not enabled everywhere), it reads the same text from team/ on radlib-go main (copied from rad-engineering-team 2.1.0 on 2026-12-09) and follows it exactly. Set up 2026-12-09 ~10:30 AM CT on Josh's instruction via the lead PM: "All 7 roles minimally. All hooked into one another." Decisions are logged in [DECISIONS.md](DECISIONS.md); the plan is [PLAN.md](PLAN.md). radlib-go and radui-go carry the same file.

## Above the team

- **Josh**: owner. Approves every tag, in the lead's session.
- **Lead PM** (session_0128EypZHUZTuPDtxcuxbtZt): coordinates the three teams (Rad Libraries, RadTrace, MentorSoft). Its confirmations count as Josh's yes. Only the lead contacts it, and only for tags, blockers or things that need Josh.
- **App teams**: RadTrace PM (session_0128Eypc6aoWcfnc9pxh8wSa) and MentorSoft PM (session_0128EypbEospCgxrnfd4V47g, paused). They report library bugs to the lead; the library team fixes them. The library team does not plan or ship app releases.

## Roster

| Role | Who | Session | Model | Reports to | Hands off to | Status (2026-12-09 3:45 PM CT) |
|---|---|---|---|---|---|---|
| lead | Library Manager | session_0128EypZtoaAzXnzsSL2NX6U | Opus | lead PM, Josh | release (merged work), reviewer (briefs) | active: branch sweep to main-only, Josh's first steps |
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

## Chat shorthand (Josh, 2026-12-09; required)

**Rule (Josh, 2026-12-09, enforced):** all session output is shorthand: thinking, messages, briefs, handoffs and end-of-turn text, for leads, workers and subagents alike. English only in commits, code comments, docs and .md prose, release notes and PR text. Only the lead PM writes to Josh in plain English; where a role skill says to report to the owner in plain English, for these teams that is the lead PM's job. Every brief starts with: "Read SHORTHAND.md. All output shorthand. Prose = bounced." A prose report is bounced with "shorthand" and its sender re-briefed.

All chat between sessions and in reasoning uses shorthand. Commit messages, docs and release notes stay in plain English. A prose report is sent back with "shorthand".

- End-of-turn text (every session, lead included): at most 3 lines of summary, no detail. Josh asks if he wants more (PM, 2026-12-09).
- Format: `item: state (sha7)`, one line per item, no preamble or recap. Briefs are bullets with only the needed facts.
- All shorthand codes are in [SHORTHAND.md](SHORTHAND.md). It is the only reference; don't use a code that isn't in it. New codes go there first.

## Halt and prepare for handoff (Josh, standing rule)

"if I say to halt and prepare for handoff, that will always mean to stop ASAP when a stopping point can be reached, and write to all the .md files necessary to brief the other team. You will also use this time to clean up stale .md files. Make sure this is known by the other team as well." Every role stops at the nearest clean point and pushes its work in progress; the lead updates HANDOFF.md ("Start here"), TASKS.md, DECISIONS.md and TEAM.md, sweeps stale .md files, runs `git push` and checks each file is on origin/main, and reports to the lead PM. See [HANDOFF.md](HANDOFF.md).

**Coordination files stay in the repo (Josh, standing rule):** "Make sure it is known that all md files like tasks handoff morning shorthand etc will stay in the repo!" HANDOFF.md, TASKS.md (with Josh's list under "Needs Josh"), SHORTHAND.md, TEAM.md, DECISIONS.md and PLAN.md are committed and pushed to main, never kept only in a workspace.

## What goes where (lead PM, 2026-12-09)

Every coordination file lives in the repo, committed and pushed to main; nothing lives only in /mnt/project-files, a scratchpad or a workspace.

- **HANDOFF.md**: the incoming team's "Start here" (state, work in flight, first steps) and one short section per role. Long role reports go in release/handoff/<date>-<role>.md, linked from it.
- **TASKS.md**: every open task with owner, state and what it waits on, plus "Needs Josh" (decisions and tests for Josh, in plain English). Finished items are removed; their history is in git log and DECISIONS.md.
- **DECISIONS.md**: settled decisions and Josh's standing rules, dated, quoted verbatim where Josh said them.
- **PLAN.md**: goals, tier order and roadmap.
- **TEAM.md**: roster, flow and this file map.
- **SHORTHAND.md**: the shorthand codes; the only reference.
- **release/**: release notes, checklists, test plans, security and audit reports, branch inventories.

## Token rules (Josh, 2026-12-09; every team and project)

1. Fresh context: no session runs past about 150K tokens of context. At a clean point, update HANDOFF.md and TASKS.md, push, end the session, and start a fresh one from HANDOFF.md. Leads too.
2. Short-lived workers: one worker per batch or task. End it when done; don't keep idle workers.
3. Model fit: Sonnet or Haiku for docs, stale branches and mechanical work. Opus or Fable only for conflicts, review and security.
4. Small output: tests show failures only (`-run`, `| tail`, filtered `-json`). Don't dump full logs or diffs into context; read only the hunks you need.
5. Shorthand is mandatory for messages, reports, briefs and end-of-turn text. Reasoning may use shorthand for routine work; reviewers and security auditors reason in normal language.
6. No polling or sleep loops; wait for notifications.
7. Codes: only those in SHORTHAND.md; add a new one there first.
