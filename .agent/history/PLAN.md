> Historical copy of the root `PLAN.md`, removed from main on 2026-12-30. Kept for
> background; the current records are one folder up. Links were repointed.

# radgo plan: live work

This file holds only work that is still open. The Forgejo milestones are the tracker and win when they disagree with this file. Decisions and Josh's standing rules are in [DECISIONS.md](DECISIONS.md); the current state is in [HANDOFF.md](HANDOFF.md).

Everything finished (the old 0.x and 1.x history of both libraries, 0.2.0 hardening, reviewer notes, design notes of built packages) is verbatim in [archive/PLAN-radlib-to-0.2.md](../../archive/PLAN-radlib-to-0.2.md) and [archive/PLAN-radui-to-0.2.md](../../archive/PLAN-radui-to-0.2.md). Sections named below as "archive, section X" are there.

**Version and milestone names.** radgo restarted in v0 on Dec 20, 2026 (Josh). Old milestones map like this:

| Old milestone (radlib-go, radui-go) | radgo milestone | Branch |
|---|---|---|
| v2.0.1 | v0.2.1 | `main` |
| v2.1.0 | v0.3.0 | `main` |
| v2.2.0 | v0.4.0 | none any more |
| none | v0.5.3 | none any more |
| none | v0.6.3 | none any more |
| none | v0.7.3 | none any more |
| none | v1.0.0 | none any more |
| none | v1.1.1 | none any more |
| none | v1.2.0 | `main` |

Issue numbers below are old-repo numbers ("radlib #570" is radlib-go issue 570). [docs/issue-map.md](../../docs/issue-map.md) gives the radgo number for each issue that was open at the cutover. Sizes: S under 1k lines, M 1-5k, L 5-20k.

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

## Open from earlier versions

- Not run on real machines: Fedora KDE Plasma Wayland and Windows 11 arm64, Raspberry Pi 5.
- Still unconfirmed from 0.2.x, open in the old trackers: radlib #563, #564, radui #322, #324, #326. If they fail on Josh's machines, check the test's assumptions first.

**Small items noted, not filed (Dec 19):** debouncer reports a temp-file save to a new path as Write (documented); #569 turns a swap via a temp name into two Creates; Unity backend: two Entries with one DesktopID; Windows launcher has no TaskbarButtonCreated re-send; Windows print: printer names of 32+ characters go into DEVMODE empty; media/tags: saio/iloc and Ogg Skeleton offsets are not updated when data moves, and the writer budget is separate from the read pass; sys/proc on Windows: CTRL_BREAK to a possibly reused head PID while cmd.Wait copies output (pre-existing).

## 0.5.x

- **v0.5.1** has fixes only: [release/v0.5.1-notes.md](../../release/v0.5.1-notes.md).
- **v0.5.2** has fixes only: [release/v0.5.2-notes.md](../../release/v0.5.2-notes.md).
- **v0.5.3** has fixes only: [release/v0.5.3-notes.md](../../release/v0.5.3-notes.md).
- **v0.5.0** has the GPU renderer for Linux and all of milestone v0.5.0. Features: [CHANGELOG.md](../../CHANGELOG.md). Bug fixes only from here, on `fix/...` branches off `main`; 0.4.x ended with it.
- Not tried on real machines: see the end of the [release notes](../../release/v0.5.0-notes.md).

## 0.6.x

