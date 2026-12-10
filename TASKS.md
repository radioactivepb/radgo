# radlib-go and radui-go task list

The running task list for both libraries, kept by the library lead. Josh's main chat and the library project both read it to know where to pick up. The repos' PLAN.md files ("Team and order of work") hold the detail; this file holds the state.

Last updated: Wednesday 2026-12-09, 4:20 PM CT (lead, handoff to the other team's single project lead; see HANDOFF.md "Start here"). Rows L1-L23 match the branch state at that handoff.

**State at v0.5.0 (2026-12-10, project lead):** both repos are main-only; radlib-go and radui-go v0.5.0 are being tagged per Josh (5:51 PM CT 12-09). Earlier text below is history.

**Overall state:** WORKING on bug fixes and testing. 16 bug-round items are done or closed (B1-B16); test coverage (B7) is the one still running. Security pass done: F1 fixed on main; F2-F4 wait on the other team's branches; F5 handed to them. Target: radlib-go and radui-go version matched at v0.5.0. Josh: do NOT release 0.5 yet; no tag, release build or publish.
Code mains as of this update: radlib-go 92e8527, radui-go c341ee7 or later. Last tags: radlib-go v0.4.0, radui-go v0.3.0.

**HALTED (Josh, about 3:55 PM CT, 2026-12-09):** "let's stop", then "get ready for handoff". Every role stopped at a clean point and went idle. Branch state at the halt is the table in HANDOFF.md "Start here"; the tasks below are as the sweep left them. Resume only when Josh or the lead PM says so.

Work order: tier 1 familiarize, tier 2 bugs, tier 3 minor, tier 4 major and releases, tier 5 features. A later tier doesn't start while an earlier one has workable items.

Columns: state (open, in progress, blocked, done), owner role, repo and branch, and what it waits on.

## Lead team pickup (Library Manager, Wed 2026-12-09 3:21 PM CT)
Josh (via the lead PM): the lead team picks up from the other team's 3 PM hand-off; the two teams now hand off to each other.

| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| L9 | radui partial repaint differs from full repaint (fractional and integer scales). Root cause is radlib image/gfx: shapes were rasterized over shape ∩ clip, and box blurs rounded per pass. radlib fix/gfx-clip-raster (2a7f5b5) makes gfx clip-invariant (TestClipInvariance) and NEEDS REVIEW (Opus/Fable). radui fix/partial-repaint-scale (6f4631a) has a 20%-slower column workaround (stripCanvas) plus a real culling fix (paintTree overflowMargin) and new partial-vs-full tests. Plan: review and merge the gfx fix, tag radlib v0.5.1 (Josh's yes), pin it in radui, drop stripCanvas/stripAlign from the radui branch keeping the culling fix and tests, review, merge | RL + RU | in progress | reviewer, then radui senior | |
| L11 | Security F4a (low): web/html MaxDepth package doc should say that raising it makes selectors like div:has(div div) costly (58 s on 1 MB at 100000) | RL | open | junior | |
| L12 | Security F2/F5: webp, apng and gifanim accept 2^28 pixels by default (16 frames, 780 B → 1 GiB live, 5 s); decide lower defaults (was B14) | RL | open | lead decision, then senior | |
| L13 | radui macOS: two Adapters in one process share the global accessibilityFocusedUIElement stub reply (nsax_darwin.go:251), so the last poll wins; class_darwin.go:52 leaks the class pair if addMethods fails. fix/a11y-darwin-class (66a8c54) was dropped: its fix changed nothing (DefineClass already returns the existing class) | RU | open | senior (radui) | |
| L15 | radui apps/notes/brand is exported now (was internal); run the documentation gate on it | RU | open | junior | |
| L17 | radui fix list in PLAN.md (a11y crash guards and others), planned by the other team, not built (release/handoff-2026-12-09.md section 6) | RU | open | senior (radui) | the branch sweep |
| L19 | sys/serial real Windows and Mac checks: add items 11-15 to PLAN's serial checklist (concurrent Write+Drain 5 min; 300 baud Drain; ResetOutputBuffer during a long Write; Close while Drain is stalled; Mac pty) and confirm the drain-stall false positive (queue cycling 4096 to 3796 reports "drain stalled" at 1.015 s) | RL | open | Josh (with QA's list) | Windows and Mac machines |
| L28 | Wall-clock test bounds flake under load. fix/timing-tests (f3965ee, internal/testutil CheckGrowth/CheckRatio/Scale) SENT BACK: (1) measure() returns on the first accepted pair, so load can pass quadratic code (5/40 runs); take the fastest of all runs; (2) svg TestNestedReferenceBombs timing is dominated by the 1000 px raster, so quadratic growth scores <2 and passes: time only the scaling part, x8 sizes, max exp 1.6, or count work; (3) web/css TestDeepNesting still fails under load (Scale(5s)); (4) text/regex limit_test.go:23 `deadline = 20*time.Second` unscaled | RL fix/timing-tests | in review: round 2 pushed (all four fixed; L36 TestLargeClassCompileScales folded in) | reviewer | |
| L32 | Follow-ups: media.ErrUnsupported (and video/av1 errUnsupported) wrap errors.ErrUnsupported; sketches-2 stubs `panic("sketch")` in functions with an error result should return ErrUnsupported (fix/exp-stubs convention); radui Pop re-focuses after the user cleared focus and loses focus when modals close out of order (widget/root.go:463); cad/dxf and cad/dwg near-full-turn arc from angle difference; EncodeDCZ has no dictionary size cap | both | open | senior | |
| L33 | Security R3 (Medium, new): media/matroska parseCues re-sorts all cues on every Cues element and has no cue-count cap; quadratic (1 MB: 9.2 s, 2 MB: 36.9 s) inside NewReader. Fix: sort once after the header loop, cap total cues (release/sec-v050-audit.md Addendum 16) | RL | open | senior, security re-check | |
| L34 | Security R4 (Medium, untrusted patterns only, new): text/regex named groups: each named backreference stores every same-named group index (10k groups + 10k \\k<g>: 2.4 s, 939 MiB retained, quadratic); distinct-name lookup is linear (100k groups: 33 s). Fix: name→indices map, refs share one list, cap group and backreference counts (Addendum 16) | RL | open | senior, security re-check | |
| L35 | Security R1 residual (Low): raw (unencoded) Matroska CodecPrivate is not charged to the 64 MiB header budget; 1024 tracks x 1 MiB retain 1 GiB. Charge it to the same budget (Addendum 16) | RL | open | senior | |
| L36 | Small nits from wave-1 reviews: web/fetch/fetch.go Request.URL doc lowercase 'the' after a period; over-80-column rewraps in fetch.go/headers.go and image/ico/doc.go; image/vectorize/cleanup.go:10 'a few full passes' vs doc.go 'about eight'; text/regex/compile.go:8 memo comment ('nil after' is not true, or clear cx.memo before storing contexts); text/regex TestLargeClassCompileScales wall-clock bound (fold into L28's testutil); matroska error text puts 'matroska:' mid-string ('more than 1024 tracks: matroska: element too large') | RL | open | junior | |

## Needs Josh
Plain English; the PM or the project lead relays these to Josh. (This replaces MORNING.md, Josh's list.)

Open decisions, whenever it suits:
| # | Decision | Notes |
|---|---|---|
| D2 | Which packages to bring in from RadTerm, gurl, radlux and radlink, if any | Candidates are in the other team's release/handoff-2026-12-09.md. |
| D3 | Which real GPUs and Macs are available for graphics testing | |
| D4 | When to start a niton (browser) session | |
| D5 | Threads of this project and sessions of other projects push straight to main in both repos; require a branch and a review for everything? | From the other team's hand-off (release/handoff-2026-12-09.md, "What is next" item 4). |

Tests on Josh's machines, whenever it suits:
| # | Test | Waits on |
|---|---|---|
| J5 | RadPad real-Mac checks: menus, submenu click, Cmd+W on the last tab, VoiceOver | Josh's Mac |
| J7 | Windows serial checklist (the step 6 error text matters most) | Windows machine |
| J8 | DWG calibration with dwg-calibration-49b4c25.zip | |
| J9 | radui HiDPI keys on real KDE at 125% and 150% scale, and on real Windows and macOS | Josh's machines |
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
| 24 | v0.5.0 release prep | both | active again: Josh 5:51 PM CT, release both as 0.5.0 once everything is down to main; notes and checklist updated on rel/v0.5.0-docs (nits fixed there; the old 2:41 PM hold no longer applies). Drafts kept: release/v0.5.0-test-plan.md; notes are release/v0.5.0-notes.md and the checklist release/v0.5.0-checklist.md (docs/rel-records, merged in both repos). release/v0.5.0-notes-draft-lead-team.md was never pushed and is lost; fold anything still needed into v0.5.0-notes.md. | QA, release | Josh |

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
