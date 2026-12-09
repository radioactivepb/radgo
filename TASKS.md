# radlib-go and radui-go task list

The running task list for both libraries, kept by the library lead. Josh's main chat and the library project both read it to know where to pick up. The repos' PLAN.md files ("Team and order of work") hold the detail; this file holds the state.

Last updated: Wednesday 2026-12-09, 2:40 PM CT (lead). Focus: finish bug fixes and testing, then tier 3 (Josh, 2:35 PM CT).

**Overall state:** WORKING on bug fixes and testing. 16 bug-round items are done or closed (B1-B16); test coverage (B7) is the one still running. Security pass done: F1 fixed on main; F2-F4 wait on the other team's branches; F5 handed to them. Target: radlib-go and radui-go version matched at v0.5.0. Josh: do NOT release 0.5 yet; no tag, release build or publish.
Code mains as of this update: radlib-go 92e8527, radui-go c341ee7 or later. Last tags: radlib-go v0.4.0, radui-go v0.3.0.

Work order: tier 1 familiarize, tier 2 bugs, tier 3 minor, tier 4 major and releases, tier 5 features. A later tier doesn't start while an earlier one has workable items.

Columns: state (open, in progress, blocked, done), owner role, repo and branch, and what it waits on.

## Needs Josh
| # | Task | Waits on |
|---|---|---|
| J1 | Go to start work | done, 11:21 AM CT |
| J2 | Keep or delete `feat/scan`, `release/v0.4`, `rv/mentorsoft-sys` | handed to the other team (Josh, 2:28 PM CT) |
| J3 | `remove/v0.4.0-legacy` (removes net/ntlm, crypto/md4, net/bloburl; breaks APIs) | handed to the other team (Josh, 2:28 PM CT) |
| J4 | Repo-survey fold-ins (RadTerm vt/pty/terminfo, gurl SOCKS/netrc/glob/FTP/LDAP/SMTP/IMAP, radlux calc, fuzzy, radlink vCard) | handed to the other team (Josh, 2:28 PM CT) |
| J5 | Real-Mac checks: stuck menus, submenu crash, Cmd+W, VoiceOver | Josh's Mac back online |

