# radgo plan: live work

This file holds only work that is still open. The Forgejo milestones are the tracker and win when they disagree with this file. Decisions and Josh's standing rules are in [DECISIONS.md](DECISIONS.md); the current state is in [HANDOFF.md](HANDOFF.md).

Everything finished (the old 0.x and 1.x history of both libraries, 0.2.0 hardening, reviewer notes, design notes of built packages) is verbatim in [archive/PLAN-radlib-to-0.2.md](archive/PLAN-radlib-to-0.2.md) and [archive/PLAN-radui-to-0.2.md](archive/PLAN-radui-to-0.2.md). Sections named below as "archive, section X" are there.

**Version and milestone names.** radgo restarted in v0 on Dec 20, 2026 (Josh). Old milestones map like this:

| Old milestone (radlib-go, radui-go) | radgo milestone | Branch |
|---|---|---|
| v2.0.1 | v0.2.1 | `main` |
| v2.1.0 | v0.3.0 | `v0.3` |
| v2.2.0 | v0.4.0 | `v0.4` |

Issue numbers below are old-repo numbers ("radlib #570" is radlib-go issue 570). [docs/issue-map.md](docs/issue-map.md) gives the radgo number for each issue that was open at the cutover. Sizes: S under 1k lines, M 1-5k, L 5-20k.

## Documentation gate (merge gate, copied verbatim from the old radui-go PLAN.md)

> **Documentation gate (merge gate, both libraries; Josh via the lead PM, 2026-12-08 9:31 PM CST):** "Also, please make sure everything that's being done in the libraries are documented well. I don't want to end up with an API that can only be reasoned about by learning the whole library lol"
> 1. **Package doc.** Every package says what it is for, when to use it and when not to, and gives a short quick start a newcomer can follow without reading other packages.
> 2. **Godoc.** Every exported identifier has godoc covering behaviour, errors, concurrency safety, ownership and lifetime, zero values, and units.
> 3. **Examples.** Every package of real size has at least one runnable Example test (Example_xxx), so the docs are compile-checked.
> 4. **Self-contained.** A package is understandable on its own. Cross-package concepts (origin, display list, DOM node and the like) get one canonical doc page that the others link to.
> 5. **Sketches and reviews.** API sketches include the planned package doc. Reviewers reject any branch where a public API isn't documented, or where using it needs knowledge from outside its own docs.
> 6. **Backfill.** The audit worker runs a docs pass that lists the packages failing items 1-3 and fixes them in this order: used packages, then browser packages, then the rest.
> 7. **Top-level guide.** Each repo gets a guide (README or doc.go) with a map of the package areas and where to start.
>
> **Documentation gate, additions (Josh, 2026-12-08 10:50 PM CST, restated):** the gate above is a required merge gate and reviewers enforce it. Specifics:
> - Package docs give purpose, when to use it, and a standalone quick start. Every export documents errors, concurrency safety and units.
> - Runnable Examples for every package of real size. A concept shared by many packages gets one explanation page that the others link to.
> - Reviewers reject undocumented or context-dependent interfaces.
> - The doc audit goes: packages the apps use, then browser packages, then the rest. It checks that docs are accurate (match behaviour, units, errors), not only present.
> - Each library has a top-level guide (README or doc.go) with a map of the areas and where to start.

## 0.2.x (branch `main`, bug fixes only)

- **v0.2.1** (old v2.0.1) is the first radgo tag. It ships right after the cutover with no re-smoke (Josh, Dec 20). It contains the fixes on main since 0.2.0: radlib #538 #562 #563 #564; radui #288 #289 #320 #321 #322 #323 #324 #325 #326 #330 #334.
- Still open on the v0.2.1 milestone, marked untested on real machines in the release notes, and kept open after the tag: radlib #563 (fswatch on Windows, sharing violation during a rename), radlib #564 (fswatch kqueue on macOS, moved directory keeps its old path), radui #322 (no Windows fallback fonts for CJK), radui #324 (Windows 386 window test binary exits with failure), radui #326 (Notes on macOS keeps running after Quit from the menu-bar icon). When Josh runs his machines, check failures as test assumptions first.
- 0.2.0 smoke runs not done yet: Windows 11 arm64, Fedora KDE Plasma Wayland (with XWayland items FX1-FX4), Raspberry Pi 5. Josh runs them when he chooses; fixes go out as 0.2.x on his yes. The 0.2.0 kit and runners are history (in `testing/archive/`) and test the old repos. A future run uses a copy of `testing/v0.2.1-smoke-tests.md` and its runners (`run-smoke-0.2.1.*`) renamed for the version under test (see [testing/](testing/)).
- Later 0.2.x fixes: small `fix/...` branches off `main`, gates in [HANDOFF.md](HANDOFF.md) section 6, merged with `--no-ff`, then `main` merged forward into `v0.3`.

## 0.3 (branch `v0.3`, old 2.1.0)

**State (Dec 22, 2026):** all five phases are built and merged. Only fixes go in now. The feature list is in [CHANGELOG.md](CHANGELOG.md) under "Unreleased (0.3)".

**v0.3.0 gate:** every 0.3 issue is closed or moved, CI is green on Forgejo and GitHub, the smoke run ([testing/v0.3-smoke-tests.md](testing/v0.3-smoke-tests.md)) passes on Josh's Mac, Windows 11 arm64 and Fedora KDE machines, release notes are written, the one release review is done and its findings fixed, and Josh says yes to the tag and to the merge into `main`.

