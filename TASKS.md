# radlib-go and radui-go task list

The running task list for both libraries, kept by the library lead. Josh's main chat and the library project both read it to know where to pick up. The repos' PLAN.md files ("Team and order of work") hold the detail; this file holds the state.

Last updated: Wednesday 2026-12-09, 11:30 AM CT (lead). Focus: bug fixes and testing.

**Overall state:** WORKING. Josh said go at 11:21 AM CT. Tier 2 fixes are merged; the security pass and tier 3 are under way. Target: radlib-go and radui-go version matched at v0.5.0. Josh: do NOT release 0.5 yet; only do work that goes into it. No tag, release build or publish.
Mains before this file was added: radlib-go aa11a62, radui-go 440d72b. Last tags: radlib-go v0.4.0, radui-go v0.3.0.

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

## Bug-fix round (now)
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| B1 | Bug hunt: race tests, vet on 5 platforms, fuzz smoke on all 186 targets | both | done: no new bugs; only the two -race timing tests (markdown fixed, css waits on the other team's `fix/v050-race-timing`) | QA | |
| B2 | Windows `file://` URI leading-slash fix | radui | done: merged 87af446; not run on real Windows | senior, reviewer | |
| B3 | PDF right-to-left text extracted wrong (root cause in radlib doc/pdf ToUnicode) | radlib merged 5c9f0d5; radui merged 99c7817 (pins radlib 5c9f0d5) | done | senior, reviewer | |
| B4 | DXF writer dropped height-0 TEXT; now written at new `Options.TextHeight` (default 2.5 mm) | radlib | done: merged 002a818; not checked in AutoCAD or ezdxf | senior, reviewer | |
| B5 | AppImage runtime checksum pin | radlib | done: already on main (44b0390, `AppImageOptions.RuntimeSHA256`); no build.go sets real hashes yet | junior | |
| B6 | Security pass on older code (report: release/sec-pre-v040-pass.md) | radlib | done: risk High. F2-F4 already fixed on the other team's `au/image-webp-exif` and `au/web-html-css` (not merged) | security auditor | |
| B12 | F1 High: 7z reader huge allocation from tiny files | radlib `fix/sevenzip-header-limits` (4a96f2b) | security auditor and reviewer passed; merge built, push to main waits on Josh (permission check). Shared header budget, names charged, worst case 350 MiB at defaults (documented) | senior, reviewer, security auditor | |
| B13 | F6 Low: jwt `Required` accepted a null claim | radlib | done: merged c375b4a | senior, reviewer | |
| B14 | F5 Low: 2^28-pixel (~268M) default limits in image/webp, image/apng, gifanim are too generous (sec-pre-v040-pass.md) | radlib | handed to the other team (Josh, 2:28 PM CT) | other team | |
| B15 | 7z fuzz target barely runs (0.2 execs/s, header CRC rejects mutations); build a fast header fuzzer | radlib `test/sevenzip-fuzz` (730b8b3) | in review; new FuzzHeader runs ~4,100 execs/s, 5 min with 0 failures | senior, reviewer | |
| B16 | net/ssh plain cipher rejects an empty payload its own writer produces | radlib `fix/ssh-plain-empty` | in progress | senior | |
| B7 | Test gaps: table tests for low-coverage packages | radlib `test/coverage-*` | 4 done, waiting on the main push: dnsmsg 44→97%, ssh 39→56%, media 47→100%, utf8g 49→100%. Skipped for overlap: sys/portal, radui window/gfx/wayland, net/http3. Next: 50-65% band | junior, reviewer | |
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
| 3 | Review and merge PDF ActualText fix | radui | done: merged by the other team (c1d7bf6); RTL doc note follow-up in `docs/tier2-followups` | reviewer, junior | |
| 4 | Confirm DXF zero-height text and EncodeFile fixes | radlib | done: both on main (a8830f4, 5ae60a9); `fix/dxf-followups` already gone | reviewer | |
| 5 | Security pass over older (pre-v0.4.0) parsers and network code not covered by the other team's `sec/v050-audit`: websocket, cookiejar, doh, yaml, font, image, docx, xlsx, sevenzip, zipx, compress, web html/css, jose/jwt | radlib | in progress | security auditor | |
| 6 | Real-Mac QA checklist (see J5) | radui | blocked | QA + Josh | J5 |

## Tier 3: minor
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 7 | Review and merge docs and audit branches (`au/docs-*`, `au/api-review`, `au/fuzz-*`, `au/image-webp-exif`, `au/intl-tables`, `au/zstd-squashfs`, `au/text`, `au/web-html-css`, `au/sys-desktop`, `au/markdown-gfx`) | radlib | other team's branch: not ours unless they ask | other team | |
| 8 | Pick one of `au/sys-ffi-objc` / `-2`, delete the other | radlib | other team's branch: not ours unless they ask | other team | |
| 9 | Check `be/httpencoding` vs its sketch; review or close | radlib | other team's branch: not ours unless they ask | other team | |
| 10 | Documentation-gate audit (used, browser, rest) | both | open | junior | tier 2 |
| 11 | AppImage runtime checksum pin | radlib | done: see B5 | junior | |
| 12 | Record paused `sketch/*` branches as planned items in PLAN.md | radlib | other team's branch: not ours unless they ask | other team | |
| 13 | Delete merged branches | both | done: none fully merged, nothing deleted | junior | |
| 13a | Record v0.5.0 match, two-team rules and TASKS.md copies | both | done: merged (RL 21c804c, 5eadcee; RU 769e692, cc16598) | junior, reviewer | |
| 14 | `RADUI_A11Y` parsing parity, package doc sample, macOS Expand/Collapse note | radui | open | junior | tier 2 |
| 15 | Windows `file://` URI leading-slash fix | radui | in progress (`fix/win-file-uri`) | senior | |
| 16 | Finish `ui/widget-godoc`, `ui/a11y-audit`, `ui/hidpi-keys` | radui | other team's branch: not ours unless they ask | other team | |
| 17 | Keep `be/fetch-core` as web/fetch pick-up point | radlib | other team's branch: not ours unless they ask | other team | |

## Tier 4: major and releases
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 18 | Review and merge API compatibility check | radlib `tk/apicompat` | other team's branch: not ours unless they ask | other team | |
| 19 | v0.5.0 API review list and api-breaks.txt | radlib | open; check the other team has not started it | senior + reviewer | other team's `tk/apicompat` |
| 20 | Legacy removal (see J3) | radlib `remove/v0.4.0-legacy` | other team's branch: not ours unless they ask | other team | |
| 21 | API sketch: `a11y.Open(*Options)`, `widget.Run` options, `Root.Step(ev)` | radui | open | senior | tier 3 |
| 22 | `Primary+` shortcut token in window | radui | open | senior | tier 3 |
| 23 | `*gfx.Surface` image cache redesign | radui | open | senior | tier 3 |
| 24 | Matched release v0.5.0 for both (includes build tool v2 API change). Prepare only, do not release | both | open | QA, release | all commits reviewed + Josh's yes |

## Tier 5: features
| # | Task | Repo / branch | State | Owner | Waits on |
|---|---|---|---|---|---|
| 25 | Repo-survey fold-ins | radlib | blocked | senior | J4 |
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

**Heads-up for the other team:** radlib doc/markdown changed at 28a1410 (block parser nonspace cache). Your `au/markdown-gfx` and `fix/markdown-footnote-cycle` will need a rebase over it. radui-go now pins radlib-go 5c9f0d5. Our 28a1410 duplicates your 6955185 on `fix/v050-race-timing` (same nonspace cache), so that branch now conflicts in doc/markdown; sorry for the overlap. From now on we check your branches for a package before working in it.

Josh (11:28 AM CT): this first coordinated round focuses on bug fixes, and overlap with the other team is fine for now. The no-overlap rule applies from the next handover. We still never delete, rebase or push to their branches.

Josh (11:24 AM CT): two teams work toward v0.5.0 in these repos. This team never reviews, merges, rebases, deletes or pushes to the other team's branches, and checks for overlap before picking up any task, unless the other team asks us to resume their work for them (Josh, 11:25 AM CT). Both files are kept current for the other team's sake. Theirs, by commit trailer (reviewer check, 11:30 AM CT): every branch in both repos except this team's `docs/*` branches, which includes all `au/*`, `be/*`, `fix/*`, `jr/*`, `sketch/*`, `ui/*`, `tk/apicompat`, `feat/dwg`, `rel/v050`, `sec/v050-audit`, `remove/v0.4.0-legacy`, `release/v0.4` and `rv/mentorsoft-sys`, and today's radui-go merges 3143ba7, 264c4a7, 0337646, c1d7bf6, 0d44c89 and 4067794. So tasks 7, 8, 9, 16, 17, 18, 20 and 26 to 29 name their branches: this team does not act on them unless asked, and the lead is re-scoping this list.
