# Rad Libraries team

The team that builds radlib-go and radui-go. It runs on the Rad Engineering Team skills: every member loads its role's skill (`rad-engineering-team:engineer-<role>`), works only in that role, replies in the shared handoff format (Status, Role and task, Result, Evidence, Not done, Risks, Next) and never merges its own work. If a session cannot load the skill (the plugin is not enabled everywhere), it reads the same text from team/ on radlib-go main (copied from rad-engineering-team 2.1.0 on 2026-12-09) and follows it exactly. Set up 2026-12-09 ~10:30 AM CT on Josh's instruction via the lead PM: "All 7 roles minimally. All hooked into one another." Decisions are logged in [DECISIONS.md](DECISIONS.md); the plan is [PLAN.md](PLAN.md). radlib-go and radui-go carry the same file.

## Above the team

- **Josh**: owner. Approves every tag, in the lead's session.
- **Lead PM** (session_0128EypZHUZTuPDtxcuxbtZt): coordinates the three teams (Rad Libraries, RadTrace, MentorSoft). Its confirmations count as Josh's yes. Only the lead contacts it, and only for tags, blockers or things that need Josh.
- **App teams**: RadTrace PM (session_0128Eypc6aoWcfnc9pxh8wSa) and MentorSoft PM (session_0128EypbEospCgxrnfd4V47g, paused). They report library bugs to the lead; the library team fixes them. The library team does not plan or ship app releases.

## Roster

| Role | Who | Session | Model | Reports to | Hands off to | Status (2026-12-09 10:40 AM CT) |
|---|---|---|---|---|---|---|
| lead | Library Manager | session_0128EypZtoaAzXnzsSL2NX6U | Opus | lead PM, Josh | release (merged work), reviewer (briefs) | active: v0.5.0 integration |
| senior, radlib | Toolkit worker | session_0128EypahN2CMmLG41tETSrW | Opus | lead | reviewer | active: fail-open security fixes, tk/apicompat fixes |
| senior, radui | UI/GPU worker | session_0128EypZjh9CBmyAh3n1Nm6Q | Opus | lead | reviewer | active: v0.5.0 fixes and docs only; A11Y parity and GPU idle |
| senior, clean-room DWG | DWG clean-room | session_0128EypbJT9kjh9QQMQib9oQ | Opus | lead | reviewer (one that has never seen LibreDWG) | idle (feature paused) |
| junior | RadLib Junior | session_0128EypZpwekBsBMMg1LKvk5 | Sonnet (Haiku for mechanical work) | lead | reviewer | active: API-review doc fixes for v0.5.0 |
| reviewer | Browser Engine worker (browser work paused) | session_0128EypYwjRFdjr1veqG3Qpq | Fable medium (Opus for small diffs) | lead | QA | active: v0.5.0 range review |
| QA | Audits worker | session_0128EypYXmWnvU9SSvzWQuuP | Opus | lead | lead (sign-off to merge) | active: v0.5.0 QA, -race sweep |
| release | RadLib Release | session_0128EypZjsoFa5NY7yXzouvV | Sonnet | lead | security-auditor, lead | active: v0.5.0 checklist and notes |
| security-auditor | RadLib Security Auditor | session_0128EypaemzbDx2SsYF8DbDC | Fable (Opus for small diffs) | lead | lead (tag verdict), release | active: v0.5.0 range audit |

Only work on today's plan runs (v0.5.0 review and fixes, the handoff tiers in order, the API stability review); everything else is idle. A role with nothing on that plan is marked idle here and its session stops at a clean point (WIP pushed to its branch). The lead updates this column when work starts or stops; the lead adds a session or a thread in its own session for a role whenever that helps (Josh: "I dont care if lib lead makes new sessions.").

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

All chat between sessions and in reasoning uses shorthand. Commit messages, docs and release notes stay in plain English. A prose report is sent back with "shorthand".

- End-of-turn text (every session, lead included): at most 3 lines of summary, no detail. Josh asks if he wants more (PM, 2026-12-09).
- Format: `item: state (sha7)`, one line per item, no preamble or recap. Briefs are bullets with only the needed facts.
- Codes (canonical; add a new code here before using it):
  - State: ✓ done, ✗ fail, WIP, blk blocked, wf waiting for, rv review, mrg merged, ki known issue.
  - Things: br branch, tg tag, rel release, rc release candidate, ck checklist, nt notes, -r `go test -race`, ac apicompat, sec security audit, nxt next, req request, eta, nb, fyi.
  - Who: J Josh (only), PM lead PM, LM lead (Library Manager), S senior, Jr junior, Q QA, R reviewer, Rel release, Sec security auditor.
  - Projects: RL radlib-go, RU radui-go, RT RadTrace, MS MentorSoft.
  - Versions: vXYZ = vX.Y.Z (v050 = v0.5.0); R04 = DXF R2004.