**Release-note items:** the Root.Layout second pass, the input-method change (old radui #50), the storage/kv NextSequence format, `MaxLength` cutting only between whole characters, sys/dbus cleaning invalid UTF-8, `RenderMarkdown` leaving out white space at line ends, the svg limits, and new API marked "Experimental: new in 0.3".

**Small items noted, not filed (Dec 19):** debouncer reports a temp-file save to a new path as Write (documented); #569 turns a swap via a temp name into two Creates; Unity backend: two Entries with one DesktopID; Windows launcher has no TaskbarButtonCreated re-send; Windows print: printer names of 32+ characters go into DEVMODE empty; media/tags: saio/iloc and Ogg Skeleton offsets are not updated when data moves, and the writer budget is separate from the read pass; sys/proc on Windows: CTRL_BREAK to a possibly reused head PID while cmd.Wait copies output (pre-existing).

**Before storage/lru leaves Experimental:** compare hit ratios with hashicorp/golang-lru's ARC and libCacheSim's S3-FIFO on recorded traces (REVIEW-1 nit, 2026-12-17; from the old radlib PLAN.md "Toolkit roadmap").

## 0.4 (branch `v0.4`, old 2.2.0)

Cut from `v0.3` on Dec 22, 2026. Fixes for 0.3 go on `v0.3` first, then `v0.3` is merged forward here. #101 (which 0.3 packages leave Experimental) comes after the 0.3 smoke run.

Written Dec 22, 2026 from the open issues; about 49k lines with tests. Rows in a phase touch different files and run at the same time.

**Phase 1, small and self-contained:** #85 mailmsg line length, #86 vertical mark offsets, #70 webdav credential scope (an option, off by default: limiting it always would break iCloud calendars), #62 text/columns, #69 service reload, #64 LSP semantic tokens, #66 RichEditor autoformat, spelling and paste, #93 FindBar for RichEditor, #63 terminal box drawing and dirty rows, #7 slice 1 (WAV and FLAC), #89 geometry triangulation, #91 CCITT in TIFF and images from PDF, #94 emoji category names.

**Phase 2, sound and the Windows desktop:** #7 slice 2 (playback; on Linux the PulseAudio protocol only, which PipeWire also serves), #20 resample, mix and tempo, MP3, #61 toast activation, #65 Windows drops and UIA patterns, #68 text attributes for screen readers, #75 Windows setup program (per user only).

**Phase 3, sync and macOS:** #24 folder sync (a design note is accepted before any code), #50 macOS printing, #88 elevate on macOS, #90 dictionary word boundaries for double-click, #92 colour glyphs in SVG. Vorbis fills gaps. First to cut: #88, colour glyphs, Vorbis, #75.

**Not in 0.4 (lead, Dec 22; Josh can overrule):** #37 GPU renderer, to be the main item of 0.5 (15k to 25k lines plus the driver loader, and nothing in 0.4 needs it); #87 cubic intersection; #76 and #77, because a setup program in Downloads breaks the rule that nothing in a user-writable folder may be run as administrator (#21); #11 AutoCAD 2004 and later, which waits for sample files from Josh.

**How each L feature runs (from the plan):** an Opus-high designer writes a short design note (API sketch, platforms, slices, risks) that the lead approves and posts on the issue; Opus-medium builders take one slice each, with Sonnet juniors for tests and docs; each slice gets an Opus-medium review and merges on its own; the whole feature then gets an Opus-high review (plus the security review where it applies). Anything that needs a real machine goes on the 0.3 smoke list. Each phase ends with a bug hunt by 4 Opus-medium hunters, and the next phase starts after its findings are triaged.

## Backlog (no milestone)

- **Ideas** (label `idea`): radlib #181 Option and Result types, radlib #297 crypto/ocsp Response.CheckFresh helper, radui #116 multiple cursors in CodeEditor.
- **Needs Josh:** radlib #15 and #51 (cad/dwg lineweight codes and calibration), radui #20 (HiDPI keys on real KDE at 125%/150%, Windows and macOS).
- **Coordination issues:** radlib #128 and radui #40 (RadTerm team PRs).
- **Browser readiness (niton).** Josh's direction of 2026-12-08: own JS engine, Stage 1 web engine (HTML, DOM, CSS, block and inline layout, forms, images), macOS and Linux first, GPU rendering. Huge browser features stay paused (Josh, 2026-12-09). Decisions, build order and gap tables: archive, radlib section "Browser readiness", and "JS engine performance goal".
- **Toolkit roadmap candidates** not built yet (net/imap, net/mqtt, net/ntp, math/spatial, math/decimal, math/stats, sys/sandbox, sys/usb and sys/hid, among others): archive, radlib section "Toolkit roadmap". Several have since become 0.3 issues (charts, terminal view, WebDAV, geometry).
- **app/build, not built on purpose or later if wanted:** watch mode, a CI workflow generator, zipping a .app for release upload: archive, radlib section "app/build".
- **radui later:** sign placement by locale for right-to-left layouts (the old plan says it is open on radui #27, which is closed now; refile if still wanted), other platforms if wanted: archive, radui section "Later".
