# Rad Engineering Team shorthand

**Rule (Josh, 2026-12-09, enforced):** all session output is shorthand: thinking, messages, briefs, handoffs and end-of-turn text, for leads, workers and subagents alike. English only in commits, code comments, docs and .md prose, release notes and PR text. Only the lead PM writes to Josh in plain English; where a role skill says to report to the owner in plain English, for these teams that is the lead PM's job. Every brief starts with: "Read SHORTHAND.md. All output shorthand. Prose = bounced." A prose report is bounced with "shorthand" and its sender re-briefed.

### Token rules (Josh, 2026-12-09; every team and project)

1. Fresh context: no session runs past about 150K tokens of context. At a clean point, update HANDOFF.md and TASKS.md, push, end the session, and start a fresh one from HANDOFF.md. Leads too.
2. Short-lived workers: one worker per batch or task. End it when done; don't keep idle workers.
3. Model fit: Sonnet or Haiku for docs, stale branches and mechanical work. Opus or Fable only for conflicts, review and security.
4. Small output: tests show failures only (`-run`, `| tail`, filtered `-json`). Don't dump full logs or diffs into context; read only the hunks you need.
5. Shorthand is mandatory for messages, reports, briefs and end-of-turn text. Reasoning may use shorthand for routine work; reviewers and security auditors reason in normal language.
6. No polling or sleep loops; wait for notifications.
7. Codes: only those in SHORTHAND.md; add a new one there first.

For Claude-to-Claude messages, briefs, worker reasoning and status reports only. Anything for Josh, plus commits, code comments, docs, README, release notes, DECISIONS.md and PR text, stays in plain English.

Rules:
- A code is a whole word. It never matches inside another word (`br` is not `brk`).
- Codes are case-sensitive, but no two codes differ only by case.
- Every code has exactly one meaning. A new code is added here (and to TEAM.md) before anyone uses it.
- SHAs are 7 characters. Versions: `vXYZ` = vX.Y.Z (`v050` = v0.5.0).

Status column: **current** = already in plugin v2.2.0. **new** = added Dec 9 2026. **changed** = renamed to remove a clash.

## 1. Status

| Code | Meaning | Status |
|---|---|---|
| ✓ | done / pass | current |
| ✗ | fail / not done | current |
| WIP | in progress | current |
| blk | blocked | current |
| wf | waiting for | current |
| hld | on hold (deliberately parked) | new |
| pnd | pending (queued, not started) | new |
| prt | partly done | new |
| skp | skipped | new |
| unv | not verified | new |
| obs | stale / obsolete | new |
| dup | duplicate of another item | new |
| wnf | won't fix | new |
| flk | flaky (passes and fails on the same code) | new |
| rgr | regression | new |

## 2. People, teams and roles

| Code | Meaning | Status |
|---|---|---|
| J | Josh | current |
| PM | project manager (main-chat Claude) | current |
| LM | library lead | current |
| S | senior engineer | current |
| Jr | junior engineer | current |
| Q | QA engineer | current |
| R | reviewer | current |
| RE | release engineer | changed (was `Rel`, clashed with `rel`) |
| SA | security auditor | changed (was `Sec`, clashed with `sec`) |
| OT | the other team | new |
| own | owner | new |
| asg | assigned to | new |

## 3. Models

| Code | Meaning | Status |
|---|---|---|
| Op | Opus | new |
| Sn | Sonnet | new |
| Hk | Haiku | new |
| Fb | Fable | new |

## 4. Projects, repos and files

| Code | Meaning | Status |
|---|---|---|
| RL | radlib-go | current |
| RU | radui-go | current |
| RT | RadTrace | current |
| MS | MentorSoft | current |
| PL | PLAN.md | new |
| DC | DECISIONS.md | new |
| TK | TASKS.md | new |
| TM | TEAM.md | new |
| RM | README | new |
| CL | CHANGELOG | new |
| pd | package doc comment | new |
| lic | license file | new |
| R04 | DXF R2004 / AC1018 | current |

## 5. Git and review flow

| Code | Meaning | Status |
|---|---|---|
| br | branch | current |
| mrg | merged | current |
| rv | review | current |
| tg | tag | current |
| PR | pull request | new |
| rb | rebase | new |
| cf | merge conflict | new |
| cp | cherry-pick | new |
| ff | fast-forward | new |
| del | deleted | new |
| atg | archive tag (kept before a branch is deleted) | new |
| sb | sent back to author | new |
| blkr | review blocker (must fix before merge) | new |
| sf | should fix (not blocking) | new |
| nit | nitpick (optional) | new |
| lgtm | approved, ready to merge | new |

## 6. Kinds of work

| Code | Meaning | Status |
|---|---|---|
| bg | bug | new |
| fx | fix | new |
| ft | feature | new |
| rf | refactor | new |
| tst | tests added or changed | new |
| dx | docs change | new |
| brk | breaking API change | new |
| exp | experimental (EXPERIMENTAL, WORK IN PROGRESS label) | new |
| dpr | deprecated | new |
| prov | code provenance / origin | new |
| cr | clean-room | new |

## 7. Builds, tests and checks

| Code | Meaning | Status |
|---|---|---|
| -r | `go test -race` | current |
| ac | apicompat | current |
| sec | security audit | current |
| bd | `go build` | new |
| vt | `go vet` | new |
| fz | fuzz test | new |
| cov | test coverage | new |
| bm | benchmark | new |
| x386 | `GOARCH=386` build/vet | new |
| xp | cross-platform build (all targets) | new |
| ck | checklist | current |

## 8. Platforms and where it ran

| Code | Meaning | Status |
|---|---|---|
| lnx | Linux | new |
| win | Windows | new |
| mac | macOS | new |
| fed | Fedora (Josh's machine) | new |
| wine | ran under Wine | new |
| vm | virtual machine | new |
| real | real machine | new |
| ci | CI runner | new |
| cld | cloud container | new |

## 9. Releases

| Code | Meaning | Status |
|---|---|---|
| rel | release | current |
| rc | release candidate | current |
| nt | notes | current |
| ki | known issue | current |
| v050 | v0.5.0 (pattern `vXYZ`) | current |
| pin | pinned to a tag | new |

## 10. Severity

| Code | Meaning | Status |
|---|---|---|
| sevH | high severity | new |
| sevM | medium severity | new |
| sevL | low severity | new |

## 11. Messaging and process

| Code | Meaning | Status |
|---|---|---|
| nxt | next | current |
| req | request | current |
| eta | estimated time | current |
| nb | note well | current |
| fyi | for your info | current |
| ho | handoff | new |
| brf | brief | new |
| nJ | needs Josh's decision | new |
| esc | escalated to the lead | new |
| q? | open question | new |
| re: | about / regarding | new |
| → | then / leads to | new |
| ∵ | because | new |
| w/ | with | new |
| w/o | without | new |

## Example

Plain: "The reviewer merged the 7z fix to radlib main at 92e8527 after the race tests and vet passed on Linux in the cloud container; the branch was deleted after an archive tag. Next, the senior rebases the HTTP encoding branch, which has a merge conflict."

Shorthand: `R: 7z fx mrg RL (92e8527) ∵ -r ✓ vt ✓ lnx cld; br del after atg. nxt S rb be/httpencoding (cf).`
