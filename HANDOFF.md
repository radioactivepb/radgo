# Hand-off: radlib-go and radui-go

This is a self-contained handoff written for a separate team on **Dec 17, 2026, about 11 PM US Central**, last updated **Dec 19, 2026, ~6 PM US Central** (v2.0.0 released; v2.0.1 fixes are on main, untagged, waiting on Josh's re-smoke; 2.1 phases 1 and 2 done, paused before phase 3; branch model: `main` = 2.0.x and `v2.1` = 2.1.0). To start, you need only this file, the two repos and the Forgejo tracker. Nothing depends on an earlier chat, project folder or memory. Both repos carry the same file. Older handoff text is in `release/handoff/` and in git history.

Read in this order:
1. This file.
2. `DECISIONS.md`: Josh's standing rules and every past decision, dated.
3. `TEAM.md`: roles.
4. The Forgejo issues and milestones, which are the to-do tracker.
5. `reviews/`, when you need the detail behind a fix. The newest archives are `reviews/archive-2026-12-19/` (2.1 feature review, bug hunt, parked list; on `v2.1`) and `reviews/archive-2026-12-18/` in radlib-go (see section 8).

## 1. What these are

- **radlib-go** (`git.radon.win/radon/radlib-go`) is a pure-Go general library: formats, compression, crypto, net, sys, fonts, text, FFI and more. It uses no CGO.
- **radui-go** (`git.radon.win/radon/radui-go`) is a pure-Go desktop GUI library built on radlib. It covers Wayland, X11, macOS Cocoa and Win32, plus widgets and accessibility.
- The owner is Josh (Forgejo user `radon`). Desktop only. 32-bit builds must pass, because FFI needs them.

## 2. Access

- Forgejo is at https://git.radon.win. The token is in env var `RADON_GIT_TOKEN`. If the variable is missing, or the sandbox blocks host `git.radon.win`, tell Josh at once.
- Use the token only through a credential helper. Never put it in a URL, file, commit, log or message.
  ```
  git config --global credential.https://git.radon.win.helper '!f() { test "$1" = get && echo username=token && echo "password=$RADON_GIT_TOKEN"; }; f'
  git clone --filter=blob:none https://git.radon.win/radon/radlib-go.git
  git clone --filter=blob:none https://git.radon.win/radon/radui-go.git
  ```
  Clone with `--filter=blob:none`, which takes about a minute per repo. A full clone is very slow. Fetches can reset when 5 or more workers fetch at once; a retry works.
- **API:** `https://git.radon.win/api/v1/repos/radon/<repo>/...`, with header `Authorization: token $RADON_GIT_TOKEN`.
- **CI logs:** use these three steps.
  1. `GET .../actions/runs?limit=3` gives the run id.
  2. `.../actions/runs/<id>/jobs` gives the job id.
  3. `.../actions/jobs/<jobid>/logs` gives the log.
- **Go setup:** go1.26.12, with `GOTOOLCHAIN=go1.26.12 GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct`. Use a fresh `GOTMPDIR=$(mktemp -d)` per worker. `pwsh` (needed to check the Windows runner) installs from packages.microsoft.com.

## 3. Branches and versions

**Branch model (Josh, Dec 18 12:50 PM CT):** only two long-lived branches exist in each repo.
- **`main` = the 2.0.x line.** **v2.0.0 was released Dec 18** in both repos (radlib tag v2.0.0 at ccc3fda3, radui tag v2.0.0 at f32b1da, which pins radlib v2.0.0; Forgejo releases made; notes `release/v2.0.0-notes.md`). main takes **bug fixes only**, released as v2.0.x tags after Josh's Linux smoke runs, and only on his yes. Module paths are `.../radlib-go/v2` and `.../radui-go/v2`.
- **`v2.1` = the 2.1.0 integration line.** All 2.1 work branches off `v2.1` as `v2.1-<issue>-<slug>` and merges back with `git merge --no-ff`. Section 5 has the 2.1 status.
- **Fixes land on main first** (small `fix/...` branches off main, merged with `--no-ff`), then main is merged forward into v2.1 (`git merge --no-ff origin/main`).
- No other long-lived branches. The old `v2` branch, the merged 2.1 work branches and radui's old `desk/*` branches are deleted (Dec 18). The bench job's `bench-data` branch holds only results, not code; if it is gone, the next weekly bench run starts a new baseline (see `.forgejo/workflows/bench.yml`). Delete every short-lived branch on the server as soon as it is merged, because server storage is low.
- **1.x is over:** v1.3.0 (Dec 16) was the last 1.x release, and there is **no 1.x support after 2.0.0** (Josh, Dec 17: everything that uses these libraries migrates to v2).
- radui pins radlib by version or pseudo-version: main pins a radlib v2.0.x tag, v2.1 pins a radlib v2.1 commit. After a radlib change, re-pin radui with `GOFLAGS=-mod=mod go get git.radon.win/radon/radlib-go/v2@<sha or tag> && go mod tidy`, then run `go generate ./...` in radui `gfx/`, because a stale `gfx/alias.go` fails CI.

## 4. Where things stand: 2.0.0

**2.0 hardening is done.**
- The Fable and Opus bug-hunt passes 3-8 fixed radlib #329-#453 and radui #179-#213. Pass 8 found no high or medium issues, which is the agreed bar.
- A final fuzz sweep of 109 parser targets was clean.
- #375 was decided by Josh: the Hunspell and libhyphen ports stay, licensed MPL-2.0 per file (NOTICE and LICENSES/MPL-2.0.txt).
- #403 is kept by decision.
- The reports are in `reviews/archive-2026-12-18/project-files-reviews/fable-2.0/`.
- **Deep hunt 9 (Dec 18, Josh asked; Fable + Opus per repo)** found 16 bugs: radlib #455-#463, radui #215-#221 (2 high: radui #215 GNOME Wayland popup/drag serial, #216 CodeEditor CRLF panic). All fixed, reviewed by Opus, merged and closed (in 2.0.0). Reports: `/mnt/project-files/reviews/deep-hunt-2026-12-18/` (project folder; archive it at the next handoff). Not covered (listed in the reports): net/quic, http3, ssh in depth, 99 of 161 fuzz targets, most of the macOS and Windows backends. Low follow-ups not filed: sqlite `DEFAULT -'abc'` and `-0.0` edge cases.

**The 2.0 smoke kit** is `testing/v2.0.0-smoke-tests.md` plus the runners in `testing/runners/` (radlib). Josh runs it straight from `origin/main`. The kit pins radlib 443148b2 and radui 97f41e0 (re-pinned Dec 18 after the bug-dive fixes; Mac and Win x64 passed on earlier pins; new hand checks MD1 (Mac) and WD1 (Windows) cover the dive fixes). The work folder is `~/Downloads/radtest-2.0`. The copy-paste start blocks for each machine are in the kit file.

| Machine | Status |
|---|---|
| Windows 11 x86_64 | **PASS** Dec 17, run as administrator, after test-only fixes |
| macOS arm64 (MacBook) | **PASS** Dec 17, after test-only fixes. MZ failed only on a kit .DS_Store bug, now fixed (b5ff55e) |
| Windows 11 arm64 (Snapdragon) | not run (released untested on Josh's call, Dec 18); fixes go out as 2.0.x |
| Fedora KDE Plasma Wayland x86_64, plus the XWayland items FX1-FX4 | not run yet; Josh runs it after the release, fixes go out as 2.0.x |
| Raspberry Pi 5, Raspberry Pi OS Wayland | not run yet; Josh runs it after the release, fixes go out as 2.0.x |

Runner flags (bash / PowerShell):
- `--auto-only` / `-AutoOnly`: run only the automatic part.
- `--manual-only` / `-ManualOnly`: skip the 10-15 minute automatic part.
- `--start-at ID` / `-StartAt ID`: begin at that item. Starting at a hands item implies manual-only.
- `--only A,B`: run only the named items.
- `--with-optional`: also run the optional items.

Failure lines print whole in bright red.

**Bug dive (Dec 18, Josh asked):** sweeps by Sonnet high, Opus medium and Fable medium per repo; Fable medium confirmed every report; Fable high fixed; Opus reviewed; findings fixed; merged and closed (in 2.0.0): radlib #522-#533 and #536, radui #253-#266. Behaviour changes are in both `release/v2.0.0-notes.md`. radui #262 #265 #266 (macOS) are compile/vet only: kit item MD1 checks them. Reports: `/mnt/project-files/reviews/bug-dive-2026-12-18/` (archive at the next handoff).

**Status history (Dec 18, ~1:30 PM CT): v2.0.0 is released in both repos.** Open in milestone v2.0.0: nothing. The current state is in "Start here (Dec 19)" below.

### Start here (Dec 19, 2026): v2.0.1 re-smoke, 2.1 paused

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
- Tags and releases happen only on Josh's explicit yes.
- Reviewed, gate-passing merges to main (fixes) and v2.1 (2.1 work) are the lead's call.
- DECISIONS.md changes that set policy need Josh's yes.
- Forgejo issues and milestones are THE tracker, so keep them current. Other app teams file issues there too.
- Keep HANDOFF.md pushed as you go, so work can stop at any time.

**Halt.** "Halt and prepare for handoff" means: stop as soon as a stopping point is reached, push everything, update this file, DECISIONS.md and the tracker, and archive outside-repo notes into `reviews/archive-<YYYY-MM-DD>/`.

**Models and tokens**
- Opus at medium effort is the default. Use Sonnet for clear tasks, Haiku for simple docs and Opus at high effort for release reviews.
- **Fable sparingly** (Josh, Dec 17): only for release reviews and deep bug hunts, and Josh says when he wants a deep hunt. Opus medium is the rule of thumb; Opus high for new features when needed.
- Bug hunts use one Fable-medium and one Opus-medium reviewer per repo, never 4 Fable.
- **Work in parallel wherever possible, always** (Josh, Dec 17).
- Be efficient with tokens: small outputs, no polling loops, and run independent work in parallel.

**Scope.** Prefer depth over breadth. Never duplicate the Go standard library. App projects (RadTerm, gurl, radlux, radlink) contribute only through PRs, which we rework on side branches.

**Platforms**
- Josh's machines are a MacBook (Apple silicon, zsh), a Windows 11 x86_64 laptop, a Windows 11 arm64 Snapdragon, a Fedora KDE Plasma Wayland x86_64 PC and a Raspberry Pi 5. He uses no VMs.
- Never Intel Macs.
- X11 is best effort, with no X11-only features. It is tested hands-on under XWayland (`RADUI_BACKEND=x11`) and in CI on Xvfb. The docs say it is not tested on a native X11 desktop.

**Smoke kits**
- Kits, files and reports go only in `~/Downloads/radtest-<version>/`, never in the home folder. Tests leave nothing behind.
- Hands-on visual checks cover only what changed in that release.
- Each step pairs its instruction with its expected result inline ("Do X. You should see Y."). Never use separate lists.
- Runners must have a skip-auto flag and a start-at flag.
- Every failure line prints whole in red. Instructions print in cyan.
- Steps are plain and concrete.

**Communication.** Show all times in US Central. Lead with what needs Josh, keep it short, and skip the praise.

## 7. Gates (before any push to main or v2.1)

- `gofmt -l .` prints nothing. `CGO_ENABLED=0 go build ./...` and `go vet ./...` pass.
- `go test -short ./...` passes. `CGO_ENABLED=1 go test -race` passes on touched packages. `GOARCH=386 go test -short` passes on touched packages. The radui widget race run takes about 7 minutes, so use `-timeout 30m`.
- **apicompat:** run `go run ./internal/apicompat -only-breaks` in radlib. For radui, run the same tool from a radlib checkout with `-dir ../radui-go`. The allowlist is `api-breaks.txt`.
- Test the combined merge before pushing. CI is in `.forgejo/workflows/` and runs as root without CAP_SYS_ADMIN.
- **Worker hygiene:**
  - Give each worker its own `git worktree` and its own GOTMPDIR.
  - **Never `git stash`.** A shared stash once broke a branch.
  - Never force-push or rewrite history. Push a new branch name instead.
  - Never use a broad `pkill`.
  - Watch disk space.

## 8. Where things live

- **`reviews/` (radlib):** the 1.x hunts, release reviews and the archives.
  - `archive-2026-12-14/`: earlier hunts and the 2.0 break list.
  - **`archive-2026-12-19/`** (on `v2.1`): the 2.1 feature review (`feature-review-2.1-2026-12-19/`, frev-A..L), the Opus bug hunt (`bughunt-2.1-2026-12-19/`, hunt-lib.md and hunt-ui.md) and `parked-2.1-2026-12-19.md` (parked branches and lead decisions).
  - **`archive-2026-12-18/`**: everything that lived outside the repos at this handoff. Its README.md lists the contents: the 2.0 Fable/Opus hunt reports (`project-files-reviews/fable-2.0/`), the 2.1 reviews, the bug hunt 3 and 4 folders, every worker's notes, Josh's 1.3 and 2.0 smoke reports and logs, the 2.0 fuzz crasher, helper scripts, and three untracked fable-3 radui test files. Go files there are renamed `*.go.txt`.
  - radui-go has its own `reviews/`.
- **`testing/` (radlib only):** the smoke kits, runners (`testing/runners/README.md`), helpers and `reports/`.
- **`release/`:** release notes per version. CHANGELOG.md is at the root, and old handoffs are in `release/handoff/`.