## Bug-fix and testing round (now)
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| B1 | Bug hunt: race tests, vet on 5 platforms, fuzz smoke on all 186 targets | both | done: no new bugs; only the two -race timing tests (markdown fixed, css waits on the other team's `fix/v050-race-timing`) | QA | |
| B2 | Windows `file://` URI leading-slash fix | radui | done: merged 87af446; not run on real Windows | senior, reviewer | |
| B3 | PDF right-to-left text extracted wrong (root cause in radlib doc/pdf ToUnicode) | radlib merged 5c9f0d5; radui merged 99c7817 (pins radlib 5c9f0d5) | done | senior, reviewer | |
| B4 | DXF writer dropped height-0 TEXT; now written at new `Options.TextHeight` (default 2.5 mm) | radlib | done: merged 002a818; not checked in AutoCAD or ezdxf | senior, reviewer | |
| B5 | AppImage runtime checksum pin | radlib | done: already on main (44b0390, `AppImageOptions.RuntimeSHA256`); no build.go sets real hashes yet | junior | |
| B6 | Security pass on older code (report: release/sec-pre-v040-pass.md) | radlib | done: risk High. F2-F4 already fixed on the other team's `au/image-webp-exif` and `au/web-html-css` (not merged) | security auditor | |
| B12 | F1 High: 7z reader huge allocation from tiny files | radlib | done: on main 92e8527 (shared header budget, names charged, ≤384 MiB at defaults, documented) | senior, reviewer, security auditor | |
| B13 | F6 Low: jwt `Required` accepted a null claim | radlib | done: merged c375b4a | senior, reviewer | |
| B14 | F5 Low: 2^28-pixel (~268M) default limits in image/webp, image/apng, gifanim are too generous (sec-pre-v040-pass.md) | radlib | handed to the other team (Josh, 2:28 PM CT) | other team | |
| B15 | Fast 7z header fuzzer (~4,100 execs/s) | radlib | done: on main 92e8527 | senior, reviewer | |
| B16 | net/ssh plain cipher rejected an empty payload | radlib | done: on main 92e8527 | senior, reviewer | |
| B17 | Three compiled test binaries (~23 MB) committed to radlib main: compress/zstd/zstd.test, image/svg/svg.test, web/css/cascade/cascade.test; remove and add a .gitignore for `*.test` (keeping web/html/testdata JSON .test files) | radlib `fix/remove-test-binaries` | in review (9721549) | junior | |
| B7 | Test gaps: table tests for low-coverage packages | radlib | 5 on main (92e8527): dnsmsg 44→97%, ssh 39→56%, media 47→100%, utf8g 49→100%, spell 60→70%. Next: net/turn, image/svg, sys/autostart, intl/message, font/shape. Skipped for overlap: sys/portal, radui window/gfx/wayland, net/http3, net/quic, cad/drawing | junior, reviewer | |
| B8 | Cross-platform: test binaries compile for darwin arm64/amd64, windows, freebsd; radui race tests against radlib main | both | done: all pass (cross-compiled only; real Mac and Windows runs wait on Josh) | QA | |
| B9 | widget fileURLPath: `file:` URLs with no path lost the dropped text | radui | done: merged c341ee7 | junior, reviewer | |
| B10 | doc/markdown: deeply nested lists were O(depth³) slow; now cached like cmark | radlib | done: merged 28a1410 | senior, reviewer | |
| B11 | web/css TestLinearBlocks times out under -race only | radlib | closed: the other team's `fix/v050-race-timing` already fixes it; our branch deleted | junior | |

## Tier 1: familiarize
| # | Task | State | Owner | Waits on |
|---|---|---|---|---|
| 1 | All roles read handoff, PLAN.md, DECISIONS.md, TEAM.md | done | all | |

## Tier 2: bugs and fixes
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 2 | Review and merge a11y fix branches | radui | done: 3 merged by the other team (3143ba7, 264c4a7, 0337646); `fix/a11y-darwin-class` is theirs and stays open (reviewer finding in radui-go DECISIONS.md: no behaviour change) | reviewer | |
| 3 | Review and merge PDF ActualText fix | radui | done: merged by the other team (c1d7bf6); RTL bug fixed by us as B3 | reviewer, junior | |
| 4 | Confirm DXF zero-height text and EncodeFile fixes | radlib | done: both on main (a8830f4, 5ae60a9); `fix/dxf-followups` already gone | reviewer | |
| 5 | Security pass over older code | radlib | done: see B6 | security auditor | |
| 6 | Real-Mac QA checklist (see J5) | radui | blocked | QA + Josh | J5 |

## Tier 3: minor
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 7 | Review and merge docs and audit branches (`au/docs-*`, `au/api-review`, `au/fuzz-*`, `au/image-webp-exif`, `au/intl-tables`, `au/zstd-squashfs`, `au/text`, `au/web-html-css`, `au/sys-desktop`, `au/markdown-gfx`) | radlib | other team's branch: not ours unless they ask | other team | |
| 8 | Pick one of `au/sys-ffi-objc` / `-2`, delete the other | radlib | other team's branch: not ours unless they ask | other team | |
| 9 | Check `be/httpencoding` vs its sketch; review or close | radlib | other team's branch: not ours unless they ask | other team | |
| 10 | Documentation-gate audit (used, browser, rest) | both | in progress after B7 (`docs/gate-audit-*`) | junior | |
| 12 | Record paused `sketch/*` branches as planned items in PLAN.md | radlib | other team's branch: not ours unless they ask | other team | |
| 13 | Delete merged branches | both | done: none fully merged, nothing deleted | junior | |
| 13a | Record v0.5.0 match, two-team rules and TASKS.md copies | both | done: merged (RL 21c804c, 5eadcee; RU 769e692, cc16598) | junior, reviewer | |
| 14 | `RADUI_A11Y` parsing parity, package doc sample, macOS Expand/Collapse note | radui | closed: parity and sample already on main (907dc05, e795d4c); Expand/Collapse note left to the other team (their `ui/a11y-audit` owns a11y.go) | junior | |
| 15 | Windows `file://` URI leading-slash fix | radui | done: see B2 | senior | |
| 16 | Finish `ui/widget-godoc`, `ui/a11y-audit`, `ui/hidpi-keys` | radui | other team's branch: not ours unless they ask | other team | |
| 17 | Keep `be/fetch-core` as web/fetch pick-up point | radlib | other team's branch: not ours unless they ask | other team | |

## Tier 4: major and releases
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 18 | Review and merge API compatibility check | radlib `tk/apicompat` | other team's branch: not ours unless they ask | other team | |
| 19 | v0.5.0 API review list and api-breaks.txt | radlib | open; check the other team has not started it | senior + reviewer | other team's `tk/apicompat` |
| 20 | Legacy removal (see J3) | radlib `remove/v0.4.0-legacy` | other team's branch: not ours unless they ask | other team | |
| 21 | API sketch: `a11y.Open(*Options)`, `widget.Run` options, `Root.Step(ev)` (design doc only, no code) | radui `sketch/a11y-run-options` | sketch written (23d7344), in design review | senior, reviewer | no senior tier 3 work left |
| 22 | `Primary+` shortcut token in window (sketch first) | radui | in progress, overlap check vs their `ui/hidpi-keys` | senior | |
| 23 | `*gfx.Surface` image cache redesign (sketch first) | radui | in progress after 22 | senior | |
| 24 | v0.5.0 prep only, no tag: QA test plan; release engineer drafts notes from DECISIONS.md and merged commits since v0.4.0/v0.3.0 | both | in progress (prep) | QA, release | all commits reviewed + Josh's yes before any tag |

## Tier 5: features
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 25 | Repo-survey fold-ins | radlib | handed to the other team (J4) | other team | |
| 26 | Clean-room DWG (`feat/dwg` not merged until provenance confirmed) | radlib `feat/dwg` | other team's branch: not ours unless they ask | other team | |
| 27 | JS engine (staged across workers) | radlib `sketch/js-engine` | other team's branch: not ours unless they ask | other team | |
| 28 | Web platform: fetch, DOM, layout, CSP | radlib `be/fetch-core`, `sketch/web-*` | other team's branch: not ours unless they ask | other team | |
| 29 | GPU renderer | radui `sketch/gpu-renderer` | other team's branch: not ours unless they ask | other team | |
| 30 | Windows backend check on a real Windows machine | radui | blocked | QA + Josh | Windows machine |
| 31 | Later widgets | radui | open | senior | tier 4 |

## The other team
**Handed to the other team by Josh (Wed 2:28 PM CT), please pick up:**
1. J2: decide keep or delete for `feat/scan` (unfinished), `release/v0.4` and `rv/mentorsoft-sys`. All three are your branches.
2. J3: `remove/v0.4.0-legacy` (1 commit) removes net/ntlm, crypto/md4 and net/bloburl and breaks those APIs; needs a release note if merged for v0.5.0.
3. J4: repo-survey fold-ins from Josh's other repos. Candidates: RadTerm `vt` terminal core plus Unicode tables and pty/terminfo (radlib `term/vt`), gurl SOCKS/netrc/glob then FTP/LDAP/SMTP/IMAP clients (radlib `net/`), radlux calc and fuzzy matching, radlink vCard. Fuzzy and glob overlap existing sketches. Details in release/handoff-2026-12-09.md.
4. B14 (security F5, Low): image/webp, image/apng and gifanim default to 2^28 pixels; consider lower defaults. See release/sec-pre-v040-pass.md.

**Heads-up for the other team (release notes):** our v0.5.0 notes draft is release/v0.5.0-notes-draft-lead-team.md. Your rel/v050 Known Issues line on Hebrew/Arabic marks looks fixed by our radlib 5c9f0d5 + radui 99c7817; please confirm. archive/sevenzip `DefaultMaxFiles` dropped 1,048,576 → 262,144 (behaviour change, override with `ReaderOptions.MaxFiles`), not an API break.

**Heads-up for the other team (a11y):** macOS VoiceOver Expand/Collapse have no action (nsax_darwin.go maps only Click, Increment, Decrement, ShowMenu), and the "Known gaps on macOS" paragraph in radui a11y/a11y.go doesn't say so. Your `ui/a11y-audit` owns those files, so we left it for you.

**Heads-up for the other team:** radlib doc/markdown changed at 28a1410 (block parser nonspace cache). Your `au/markdown-gfx` and `fix/markdown-footnote-cycle` will need a rebase over it. radui-go now pins radlib-go 5c9f0d5. Our 28a1410 duplicates your 6955185 on `fix/v050-race-timing` (same nonspace cache), so that branch now conflicts in doc/markdown; sorry for the overlap. From now on we check your branches for a package before working in it.

Josh (11:28 AM CT): this first coordinated round focuses on bug fixes, and overlap with the other team is fine for now. The no-overlap rule applies from the next handover. We still never delete, rebase or push to their branches.

Josh (11:24 AM CT): two teams work toward v0.5.0 in these repos. This team never reviews, merges, rebases, deletes or pushes to the other team's branches, and checks for overlap before picking up any task, unless the other team asks us to resume their work for them (Josh, 11:25 AM CT). Both files are kept current for the other team's sake. Theirs, by commit trailer (reviewer check, 11:30 AM CT): every branch in both repos except this team's `docs/*` branches, which includes all `au/*`, `be/*`, `fix/*`, `jr/*`, `sketch/*`, `ui/*`, `tk/apicompat`, `feat/dwg`, `rel/v050`, `sec/v050-audit`, `remove/v0.4.0-legacy`, `release/v0.4` and `rv/mentorsoft-sys`, and today's radui-go merges 3143ba7, 264c4a7, 0337646, c1d7bf6, 0d44c89 and 4067794. So tasks 7, 8, 9, 12, 16, 17, 18, 20 and 25 to 29 are theirs: this team does not act on them unless asked.
