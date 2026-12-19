# Hand-off: radlib-go and radui-go

This is a self-contained handoff written for a separate team on **Dec 17, 2026, about 11 PM US Central**, last updated **Dec 19, 2026 (US Central)** (v2.0.0 released; v2.0.1 fixes are on main, untagged, waiting on Josh's re-smoke; 2.1 is paused by Josh; branch model: `main` = 2.0.x and `v2.1` = 2.1.0). To start, you need only this file, the two repos and the Forgejo tracker. Nothing depends on an earlier chat, project folder or memory. Both repos carry the same file. Older handoff text is in `release/handoff/` and in git history.

Read in this order:
1. This file.
2. `DECISIONS.md`: Josh's standing rules and every past decision, dated.
3. `TEAM.md`: roles.
4. The Forgejo issues and milestones, which are the to-do tracker.
5. `reviews/`, when you need the detail behind a fix. The newest archive is `reviews/archive-2026-12-18/` in radlib-go (see section 8).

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
- **2.1 is paused** (section 5 on `v2.1`). Do not start new 2.1 work without Josh's go.
- Josh plans smoke testing and a look at the bug fixes next (Dec 20).

**Other open items:**
- The bench job needs token write access to push to `bench-data`. Josh has to grant it.
- WinRT toasts, DocView pinch and X11 touch are known gaps, noted on the 2.1 issues.

**Next steps for 2.0.x (on main; written Dec 18, see "Start here (Dec 19)" above for the current state):**
1. Josh runs the kit on the Linux machines: Fedora KDE Plasma Wayland (with FX1-FX4) and the Raspberry Pi 5. Windows 11 arm64 has not been run either. Help him and read his reports. Earlier failures were almost all test assumptions, not library bugs. Check that first.
2. Fix what he finds on small `fix/...` branches off main. Review, run the gates, merge to main with `--no-ff`, delete the branch, merge main forward into v2.1, and push HANDOFF.
3. Release the fixes as v2.0.x (next unused patch number) **only on Josh's yes**: tag radlib first, re-pin radui main to the radlib tag, then tag radui. Release notes go in `release/`.

## 5. 2.1.0 (this branch, `v2.1`)

**PAUSED (Josh, Dec 18 ~10:38 PM CT: "take the foot off the gas on 2.1").** No new 2.1 work, no merges of parked branches, without Josh's go. v2.1 heads on Dec 19 (before this handoff commit): radlib `d1700540`, radui `dd4bdc3` (pins radlib `7282d403`). Priority now is 2.0.x on main (section 4, "Start here"). The 2.1 feature review pass (all 70 merged M/L features, Fable) and an Opus bug hunt were done Dec 19; reports are in radlib-go `reviews/archive-2026-12-19/` on this branch (`feature-review-2.1-2026-12-19/` frev-A..L, `bughunt-2.1-2026-12-19/` hunt-lib.md and hunt-ui.md, and `parked-2.1-2026-12-19.md`). Standing review rule (Josh): S features Opus medium review, M Fable medium, L Fable high.

`v2.1` is the 2.1.0 integration line (Josh, Dec 18; branch model in section 3). It was cut from the old v2 at 73c5b892; main (v2.0.0) was merged forward into it on Dec 18. 2.1 work branches off v2.1 as `v2.1-<issue>-<slug>` and merges back with `git merge --no-ff`; fixes come in from main by merging main forward. radui v2.1 pins a radlib v2.1 commit by pseudo-version: re-pin after each radlib v2.1 push (section 3).

**Merged into v2.1 (Dec 18), each reviewed and gate-passing:**
- The 15 older 2.1 branches (radlib #341 #343 #342 #346 #340 radui#189 #347; radui #192 #187 #186 #49 #52 #51 #188 #189). Reviews: `reviews/archive-2026-12-18/project-files-reviews/v2.1/`.
- The night batch (radlib #464 #465 #469 #466 #472; radui #222 #223 #224 #230 #231 #76 #50) and the morning batch (radlib #468 #467 #498 #500 #534 #496 #497; radui #271 #234 #232 #269 #272 #233 #268 #236 #270).
- **All S-rated 2.1 issues, built and merged Dec 18:** radlib #535 #521 #510 #486 #512 #511 #499 #482 #480 #479 #476 #474 #473; radui #285 #284 #278 #277 #244 #249 #274 #227 #238. Follow-up issues from these builds are noted by the lead and still to be filed.

**Next (written Dec 18, superseded by the pause above; resume only on Josh's go):** build the M- and L-rated 2.1 issues on v2.1, using the triage table `/mnt/project-files/reviews/triage-2.1-2026-12-18/` (radlib-go.md, radui-go.md: every open v2.2.0 and backlog issue was moved to milestone v2.1.0 and rated S/M/L; archive the folder into `reviews/` at the next handoff). Josh wants many parallel workers for 2.1. Then build a 2.1 smoke kit whose hands-on checks cover **only what changed** in 2.1, following the runner rules in section 6. v2.1.0 is tagged only on Josh's yes.

**Owed before the v2.1.0 tag:** `TestLiveCallback*` (sys/ffi, #346) on a real Mac; the real-machine checks listed on each issue (rule, lead Dec 18: new API in a Stable package carries no per-symbol status marker; behaviour not yet checked on a real desktop goes in the 2.1 smoke list and gates the tag, not the merge).

**Real-desktop checks owed for the 2.1 smoke list** (moved here from the per-symbol `Experimental:` markers removed by #307; binding markers stay, at Josh's request). Each was tested only in package tests (offscreen Root, fake host, fake compositor or Xvfb):
- widget: SegmentedControl, NavView, PageStack, Wizard, GridView, DiffView, Avatar (screen reader and a real app); Drag handed to the desktop; DocumentController (macOS edited dot not set); FindBar (count not announced), Settings, SeekBar, VolumeControl, TransportControls, AsyncImage, animated Image, ImageCache, Panes, ZoomView (pinch on real touch hardware); List variable heights; CodeEditor hooks with a real language server and its completion popup window; TitleBar (Windows, macOS, real compositors and window managers); App/OpenWindow, AppOptions.SingleInstance, LastWindow and OnReopen (macOS not run); Root.Transitions, ReduceMotion, OnFrame, FocusOrder; Tween/Easing; Inspect/WidgetInfo; SyncMenuItems.
- window: Hide/Show/Activate/SetKeepAbove (window managers' side on X11, Windows, macOS); LockPointer and App.NewCursor (Windows, macOS, other compositors, real mice); CustomTitleBar (Windows, macOS, real compositors); ScreenPosition (Windows, macOS, X11 under a reparenting WM); SetKeepRunning, ReopenEvent, QuitEvent (not run on a Mac); Desktop.ReduceMotion (GNOME, KDE, Windows, macOS); size/icon/monitors, rich clipboard and touch per the package doc sections; Windows "PTP pinch zooms the Image well; Ctrl + hi-res mouse wheel still scrolls" (#301).
- a11y: the Windows UIA adapter with Narrator, NVDA and Accessibility Insights or Inspect (#51), including Announce, Invalid and Busy (#299).

**Still open:**
- Kept open after partial work: radlib #496 (sysproxy: macOS and GNOME-without-portal not done), radui #268 (translations, slice 1 only), radui #270 GridView part (waits for #225), radlib #340 WinRT toasts with buttons.
- Small items not filed: sys/assoc winOwnProgID should also refuse a dot in the part after App.ID (LOW); app/settings reserved-key check only sees default values; Reload with pending changes plus a damaged file skips the system/env reload; sqlite `DEFAULT -'abc'` / `-0.0`.
- Bugs that need Josh: radlib #15 #51 (DWG data), radui #20 (HiDPI on real machines), #214 (DnD/clipboard duplication, now that 2.1 is merged).
- 2.1 release notes need: the Root.Layout second pass, the #50 IME change (Windows starts with the IME detached), the storage/kv NextSequence format note (CHANGELOG), and the new widget API under the v2 promise. Regenerate package READMEs before the tag.

### Parked 2.1 branches (Dec 19, 2026), radui-go

Josh paused 2.1 on Dec 18 ~10:38 PM CT; nothing was merged after that point. Each branch below is based on origin/v2.1 of its day, has one fix per issue, and had green gates when pushed. Merge order notes: DECISIONS/CHANGELOG/README conflicts keep both, then regenerate. The radlib list is in radlib-go's HANDOFF.

- v2.1-308-list-row-ops edb9864 (#308 HIGH, #309, #310) — APPROVED with nits (SetCount cell-clear test, slow-click/EditCell tests, doc wrap)
- v2.1-311-bind-onchange-order b16d8b7 (#311, #294; core #251 binding: On... once after subscribers, skipped if refused) — APPROVED with nits (VolumeControl doc, textinput.go:186 doc)
- v2.1-295-suggest-timepicker 62e7ab4 (#295, #296) — APPROVED
- v2.1-297-table-tree-breadcrumb 0b40f89 (#297, #298 Tree Drag.Items = nodes, #300 + Strings.Location) — APPROVED with nits
- v2.1-299-platform-fixes ce59017 (#299 UIA Announce/Invalid/Busy, #305, #301, #304, #303) — APPROVED (Windows untested: Narrator/NVDA)
- v2.1-302-touch-state da6baf1 (#302, #306) — APPROVED with LOWs (touchPrune untested; non-*window.Window host guard)
- v2.1-307-docs-status fa13bff (#307; ~70 per-symbol Experimental markers removed, binding markers kept; untested list in HANDOFF s5) — APPROVED with LOW (restore 3 behaviour sentences in avatar/document/findbar docs)
- v2.1-312-titlebar-drag e9c4f2b, v2.1-313-mac-quit-order 5a083bb, v2.1-314-doc-close-reentry 994e8b4, v2.1-315-treetable-hit 383ac30, v2.1-316-completion-range a0355a5 — NOT REVIEWED
- v2.1-317-diffview-alloc d6edf13 (#317 HIGH, M), v2.1-319-textfield-cancel 23d4c9b — NOT REVIEWED
- v2.1-318-touch-zoom b939060 (#318) — NOT REVIEWED; based on v2.1-302-touch-state, merge after it
- Still open partial: #243 (badges, progress, attention), #248 (Windows/macOS print, window portal handle).

### Lead decisions recorded Dec 19

#298 Tree Drag.Items = nodes; #311 On... once after subscribers, skipped when refused; #294 report from inside On... during apply is an edit, display sanitization is not; #559 MaxPixels int, negative = no limit; #554 https PAC URL stripped to scheme://host:port/; #555 unicast only on-link else multicast; #553 never fail a build over version info; #540 empty Date + Year means that year, partly parsed tags -> ErrFormat, SkipPictures keeps pictures; no per-symbol status markers except Josh's binding ones.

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
  - **`archive-2026-12-18/`**: everything that lived outside the repos at this handoff. Its README.md lists the contents: the 2.0 Fable/Opus hunt reports (`project-files-reviews/fable-2.0/`), the 2.1 reviews, the bug hunt 3 and 4 folders, every worker's notes, Josh's 1.3 and 2.0 smoke reports and logs, the 2.0 fuzz crasher, helper scripts, and three untracked fable-3 radui test files. Go files there are renamed `*.go.txt`.
  - radui-go has its own `reviews/`.
- **`testing/` (radlib only):** the smoke kits, runners (`testing/runners/README.md`), helpers and `reports/`.
- **`release/`:** release notes per version. CHANGELOG.md is at the root, and old handoffs are in `release/handoff/`.