- **v0.6.0** has the graphics card on Windows and macOS, the window features RadTerm needed, the language server features of the code editor, Vorbis and Opus, newer DWG files, cad/render, and app/build as a Stable package: [release/v0.6.0-notes.md](../../release/v0.6.0-notes.md). Bug fixes only from here, on `fix/...` branches off `main`.
- **v0.6.1** has fixes only: [release/v0.6.1-notes.md](../../release/v0.6.1-notes.md).
- **v0.6.2** has fixes only: [release/v0.6.2-notes.md](../../release/v0.6.2-notes.md).
- **v0.6.3** has the security audit's fixes and others: [release/v0.6.3-notes.md](../../release/v0.6.3-notes.md).
- **v0.7.0** settles the API for 1.0: the last breaking changes, about 560 names Stable: [release/v0.7.0-notes.md](../../release/v0.7.0-notes.md).
- **v0.7.1** has fixes only: [release/v0.7.1-notes.md](../../release/v0.7.1-notes.md).
- **v0.7.2** has fixes only: [release/v0.7.2-notes.md](../../release/v0.7.2-notes.md).
- **v0.7.3** has fixes only: [release/v0.7.3-notes.md](../../release/v0.7.3-notes.md).

## 1.0

- **v1.0.0** is the compatibility promise: what is Stable changes only in compatible ways until 2.0. [release/v1.0.0-notes.md](../../release/v1.0.0-notes.md), and [what is Stable](../../docs/stable-in-1.0.md). Fixes go into 1.0.x on `fix/...` branches off `main` (milestone v1.0.1); new API goes into 1.1 (milestone v1.1.0). 0.7.x ended with it.
- **v1.1.0** has the fixes that were meant for 1.0.1 and 1.0.2, and layer-shell windows on Wayland (Experimental): [release/v1.1.0-notes.md](../../release/v1.1.0-notes.md).
- **v1.1.1** has fixes only: [release/v1.1.1-notes.md](../../release/v1.1.1-notes.md).
- **v1.2.0** has fixes and smaller features, AirPlay and HomeKit pairing among them: [release/v1.2.0-notes.md](../../release/v1.2.0-notes.md). Fixes after it go into 1.2.x. The big ones are for 1.3 (milestone v1.3.0): Direct3D 12, installs and updates for all users, the graphics helper in Apple's App Sandbox, JPEG 2000.

## 0.7 (released as v0.7.0)

- What goes in is the milestone's list. In the backlog: #47 (needs Windows on arm64), #160 (safe to retry only if the shell is proved idle), #344; #76 and #77, because a setup program in Downloads breaks the rule that nothing in a user-writable folder may be run as administrator (#21).

**How each L feature runs (from the plan):** an Opus-high designer writes a short design note (API sketch, platforms, slices, risks) that the lead approves and posts on the issue; Opus-medium builders take one slice each, with Sonnet juniors for tests and docs; each slice gets an Opus-medium review and merges on its own; the whole feature then gets an Opus-high review (plus the security review where it applies). Anything that needs a real machine goes on the release's smoke list. Each phase ends with a bug hunt by 4 Opus-medium hunters, and the next phase starts after its findings are triaged.

## Backlog (no milestone)

- **Ideas** (label `idea`): radlib #181 Option and Result types, radlib #297 crypto/ocsp Response.CheckFresh helper, radui #116 multiple cursors in CodeEditor.
- **Coordination issues:** radlib #128 and radui #40 (RadTerm team PRs).
- **Browser readiness (niton).** Josh's direction of 2026-12-08: own JS engine, Stage 1 web engine (HTML, DOM, CSS, block and inline layout, forms, images), macOS and Linux first, GPU rendering. Huge browser features stay paused (Josh, 2026-12-09). Decisions, build order and gap tables: archive, radlib section "Browser readiness", and "JS engine performance goal".
- **Toolkit roadmap candidates** not built yet (net/imap, net/mqtt, net/ntp, math/spatial, math/decimal, math/stats, sys/usb and sys/hid, among others): archive, radlib section "Toolkit roadmap". Several have since become 0.3 issues (charts, terminal view, WebDAV, geometry).
- **app/build, not built on purpose or later if wanted:** watch mode, a CI workflow generator, zipping a .app for release upload: archive, radlib section "app/build".
- **radui later:** sign placement by locale for right-to-left layouts (the old plan says it is open on radui #27, which is closed now; refile if still wanted), other platforms if wanted: archive, radui section "Later".
