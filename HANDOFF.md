# Hand-off: radgo (RadLib and RadUI)

This is a self-contained handoff written for a separate team on **Dec 17, 2026, about 11 PM US Central**, last updated **Dec 19, 2026, ~6 PM US Central** (v2.0.0 released; v2.0.1 fixes are on main, untagged, waiting on Josh's re-smoke; 2.1 phases 1 and 2 done, paused before phase 3; branch model: `main` = 2.0.x and `v2.1` = 2.1.0). To start, you need only this file, the two repos and the Forgejo tracker. Nothing depends on an earlier chat, project folder or memory. Both repos carry the same file. Older handoff text is in `release/handoff/` and in git history.

Read in this order:
1. This file.
2. `DECISIONS.md`: Josh's standing rules and every past decision, dated.
3. `TEAM.md`: roles.
4. The Forgejo issues and milestones, which are the to-do tracker.
5. `reviews/`, when you need the detail behind a fix. The newest archives are `reviews/archive-2026-12-19/` (2.1 feature review, bug hunt, parked list; on `v2.1`) and `reviews/archive-2026-12-18/` in radlib-go (see section 8).

## 1. What radgo is

- One repo, `radon/radgo`, and one Go module, `git.radon.win/radon/radgo` (no `/vN` suffix, no `require` lines in go.mod).
- **RadLib** (`radlib/`, import `git.radon.win/radon/radgo/radlib/...`): a pure-Go general library: formats, compression, crypto, net, sys, fonts, text, FFI and more. No CGO.
- **RadUI** (`radui/`, import `git.radon.win/radon/radgo/radui/...`): a pure-Go desktop GUI toolkit built on RadLib: Wayland, X11, macOS Cocoa and Win32, plus widgets and accessibility.
- Until Dec 20, 2026 these were two repos, radlib-go and radui-go (modules `.../radlib-go/v2` and `.../radui-go/v2`). Both histories are merged into radgo, so old commit hashes resolve here.
- The owner is Josh (Forgejo user `radon`). Desktop only. 32-bit builds must pass, because FFI needs them.

## 2. Access

- Forgejo is at https://git.radon.win. The token is in env var `RADON_GIT_TOKEN`. If it is missing, or the sandbox blocks `git.radon.win`, tell Josh at once.
- Use the token only through a credential helper. Never put it in a URL, file, commit, log or message, and never print a remote URL.
  ```
  git config --global credential.https://git.radon.win.helper '!f() { test "$1" = get && echo username=token && echo "password=$RADON_GIT_TOKEN"; }; f'
  git clone --filter=blob:none https://git.radon.win/radon/radgo.git
  ```
  Use `--filter=blob:none`; a full clone is very slow. Fetches can reset when 5 or more workers fetch at once; a retry works.
- **API:** `https://git.radon.win/api/v1/repos/radon/radgo/...`, with header `Authorization: token $RADON_GIT_TOKEN`.
- **CI logs:** `GET .../actions/runs?limit=3` gives the run id; `.../actions/runs/<id>/jobs` gives the job id; `.../actions/jobs/<jobid>/logs` gives the log.
- **Go setup:** go1.26.12, with `GOTOOLCHAIN=go1.26.12 GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct`. Use a fresh `GOTMPDIR` per worker. `pwsh` (to check the Windows runner) installs from packages.microsoft.com.
- **Old repos:** radlib-go and radui-go stay on the server, untouched and readable. Never push, tag or write to them in any way (Josh). They get no archive flag or pointer commit until Josh says so. Their push mirrors to GitHub are still configured.

## 3. Branches and versions

**Branch model (Josh, Dec 18 12:50 PM CT):** only two long-lived branches exist in each repo.
- **`main` = the 2.0.x line.** **v2.0.0 was released Dec 18** in both repos (radlib tag v2.0.0 at ccc3fda3, radui tag v2.0.0 at f32b1da, which pins radlib v2.0.0; Forgejo releases made; notes `release/v2.0.0-notes.md`). main takes **bug fixes only**, released as v2.0.x tags after Josh's Linux smoke runs, and only on his yes. Module paths are `.../radlib-go/v2` and `.../radui-go/v2`.
- **`v2.1` = the 2.1.0 integration line.** All 2.1 work branches off `v2.1` as `v2.1-<issue>-<slug>` and merges back with `git merge --no-ff`. Section 5 has the 2.1 status.
- **Fixes land on main first** (small `fix/...` branches off main, merged with `--no-ff`), then main is merged forward into v2.1 (`git merge --no-ff origin/main`).
- No other long-lived branches. The old `v2` branch, the merged 2.1 work branches and radui's old `desk/*` branches are deleted (Dec 18). The bench job's `bench-data` branch holds only results, not code; if it is gone, the next weekly bench run starts a new baseline (see `.forgejo/workflows/bench.yml`). Delete every short-lived branch on the server as soon as it is merged, because server storage is low.
- **1.x is over:** v1.3.0 (Dec 16) was the last 1.x release, and there is **no 1.x support after 2.0.0** (Josh, Dec 17: everything that uses these libraries migrates to v2).
- radui pins radlib by version or pseudo-version: main pins a radlib v2.0.x tag, v2.1 pins a radlib v2.1 commit. After a radlib change, re-pin radui with `GOFLAGS=-mod=mod go get git.radon.win/radon/radlib-go/v2@<sha or tag> && go mod tidy`, then run `go generate ./...` in radui `gfx/`, because a stale `gfx/alias.go` fails CI.

| Old (radlib-go, radui-go) | radgo | Tag | Branch |
|---|---|---|---|
| 2.0.0 | 0.2.0 | none (old tags `legacy/radlib-go/v2.0.0`, `legacy/radui-go/v2.0.0`) | `main` |
| 2.0.1 | 0.2.1 | `v0.2.1`, the first radgo tag | `main` |
| 2.1.x | 0.3.x | `v0.3.0` on Josh's yes | `v0.3` |
| 2.2.x | 0.4.x | later | not cut |

- **`main` = the 0.2.x line: bug fixes only.** Fixes go on small `fix/...` branches off `main`, merged with `git merge --no-ff`, then `main` is merged forward into `v0.3` (`git merge --no-ff origin/main`).
- **`v0.3` = the 0.3.0 integration line** (the old `v2.1`). Work branches are `v0.3-<issue>-<slug>`, merged back with `--no-ff`.
- No other long-lived branches. Delete every short-lived branch on the server as soon as it is merged; storage is low.
- Old tags are kept as `legacy/radlib-go/vX` and `legacy/radui-go/vX`.
- `legacy/radlib/v2.0.1-ci-tools` and `legacy/radui/v2.0.1-ci-all-branches` hold the paused GitHub mirror CI work. Leave them until Josh decides.
- Tags and releases only on Josh's explicit yes. 1.x is over, with no support.
- Milestones map the same way: v2.0.1 = v0.2.1, v2.1.0 = v0.3.0, v2.2.0 = v0.4.0. radgo issue numbers are new; old references such as "radlib #570" or "radui #334" mean the old repos.
- The README promise text stays as written (Josh, Dec 20); radgo 1.0 will carry the same promise.

## 4. Where things stand

### 0.2.x (`main`)

- **v0.2.1 is about to ship**, right after the cutover, with no re-smoke (Josh, Dec 20: "we can do away with the resmokes. and release 0.2.1 right away"). Notes go in `release/`.
- Fixes since v2.0.0 that are in it: radlib #538 #562 #563 #564; radui #288 #289 #320 #321 #322 #323 #324 (diagnostics) #325 #326 (containment) #334 (a program Replace flipped ReadOnly while OnChange ran; unit tests only).
- **Untested on real machines, marked so in the notes, issues stay open:** radlib #563 #564, radui #322 #324 #326. The issue comments hold Josh's steps. When he runs them, help him and treat failures as test assumptions first.
- 2.0 smoke status: Windows 11 x86_64 and macOS arm64 passed (Dec 17). Not run: Windows 11 arm64, Fedora KDE Plasma Wayland (with XWayland items FX1-FX4), Raspberry Pi 5. The kit is `testing/v2.0.0-smoke-tests.md` with runners in `testing/runners/` (see `testing/runners/README.md` for flags); work folder `~/Downloads/radtest-2.0`.
- Next for 0.2.x: fix what Josh finds on `fix/...` branches, gates in section 6, merge forward into `v0.3`, release as 0.2.x on his yes.

### 0.3 (`v0.3`, old 2.1)

- **Phases 1 and 2 are merged; work is paused before phase 3** (Josh, Dec 19 2:02 PM CT: "Let's work on phases 1 & 2 for 2.1 in the meantime. Pause at phase 3."). No phase 3 work without Josh's go.
- The plan is Josh's Claude Doc "RadLib and RadUI 2.1: plan for the rest of the release" (https://claude.ai/artifact/WuHusPQCnhoFw2ErKFWG9f). Phases 3-5, the open issues, the smoke list and the tag gate are in [PLAN.md](PLAN.md).
- Done Dec 19: phase 1 (every parked branch reviewed and merged: radlib #546 #547 #550-#556 #346-docs #509-docs #557-#560 #565-#569 #548 #549; radui #294-#305 #307-#319 #327-#331); phase 2 (radui #243 badges, progress and attention with the new radlib `sys/launcher`; radui #248 Windows printing; radlib #561 Ogg and MP4 tag writing), each with an Opus-high review; bug hunt 3 (4x Opus medium) found 8 bugs (radlib #571-#575, radui #334-#336), all fixed and merged.
- Josh moved radlib #345 #351 #506 #520 and radui #190 to 0.4 (old v2.2.0). Josh chose for radui #327: MaxLength refuses the whole Replace.
- The lead decisions of Dec 19 (#298, #311, #294, #559, #554, #555, #553, #540, #573, #574, #575, #248) are in the archived v2.1 hand-offs, section 5, and in the dated log of DECISIONS.md.

### Other open items

- The bench job (`.forgejo/workflows/bench.yml`) keeps its baseline on a `bench-data` branch and needs the workflow token to have write access to push it. On the old repos Josh had not granted that yet; check it on radgo. If `bench-data` is gone, the next weekly run starts a new baseline.
- Known gaps noted on the 0.3 issues: WinRT toasts, DocView pinch, X11 touch.
- Reports still only in the project folder `/mnt/project-files/reviews/` and not in the repo: `deep-hunt-2026-12-18/`, `bug-dive-2026-12-18/`, `bughunt2-2.1-2026-12-19/`, `bughunt3-2.1-2026-12-19/`, `feature-dive-2026-12-18/`, `feature-runthrough-2026-12-18/`, `triage-2.1-2026-12-18/`, `secret-scan-2026-12-20/`. Archive them into `archive/reviews/` at the next handoff.

- **v2.0.1 is NOT tagged.** Tag only on Josh's explicit yes (tag radlib first, re-pin radui main to the radlib tag, then tag radui; notes in `release/`).
- **main heads** (Dec 19): radlib `cec83ef5` (plus any later `testing/` commits, which another thread pushes to radlib main; fetch before every push), radui `9862563`.
- **Fixes on main since v2.0.0:** radlib #538 #562 #563 #564; radui #288 #289 #320 #321 #322 #323 #324 (diagnostics) #325 #326 (containment).
- **Waiting on Josh's re-smoke** on his machines. Still open pending those machines: radlib #563 #564, radui #322 #324 #326. The issue comments hold his exact steps; read them, help him, and treat failures as test assumptions first.
- **Keep fixing 2.0.x only:** resmoke findings and bugs, on small `fix/...` branches off main (gates in section 7), merged with `--no-ff`, then merge main forward into v2.1.
- **2.1 is paused before phase 3** (section 5 on `v2.1`; phases 1 and 2 done Dec 19). Do not start phase 3 work without Josh's go.
- Josh plans smoke testing and a look at the bug fixes next (Dec 20).

**Other open items:**
- The bench job needs token write access to push to `bench-data`. Josh has to grant it.
- WinRT toasts, DocView pinch and X11 touch are known gaps, noted on the 2.1 issues.

**Next steps for 2.0.x (on main; written Dec 18, see "Start here (Dec 19)" above for the current state):**
1. Josh runs the kit on the Linux machines: Fedora KDE Plasma Wayland (with FX1-FX4) and the Raspberry Pi 5. Windows 11 arm64 has not been run either. Help him and read his reports. Earlier failures were almost all test assumptions, not library bugs. Check that first.
2. Fix what he finds on small `fix/...` branches off main. Review, run the gates, merge to main with `--no-ff`, delete the branch, merge main forward into v2.1, and push HANDOFF.
3. Release the fixes as v2.0.x (next unused patch number) **only on Josh's yes**: tag radlib first, re-pin radui main to the radlib tag, then tag radui. Release notes go in `release/`.

## 5. 2.1.0 (this branch, `v2.1`)

**State Dec 19, 2026, ~6 PM CT: phases 1 and 2 of the 2.1 plan are done; work is PAUSED before phase 3 (Josh, Dec 19 2:02 PM CT: "Let's work on phases 1 & 2 for 2.1 in the meantime. Pause at phase 3.").** Heads: radlib v2.1 `33cf7d3b`, radui v2.1 `70c641d` (pins radlib `33cf7d3b`). No 2.1 work branches are left open on the server. The plan (phases, roster, triage, gates) is the Claude Doc "v2.1 plan" Josh has (https://claude.ai/artifact/WuHusPQCnhoFw2ErKFWG9f); in short: phase 3 = tier 1 L items, then the rest, then the v2.1.0 release review (Fable), smoke kit, tag on Josh's yes.

**Review rule (Josh, Dec 19 1:58 PM CT, replaces older rules):** S changes Opus medium review; M and L features Opus high; Fable only for the v2.1.0 release review and one optional deep hunt. Josh: "slow your roll on fable usage."

**Done Dec 19 (all reviewed, gate-passing, merged with `--no-ff`, issues closed with merge shas, branches deleted):**
- Phase 1, bug backlog: every parked branch from the Dec 18 pause reviewed and merged (radlib #546 #547 #550-#556 #346-docs #509-docs #557-#560 #565-#569 #548 #549; radui #294-#305 #307-#319 #327-#331). #548 needed two reworks: sys/proc Group now snapshots members while the exited head is an unreaped zombie (waitid WNOWAIT on Linux, kqueue NOTE_EXIT on macOS), so Stop can't reach a reused group ID.
- Phase 2, M items: radui #243 rest (new radlib `sys/launcher`: badge count, progress, urgent; radui `Window.RequestAttention`, `widget/tray.Badge`), radui #248 Windows slice (PrintDlgEx + GDI raster printing, `Window.PortalHandle`, `print.ParentOf`), radlib #561 (Ogg Vorbis/Opus/FLAC and MP4 tag writing, no new API). Each had an Opus high review plus fix rounds.
- Bug hunt 3 (4x Opus medium) on everything merged Dec 19: 8 bugs (radlib #571-#575, radui #334-#336), all fixed and merged. #334's ReadOnly part was also on 2.0.x: fixed on main (radui main `6ef82e0`) and merged forward. Reports: `/mnt/project-files/reviews/bughunt3-2.1-2026-12-19/` (project folder; archive into `reviews/` at the next handoff).
- Josh moved radlib #351 #520 #345 #506 and radui #190 to the new v2.2.0 milestone (radlib 57, radui 59). Josh chose: radui #327 MaxLength refuses the whole Replace.

**Open follow-ups filed Dec 19 (v2.1.0):** radlib #570 (TIFF per-chunk cost), radui #332 (CodeEditor completion after a delete), radui #333 (macOS printing + window main-thread hop).

**Not run on a real machine yet (goes in the 2.1 smoke list):** everything Windows/macOS in sys/launcher, RequestAttention, widget/print Windows, sys/proc macOS kqueue path; #571 flash from the UI thread on Windows; tag writing in players other than FFmpeg; UIA Busy (#335) with Narrator/NVDA.

**Small items noted, not filed:** debouncer reports a temp-file save to a new path as Write (documented); #569 turns a swap via temp name into two Creates; Unity backend: two Entries with one DesktopID; Windows launcher has no TaskbarButtonCreated re-send; Windows print: printer names of 32+ chars go into DEVMODE empty; media/tags: saio/iloc and Ogg Skeleton offsets not updated when data moves, writer budget is separate from the read pass; sys/proc Windows CTRL_BREAK to a possibly reused head PID while cmd.Wait copies output (pre-existing).

**Owed before the v2.1.0 tag (unchanged):** `TestLiveCallback*` (sys/ffi, #346) on a real Mac; the real-machine checks on each issue; kept-open partials radlib #496, #340, radui #268, #270; Josh-only bugs radlib #15 #51, radui #214; release-note items (Root.Layout second pass, #50 IME change, storage/kv NextSequence format, new widget API under the v2 promise); regenerate READMEs.

### Lead decisions recorded Dec 19

#298 Tree Drag.Items = nodes; #311 On... once after subscribers, skipped when refused; #294 report from inside On... during apply is an edit, display sanitization is not; #559 MaxPixels int, negative = no limit; #554 https PAC URL stripped to scheme://host:port/; #555 unicast only on-link else multicast; #553 never fail a build over version info; #540 empty Date + Year means that year, partly parsed tags -> ErrFormat, SkipPictures keeps pictures; #573 Opus gains written as R128 (converted, not refused), peaks not written to Opus; #574 free box after a shrinking moov capped at max(1 MiB, Padding) unless it was already larger, stale bytes zeroed; #575 empty Vorbis comments kept and counted against MaxFields; #248 Windows copies/collation left to the driver; no per-symbol status markers except Josh's binding ones.

## 6. Josh's standing rules (full, dated list in DECISIONS.md)

**Process**
- Tags and releases only on Josh's explicit yes.
- Reviewed, gate-passing merges to `main` (fixes) and `v0.3` (0.3 work) are the lead's call.
- DECISIONS.md changes that set policy need Josh's yes.
- Forgejo issues and milestones are THE tracker; keep them current. Feature ideas go under the `idea` label. Other app teams file issues there too.
- Keep HANDOFF.md pushed as you go, so work can stop at any time.
- **Halt.** "Halt and prepare for handoff" means: stop as soon as a stopping point is reached, push everything, update this file, DECISIONS.md and the tracker, and archive outside-repo notes into `archive/reviews/`.

**Models and tokens**
- Opus at medium effort is the default. Sonnet for clear tasks, Haiku for simple docs, Opus high for new features when needed.
- **Fable sparingly** (Josh, Dec 17): only for release reviews and deep bug hunts, and Josh says when he wants a deep hunt.
- **0.3 reviews** (Josh, Dec 19): S changes Opus medium; M and L features Opus high; Fable only for the v0.3.0 release review and one optional deep hunt.
- Bug hunts: one Fable-medium and one Opus-medium reviewer per library (the old rule said per repo), never 4 Fable. The 0.3 plan uses 4 Opus-medium hunters after each phase.
- **Work in parallel wherever possible, always** (Josh, Dec 17).
- Be efficient with tokens: small outputs, no polling loops, independent work in parallel.

**Scope.** Prefer depth over breadth. Never duplicate the Go standard library. App projects (RadTerm, gurl, radlux, radlink) contribute only through PRs, which we rework on side branches.

**Platforms**
- Josh's machines: a MacBook (Apple silicon, zsh), a Windows 11 x86_64 laptop, a Windows 11 arm64 Snapdragon, a Fedora KDE Plasma Wayland x86_64 PC and a Raspberry Pi 5. No VMs. Never Intel Macs.
- X11 is best effort, with no X11-only features. It is checked hands-on under XWayland (`RADUI_BACKEND=x11`) and in CI on Xvfb. The docs say it is not tested on a native X11 desktop.

**Smoke kits**
- Kits, files and reports go only in `~/Downloads/radtest-<version>/`, never in the home folder. Tests leave nothing behind.
- Hands-on visual checks cover only what changed in that release.
- Each step pairs its instruction with its expected result inline ("Do X. You should see Y."). Never separate lists.
- Runners have a skip-auto flag and a start-at flag. Every failure line prints whole in red; instructions print in cyan. Steps are plain and concrete.

**Communication.** All times in US Central. Lead with what needs Josh, keep it short, skip the praise.

## 6. Gates (before any push to `main` or `v0.3`)

Run from the repo root; everything is one module.
- `gofmt -l .` prints nothing. `CGO_ENABLED=0 go build ./...` and `go vet ./...` pass.
- `go test -short ./...` passes. `CGO_ENABLED=1 go test -race` passes on touched packages. `GOARCH=386 go test -short` passes on touched packages. The RadUI widget race run takes about 7 minutes, so use `-timeout 30m`.
- **apicompat:** `go run ./radlib/internal/apicompat -only-breaks` from the root covers RadLib and RadUI together. The allowlist is the root `api-breaks.txt`.
- After a change to `radlib/image/gfx`, run `go generate ./radui/gfx/`: a stale `radui/gfx/alias.go` fails CI. There is no re-pin step any more: RadUI always builds against the RadLib in the same tree.
- Test the combined merge before pushing. CI is in `.forgejo/workflows/` and runs as root without CAP_SYS_ADMIN.
- **Worker hygiene:** each worker gets its own `git worktree` and its own GOTMPDIR. **Never `git stash`** (a shared stash once broke a branch). Never force-push or rewrite history; push a new branch name instead. Never use a broad `pkill`. Watch disk space.

## 7. Where things live

- **`reviews/` (radlib):** the 1.x hunts, release reviews and the archives.
  - `archive-2026-12-14/`: earlier hunts and the 2.0 break list.
  - **`archive-2026-12-19/`** (on `v2.1`): the 2.1 feature review (`feature-review-2.1-2026-12-19/`, frev-A..L), the Opus bug hunt (`bughunt-2.1-2026-12-19/`, hunt-lib.md and hunt-ui.md) and `parked-2.1-2026-12-19.md` (parked branches and lead decisions).
  - **`archive-2026-12-18/`**: everything that lived outside the repos at this handoff. Its README.md lists the contents: the 2.0 Fable/Opus hunt reports (`project-files-reviews/fable-2.0/`), the 2.1 reviews, the bug hunt 3 and 4 folders, every worker's notes, Josh's 1.3 and 2.0 smoke reports and logs, the 2.0 fuzz crasher, helper scripts, and three untracked fable-3 radui test files. Go files there are renamed `*.go.txt`.
  - radui-go has its own `reviews/`.
- **`testing/` (radlib only):** the smoke kits, runners (`testing/runners/README.md`), helpers and `reports/`.
- **`release/`:** release notes per version. CHANGELOG.md is at the root, and old handoffs are in `release/handoff/`.
