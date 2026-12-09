# radlib-go and radui-go task list

The running task list for both libraries, kept by the library lead. Josh's main chat and the library project both read it to know where to pick up. The repos' PLAN.md files ("Team and order of work") hold the detail; this file holds the state.

Last updated: Wednesday 2026-12-09, 4:20 PM CT (lead, handoff to the other team's single project lead; see HANDOFF.md "Start here"). Rows L1-L23 match the branch state at that handoff.

**Overall state:** WORKING on bug fixes and testing. 16 bug-round items are done or closed (B1-B16); test coverage (B7) is the one still running. Security pass done: F1 fixed on main; F2-F4 wait on the other team's branches; F5 handed to them. Target: radlib-go and radui-go version matched at v0.5.0. Josh: do NOT release 0.5 yet; no tag, release build or publish.
Code mains as of this update: radlib-go 92e8527, radui-go c341ee7 or later. Last tags: radlib-go v0.4.0, radui-go v0.3.0.

**HALTED (Josh, about 3:55 PM CT, 2026-12-09):** "let's stop", then "get ready for handoff". Every role stopped at a clean point and went idle. Branch state at the halt is the table in HANDOFF.md "Start here"; the tasks below are as the sweep left them. Resume only when Josh or the lead PM says so.

Work order: tier 1 familiarize, tier 2 bugs, tier 3 minor, tier 4 major and releases, tier 5 features. A later tier doesn't start while an earlier one has workable items.

Columns: state (open, in progress, blocked, done), owner role, repo and branch, and what it waits on.

## Lead team pickup (Library Manager, Wed 2026-12-09 3:21 PM CT)
Josh (via the lead PM): the lead team picks up from the other team's 3 PM hand-off; the two teams now hand off to each other.

| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| L1 | Full `go test ./...` and `go test -race ./...` on main, both repos (only touched packages were tested after today's merges) | RL, RU main | open: QA's run stalled on a permission prompt at the halt; no results | QA | |
| L2 | Security re-check of F2-F4, merged without a security review | RL c79fa02 (au/image-webp-exif) | done: all pass (sec/v050-audit Addendum 10); new finding K1 (matroska header-strip prefix) is task L7 | security auditor | |
| L3 | Review and merge radui mrg/hidpi-keys and mrg/a11y-audit (mrg/widget-godoc merged as 1d6e275) | RU | in progress: mrg/a11y-audit (5cdbdaf) reviewer lgtm, QA verdict pending; mrg/hidpi-keys (b5aeb85) senior WIP (PLAN note, known-issue line, rebase after a11y-audit, `-race`, 386) | QA, senior (radui), reviewer, then lead | |
| L4 | Merge the radlib markdown-gfx work | RL fix/au-markdown-gfx-rb (8e57086) | open: rebased, merges cleanly, gates pass; not reviewed. After merge delete au/markdown-gfx, mrg/au-markdown-gfx | reviewer, then lead | |
| L5 | EXPERIMENTAL, WORK IN PROGRESS labels and package docs | both | in progress: radlib web/origin labelled on docs/md-sweep (in review); the other team's list of 7 packages is in its HANDOFF.md, not pushed yet | junior | the other team's HANDOFF.md |
| L6 | Our open fix branches | RL fix/regex-default-limit (cc2118b) | in progress: reviewer lgtm with nits; QA verdict pending. PLAN note and DECISIONS line to paste are in release/handoff/2026-12-09-lm-merge-notes.md | QA, then lead | |
| L8 | radui smooth scroll never ends: a gap under 2 px rounds back and Deadline() stays 0 (widget/scroll.go:118, on main); likely the TestDamageRepaint flake | RU | open | senior (radui) | the hidpi-keys merge |
| L9 | radui partial repaint differs from full at 1.25/1.5/1.75 scale (hidden by a Focus() step in damage_test.go:122; main fails at 1.5) | RU | open | senior (radui) | the hidpi-keys merge |
| L10 | feat/dwg: merge labelled EXPERIMENTAL after a clean-room review | RL feat/dwg (615dd33) | open: rebased on main, labelled, checks pass; needs a fresh clean-room reviewer | clean-room reviewer, then lead | |
| L11 | Security F4a (low): web/html MaxDepth package doc should say that raising it makes selectors like div:has(div div) costly (58 s on 1 MB at 100000) | RL | open | junior | |
| L12 | Security F2/F5: webp, apng and gifanim accept 2^28 pixels by default (16 frames, 780 B → 1 GiB live, 5 s); decide lower defaults (was B14) | RL | open | lead decision, then senior | |
| L13 | radui macOS: two Adapters in one process share the global accessibilityFocusedUIElement stub reply (nsax_darwin.go:251), so the last poll wins; class_darwin.go:52 leaks the class pair if addMethods fails. fix/a11y-darwin-class (66a8c54) was dropped: its fix changed nothing (DefineClass already returns the existing class) | RU | open | senior (radui) | |
| L14 | radlib app/build (dc7a46c, reviewed): version `dev` plus a tag containing "dev" (`devel`) is refused by mistake (fails closed, app.go:247); add a git-describe version case to secure_test.go:88 | RL | open | junior | |
| L15 | radui apps/notes/brand is exported now (was internal); run the documentation gate on it | RU | open | junior | |
| L16 | At release time: radui go.mod pins a radlib pseudo-version (dc7a46c); pin the radlib v0.5.0 tag before tagging radui | RU | waits | release | release |
| L17 | radui fix list in PLAN.md (a11y crash guards and others), planned by the other team, not built (release/handoff-2026-12-09.md section 6) | RU | open | senior (radui) | the branch sweep |
| L18 | sys/serial (Linux): Drain returns EINTR when a concurrent Write runs (termios_linux.go:55 ioctl TCSBRK has no EINTR retry; SIGURG triggers it; 10 of 10 runs in 2 s). Fix: retry on EINTR; rename ioctlSBRKP (it is TCSBRK). Also document the Linux Write/Drain error on hang-up | RL | open (medium) | senior | |
| L19 | sys/serial real Windows and Mac checks: add items 11-15 to PLAN's serial checklist (concurrent Write+Drain 5 min; 300 baud Drain; ResetOutputBuffer during a long Write; Close while Drain is stalled; Mac pty) and confirm the drain-stall false positive (queue cycling 4096 to 3796 reports "drain stalled" at 1.015 s) | RL | open | Josh (with QA's list) | Windows and Mac machines |
| L20 | Finish the exp stubs that silently return input unchanged (11 packages) | RL fix/exp-stubs (bd7d4cb) | in review: all gates green; package ErrUnsupported sentinels wrap errors.ErrUnsupported | reviewer, lead | |
| L21 | exp/scan fix round 2 of 2 (SubImage panics, size-check overflow, MaxPixels cap, nil input, docs, Examples, fuzzers) | RL exp/scan-2 (from exp/scan) | in review: all 6 items fixed with tests, gates green. Not clean after this review: park as EXPERIMENTAL with a known issue | reviewer (Fable), lead | |
| L22 | Merge the rebuilt batch (exp/sketches-2, docs/p2c, docs/api-review, nit fixed) and delete it, its sources and lm/merge-batch-3 | RL lm/merge-batch-4 (6408af5) | in review; see L24 and L25 first | senior, reviewer, lead | |
| L24 | Fetch branches (previous team's security auditor, release/handoff/2026-12-09-ot-security-auditor.md section 2): sketch/fetch-origin is closed, not merged (done, DECISIONS 3:45 PM). net/httpencoding merges as add6564 (be/httpencoding); be/sketch-httpencoding closes (its .go files are identical; carry its 6-line PLAN reviewer note, updated). Each stub package doc says unimplemented up front and nothing on main imports it. be/fetch-core needs tests for its header rule tables, a licence file beside its WPT-derived test data, and docs that name only real symbols, before it merges | RL lm/merge-batch-4 | open | senior, reviewer | |
| L25 | EXPERIMENTAL, WORK IN PROGRESS labels: the previous team listed seven new packages needing the label and two needing a package doc (release/d-packages.md, never pushed). lm/merge-batch-4 6408af5 labelled every sketch/WIP package go doc lists; the reviewer checks each new package on main and the batch has the label and a package doc | RL | open | reviewer, junior | |
| L26 | feat/dwg clean-room review (4:30 PM CT): send back. A degenerate arc (StartAngle -1e-15, EndAngle 0) is written as a full circle (cad/dwg/entities.go:88-93, rad() at :14-24); FuzzWrite finds it in 15 s. Also a typed-nil entity panics (dwg.go check). DECISIONS.md cites release/dwg-provenance.md, which is in no branch. Provenance itself is settled (DECISIONS; Josh 2:54 PM CT and 3:36 PM CT) | RL feat/dwg (615dd33) | open | clean-room senior, then clean-room reviewer | |
| L27 | regex default limit: QA failed TestDefaultLimitCountsScans on GOARCH=386 (wall-clock bound 1.7 s, 386 takes 2.2-3.5 s); budget itself is correct. Fix the test (assert steps, or scale by arch), then merge with the PLAN note and DECISIONS line from release/handoff/2026-12-09-lm-merge-notes.md; DECISIONS line 81 (Unbounded, 1024 steps per unit) is superseded | RL fix/regex-default-limit (cc2118b) | open | junior, QA, lead | |
| L28 | Wall-clock test bounds flake under load (full `go test ./...` on a 4-core box): doc/markdown TestPathological and TestPathologicalIndentedLists, encoding/yaml TestAliasBomb, image/svg TestNestedReferenceBombs, web/css TestLinearBlocks; all pass alone. Scale them like raceTimeScale or assert work done | RL | open (after the sweep) | senior | |

## Needs Josh
Plain English; the PM or the project lead relays these to Josh. (This replaces MORNING.md, Josh's list.)

Open decisions, whenever it suits:
| # | Decision | Notes |
|---|---|---|
| D1 | RadTrace licence and the copyright holder's legal name | The draft says "Radon". |
| D2 | Which packages to bring in from RadTerm, gurl, radlux and radlink, if any | Candidates are in the other team's release/handoff-2026-12-09.md. |
| D3 | Which real GPUs and Macs are available for graphics testing | |
| D4 | When to start a niton (browser) session | |
| D5 | Threads of this project and sessions of other projects push straight to main in both repos; require a branch and a review for everything? | From the other team's hand-off (release/handoff-2026-12-09.md, "What is next" item 4). |

Tests on Josh's machines, whenever it suits:
| # | Test | Waits on |
|---|---|---|
| J5 | RadPad real-Mac checks: menus, submenu click, Cmd+W on the last tab, VoiceOver | Josh's Mac |
| J6 | RadTrace 1.0.0-rc1, once RadTrace resumes: re-test the O/0 fix on Josh's own file, and open the DXFs in AutoCAD 2004 (until then, `"version": "R2004"` in print2cad.json gives 2004-format files from test3) | RadTrace resuming |
| J7 | Windows serial checklist (the step 6 error text matters most) | Windows machine |
| J8 | DWG calibration with dwg-calibration-49b4c25.zip | |
| J9 | radui HiDPI keys on real KDE at 125% and 150% scale, and on real Windows and macOS | Josh's machines |
| J11 | DWG: check the lineweight code table (cad/dwg/lineweight.go:17-52) and the spec page citations against the ODA PDF you uploaded; the clean-room reviewer had no PDF | |
| J12 | radlib sys/notify, tray and portal on a real KDE or GNOME desktop: icon paths with spaces, % or #; a 0.5 ms timeout; restart the notification daemon and the tray host while an app runs; tray menu icons; portal file dialog, OpenURI on a local file and color scheme, native and in Flatpak | Josh's desktop |
| J10 | radui accessibility on a real Mac: VoiceOver announcements (posting target) and the spin button's value | Josh's Mac |

Optional: the app/update Windows test, the Defender submission, code signing, a tag-push allow rule, and removing the old token from Josh's Claude preferences.

## Bug-fix and testing round (now)
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 32 | Merge all open branches (both teams), including J2/J3/J4/B14 taken back by Josh 2:47 PM; skip recently active ones, send back unsound ones | RL + RU | In progress | Reviewer / lead | Nothing |
| B7 | Test gaps: table tests for low-coverage packages | radlib | Paused for branch consolidation (Josh 2:45 PM) | junior, reviewer | |

## Tier 1: familiarize
| # | Task | State | Owner | Waits on |
|---|---|---|---|---|

## Tier 2: bugs and fixes
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 6 | Real-Mac QA checklist (see J5) | radui | blocked | QA + Josh | J5 |

## Tier 3: minor
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 10 | Documentation-gate audit (used, browser, rest) | both | Paused for branch consolidation (Josh 2:45 PM) | junior | |

## Tier 4: major and releases
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 19 | v0.5.0 API review list and api-breaks.txt | radlib | open; check the other team has not started it | senior + reviewer | other team's `tk/apicompat` |
| 21 | API sketch: `a11y.Open(*Options)`, `widget.Run` options, `Root.Step(ev)` (design doc only, no code) | radui `sketch/a11y-run-options` | Paused for branch consolidation (Josh 2:45 PM) | senior, reviewer | no senior tier 3 work left |
| 22 | `Primary+` shortcut token in window (sketch first) | radui | Paused for branch consolidation (Josh 2:45 PM) | senior | |
| 23 | `*gfx.Surface` image cache redesign (sketch first) | radui | Paused for branch consolidation (Josh 2:45 PM) | senior | |
| 24 | v0.5.0 release prep | both | active again: Josh 5:51 PM CT, release both as 0.5.0 once everything is down to main; notes and checklist updated on rel/v0.5.0-docs (nits fixed there; the old 2:41 PM hold no longer applies). Drafts kept: release/v0.5.0-test-plan.md; notes are release/v0.5.0-notes.md and the checklist release/v0.5.0-checklist.md (docs/rel-records, merged in both repos). release/v0.5.0-notes-draft-lead-team.md was never pushed and is lost; fold anything still needed into v0.5.0-notes.md. Deferred reviewer nits for a later docs branch: the checklist's apicompat sha should be 1f844ac; the PLAN.md:154 pointer is obsolete; checklist step 1 should record the reviewer's approval of dc7a46c and the three radui merges | QA, release | Josh |

## Tier 5: features
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 30 | Windows backend check on a real Windows machine | radui | blocked | QA + Josh | Windows machine |
| 31 | Later widgets | radui | open | senior | tier 4 |

## The other team
**Taken back by Josh (Wed 2:47 PM CT): our team now clears these too (if your team also works on them, fine; tell us in TASKS.md). Were handed to you at 2:28 PM:**
1. J2: decide keep or delete for `feat/scan` (unfinished), `release/v0.4` and `rv/mentorsoft-sys`. All three are your branches.
2. J3: `remove/v0.4.0-legacy` (1 commit) removes net/ntlm, crypto/md4 and net/bloburl and breaks those APIs; needs a release note if merged for v0.5.0.
3. J4: repo-survey fold-ins from Josh's other repos. Candidates: RadTerm `vt` terminal core plus Unicode tables and pty/terminfo (radlib `term/vt`), gurl SOCKS/netrc/glob then FTP/LDAP/SMTP/IMAP clients (radlib `net/`), radlux calc and fuzzy matching, radlink vCard. Fuzzy and glob overlap existing sketches. Details in release/handoff-2026-12-09.md.
4. B14 (security F5, Low): image/webp, image/apng and gifanim default to 2^28 pixels; consider lower defaults. See release/sec-pre-v040-pass.md.

**Heads-up for the other team (release notes):** our v0.5.0 notes are release/v0.5.0-notes.md (the separate lead-team draft was never pushed). Your rel/v050 Known Issues line on Hebrew/Arabic marks looks fixed by our radlib 5c9f0d5 + radui 99c7817; please confirm. archive/sevenzip `DefaultMaxFiles` dropped 1,048,576 → 262,144 (behaviour change, override with `ReaderOptions.MaxFiles`), not an API break.

**Heads-up for the other team (a11y):** macOS VoiceOver Expand/Collapse have no action (nsax_darwin.go maps only Click, Increment, Decrement, ShowMenu), and the "Known gaps on macOS" paragraph in radui a11y/a11y.go doesn't say so. Your `ui/a11y-audit` owns those files, so we left it for you.

**Heads-up for the other team:** radlib doc/markdown changed at 28a1410 (block parser nonspace cache). Your `au/markdown-gfx` will need a rebase over it. radui-go now pins radlib-go 5c9f0d5.

Josh (11:28 AM CT): this first coordinated round focuses on bug fixes, and overlap with the other team is fine for now. The no-overlap rule applies from the next handover. We still never delete, rebase or push to their branches.

Josh (11:24 AM CT): two teams work toward v0.5.0 in these repos. This team never reviews, merges, rebases, deletes or pushes to the other team's branches, and checks for overlap before picking up any task, unless the other team asks us to resume their work for them (Josh, 11:25 AM CT). Both files are kept current for the other team's sake. Theirs, by commit trailer (reviewer check, 11:30 AM CT): every branch in both repos except this team's `docs/*` branches, which includes all `au/*`, `be/*`, `fix/*`, `jr/*`, `sketch/*`, `ui/*`, `tk/apicompat`, `feat/dwg`, `rel/v050`, `sec/v050-audit`, `remove/v0.4.0-legacy`, `release/v0.4` and `rv/mentorsoft-sys`, and today's radui-go merges 3143ba7, 264c4a7, 0337646, c1d7bf6, 0d44c89 and 4067794. So tasks 7, 8, 9, 12, 16, 17, 18, 20 and 25 to 29 are theirs: this team does not act on them unless asked.
