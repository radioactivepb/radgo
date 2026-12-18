# Hand-off: radlib-go and radui-go

This is a self-contained handoff written for a separate team on **Dec 17, 2026, about 11 PM US Central**, last updated **Dec 18, about 8 AM CT** (bug dive: 27 bugs fixed for 2.0; feature dive: 45 issues; 16 more 2.1 branches). To start, you need only this file, the two repos and the Forgejo tracker. Nothing depends on an earlier chat, project folder or memory. Both repos carry the same file. Older handoff text is in `release/handoff/` and in git history.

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

- **`main` (1.x):** the last release is **v1.3.0**, tagged Dec 16 (radlib 28f41888, radui 5484b64e). There is **no 1.x support after 2.0.0** (Josh, Dec 17: everything that uses these libraries migrates to v2). Do not merge anything more to main.
- **`v2` (2.0):** module paths are `.../radlib-go/v2` and `.../radui-go/v2`. radui v2 pins radlib/v2 by pseudo-version.
  - After a radlib v2 change, re-pin radui with `GOFLAGS=-mod=mod go get git.radon.win/radon/radlib-go/v2@<sha> && go mod tidy`.
  - Then run `go generate ./...` in radui `gfx/`, because a stale `gfx/alias.go` fails CI.
- **v2 heads (Dec 18, ~8 AM CT):** radlib `v2` is the HANDOFF commit after 443148b2 (code 443148b2). radui `v2` code is 97f41e0; its go.mod pins radlib 443148b2. The tag steps below re-pin radui to the tagged radlib anyway.
- **Other server branches:**
  - The 15 `v2-<issue>-<slug>` branches are 2.1 work; see section 5.
  - radui `bench-data` is data for the bench job. Keep it.
  - radui has 6 old `desk/*` branches (Dec 12): `desk/uia-1-hook`, `desk/uia-3-win`, `desk/win-dnd`, `desk/win-ime`, `desk/win-popups` and `desk/win-popups-2`. They hold early Windows work for #49-#52 and are not merged.
    - #49, #51 and #52 were rebuilt on the 2.1 branches, so their desk branches only need a check before deletion.
    - `desk/win-ime` is the **only** copy of the IME work for radui #50, so keep it.
- Every branch merged into v2 has been deleted (checked Dec 17 with `git merge-base --is-ancestor`). Delete a branch on the server as soon as it is merged, because server storage is low.

## 4. Where things stand: 2.0.0

**2.0 hardening is done.**
- The Fable and Opus bug-hunt passes 3-8 fixed radlib #329-#453 and radui #179-#213. Pass 8 found no high or medium issues, which is the agreed bar.
- A final fuzz sweep of 109 parser targets was clean.
- #375 was decided by Josh: the Hunspell and libhyphen ports stay, licensed MPL-2.0 per file (NOTICE and LICENSES/MPL-2.0.txt).
- #403 is kept by decision.
- The reports are in `reviews/archive-2026-12-18/project-files-reviews/fable-2.0/`.
- **Deep hunt 9 (Dec 18, Josh asked; Fable + Opus per repo)** found 16 bugs: radlib #455-#463, radui #215-#221 (2 high: radui #215 GNOME Wayland popup/drag serial, #216 CodeEditor CRLF panic). All fixed, reviewed by Opus, merged to v2 and closed. Reports: `/mnt/project-files/reviews/deep-hunt-2026-12-18/` (project folder; archive it at the next handoff). Not covered (listed in the reports): net/quic, http3, ssh in depth, 99 of 161 fuzz targets, most of the macOS and Windows backends. Low follow-ups not filed: sqlite `DEFAULT -'abc'` and `-0.0` edge cases.

**The 2.0 smoke kit** is `testing/v2.0.0-smoke-tests.md` plus the runners in `testing/runners/` (radlib). Josh runs it straight from `origin/v2`. The kit pins radlib 443148b2 and radui 97f41e0 (re-pinned Dec 18 after the bug-dive fixes; Mac and Win x64 passed on earlier pins; new hand checks MD1 (Mac) and WD1 (Windows) cover the dive fixes). The work folder is `~/Downloads/radtest-2.0`. The copy-paste start blocks for each machine are in the kit file.

| Machine | Status |
|---|---|
| Windows 11 x86_64 | **PASS** Dec 17, run as administrator, after test-only fixes |
| macOS arm64 (MacBook) | **PASS** Dec 17, after test-only fixes. MZ failed only on a kit .DS_Store bug, now fixed (b5ff55e) |
| Windows 11 arm64 (Snapdragon) | not run |
| Fedora KDE Plasma Wayland x86_64, plus the XWayland items FX1-FX4 | not run |
| Raspberry Pi 5, Raspberry Pi OS Wayland | not run |

Runner flags (bash / PowerShell):
- `--auto-only` / `-AutoOnly`: run only the automatic part.
- `--manual-only` / `-ManualOnly`: skip the 10-15 minute automatic part.
- `--start-at ID` / `-StartAt ID`: begin at that item. Starting at a hands item implies manual-only.
- `--only A,B`: run only the named items.
- `--with-optional`: also run the optional items.

Failure lines print whole in bright red.

**Bug dive (Dec 18, Josh asked):** sweeps by Sonnet high, Opus medium and Fable medium per repo; Fable medium confirmed every report; Fable high fixed; Opus reviewed; findings fixed; merged to v2 and closed: radlib #522-#533 and #536, radui #253-#266. Behaviour changes are in both `release/v2.0.0-notes.md`. radui #262 #265 #266 (macOS) are compile/vet only: kit item MD1 checks them. Reports: `/mnt/project-files/reviews/bug-dive-2026-12-18/` (archive at the next handoff).

**Open in milestone v2.0.0:** nothing (Dec 18, ~8 AM CT).

**Other open items:**
- The bench job needs token write access to push to `bench-data`. Josh has to grant it.
- WinRT toasts, DocView pinch and X11 touch are known gaps, noted on the 2.1 issues.

**Next steps for 2.0.0:**
1. Help Josh run the three remaining machines and read his reports. Earlier failures were almost all test assumptions, not library bugs. Check that first.
2. Fix what he finds on small `fix/...` branches. Review, run the gates, merge to v2, delete the branch, and push HANDOFF.
3. Tag **v2.0.0 only on Josh's explicit yes**. Tag radlib first, then re-pin radui to the tagged radlib, then tag radui. Release notes are in `release/`.

## 5. 2.1.0 (after the 2.0.0 tag)

**v2.1 branch (Dec 18, Josh):** 2.0 scope is final and v2 stays untouched for the 2.0.0 tag. All 2.1 work merges into the branch `v2.1` (cut from v2 at 73c5b892) now, without waiting for the tag; later v2 fixes are merged forward into v2.1, and v2.1 becomes the 2.1.0 line. The integrator merges the reviewed branches below in order with `git merge --no-ff` and pushes v2.1 after each green batch (old, night, morning). Owed before the v2.1.0 tag: `TestLiveCallback*` (sys/ffi, #346) on a real Mac; the real-machine checks listed on each issue.

There are 15 feature branches. All are pushed, reviewed twice and confirmed approved, and none are merged. Do not merge any of them before v2.0.0 is tagged. The reviews are in `reviews/archive-2026-12-18/project-files-reviews/v2.1/`: BRIEF.md, REVIEW-1, REVIEW-2 and REVIEW-3-confirm.md. Each issue has a comment listing the real-machine checks it needs.

**radlib, merge in this order:**
1. `v2-341-argon2-bcrypt` (e9c5a59)
2. `v2-343-semver-lru-glob` (5bde2de)
3. `v2-342-bmp-ico-tiff` (8db1268)
4. `v2-346-ffi-callbacks` (2f8370f). Run `TestLiveCallback*` on a real Mac first.
5. `v2-340-windows-tray-notify` (dd66653)
6. `v2-189-radlib-support` (b572b80)
7. `v2-347-fontconfig-settings` (fa6241d). Lead decision: desktop font settings are read by default, with a documented opt-out.

**radui, after re-pinning go.mod to the merged radlib:**
1. `v2-192-text-gamma` (50fc393)
2. `v2-187-window-size-icon-monitors` (80af353)
3. `v2-186-rich-clipboard` (94f08c4)
4. `v2-49-windows-popups` (3c51921)
5. `v2-52-windows-dnd` (f6ec91a)
6. `v2-51-windows-uia` (77ee238)
7. `v2-188-touch-pen-gestures` (23cb254)
8. `v2-189-variable-fonts` (8ec1d3c). After 192 is merged, set NoGamma/NoStemDarkening in drawVF and fix TestVariableWeightGolden.

**Known merge breaks:**
- Duplicate `procGetDpiForMonitor` (49 vs 187).
- Duplicate `procRegisterClipboardFormatW` (52 vs 186).
- radui #214 tracks removing the duplication between the DnD and clipboard code.
- For DECISIONS and README conflicts, keep both sides.

**Built Dec 18 (night), reviewed + approved, NOT merged (merge after the v2.0.0 tag, after the 15 branches above):**
- radlib: `v2-464-atomicfile-flock` (8233184f, #464 #465) -> then `v2-469-settings` (eade7c12, #469, built on top of 464); `v2-466-retry` (137bd3d6, #466); `v2-472-undo` (36b06bc9, #472).
- radui: `v2-222-action` (641517aa, #222; UpdateUndo takes an UndoState that radlib app/undo satisfies), `v2-223-widgettest` (f846598f), `v2-224-varlist` (b6487f69; also fixes Root.Layout dropping Relayout during Arrange), `v2-230-findbar` (b389d4c6), `v2-231-tasks` (2727dc2e), `v2-76-x11-followups` (4b5d246a, #76), `v2-50-windows-ime` (66cc11ed, #50, rebuilt from desk/win-ime; delete desk/win-ime only after it merges; behaviour change: Windows start with the IME detached, goes in 2.1 notes).
- Merge conflicts expected only in DECISIONS.md (append lines: keep both) plus those listed in each issue comment; #50 vs v2-49 has 5 trivial conflicts. Regenerate radui widget/README.md once after the batch. 2.1 notes need: Root.Layout second pass, #50 IME change, new widget API under the v2 promise.
- Open nits (not filed): app/settings reserved-key check only sees default values; Reload with pending changes + damaged file skips system/env reload; sqlite DEFAULT -'abc' / -0.0.
- Bugs still open need Josh: radlib #15 #51 (DWG data), radui #20 (HiDPI on real machines), #214 (after 2.1 merges).

**Built Dec 18 (morning), reviewed by Opus, findings fixed, NOT merged (merge after the v2.0.0 tag):**
- radlib: `v2-468-uuid` (f04ee1ec), `v2-467-term` (1764772e, adds encoding/terminfo.Lookup), `v2-498-crash` (ec50099c), `v2-500-fswatch-debounce` (feb6799b; Ignore is a method, not an Options field, to keep Options comparable), `v2-534-http3-idna` (101894de), `v2-496-sysproxy` (50d17408; macOS + GNOME-without-portal not done, keep #496 open), `v2-497-assoc-windows` (8a48f9fd; registry code never run on Windows).
- radui: `v2-271-banner` (378c104), `v2-234-small-widgets` (99c6d86), `v2-232-validation` (23e5352), `v2-269-textfield-depth` (96432f8, **built on v2-232: merge after it**), `v2-272-ui-scale` (9516ca5; desktop text scale is opt-in via FollowTextScale), `v2-233-wrap-overflow` (af481fb), `v2-268-translations` (ac3440a; slice 1 only, keep #268 open), `v2-236-a11y` (c01aeb8), `v2-270-rename-typeahead` (30517cd; GridView part waits for #225).
- All fix-ups were re-checked by Opus (Dec 18 ~8 AM CT): OK. Small open items: sys/assoc winOwnProgID should also refuse a dot in the part after App.ID (LOW); whichever of v2-270 / v2-268 merges second adds `Strings.Rename` for the rename field label.
- Merge notes: v2-269 commit 840056a and v2-224-varlist both fix Root.Layout dropping a Relayout made during Arrange: keep v2-224's two-pass loop and delete v2-269's `layoutAgain` field (checked: full widget suite passes with the loop on v2-269). v2-224 vs v2-234 (List.syncRows placeholder) and v2-224 vs v2-270 (rename editor in syncVar, placeEditor must use rowSpan) need hand merges, described in each branch's DECISIONS line. Whichever of v2-233 / v2-268 merges second adds `Strings.More`; every branch with a new built-in string adds a Strings field after v2-268. v2-236's a11y.Invalid wires into v2-232's accessWalk hook. Regenerate READMEs after each batch.
- Rule (lead, Dec 18): new API in a Stable package carries no per-symbol status marker; behaviour not yet checked on a real desktop goes in the 2.1 smoke list and gates the v2.1.0 tag, not the merge.
- Follow-up issues filed: radlib #534 (done on branch), #535 highlight step budget; radui #285 clear/reveal buttons keyboard + a11y.

**Feature dive (Dec 18, Josh asked):** Opus and Fable surveyed again; Fable sorted 45 new issues (radlib #495-#521, radui #267-#284) onto 2.1/2.2/backlog; table: `/mnt/project-files/reviews/feature-dive-2026-12-18/SORTED.md`.

**New 2.1/2.2 issues (Dec 18 feature run-through):** Opus surveyed both repos for app-useful gaps; Fable sorted them per Josh's rule (2.1 = immediately useful, 2.2 = somewhat useful, v2.x-backlog = nice to have) and filed 62 `feature` issues: radlib #464-#494, radui #222-#252 (radui v2.x-backlog milestone created). Lead accepted Fable's sort. Josh lets the lead pick milestones for new ideas without asking. Table and build order: `/mnt/project-files/reviews/feature-runthrough-2026-12-18/SORTED.md`. v2.1.0 is now large (26 new issues on top of the 15 branches).

**Then:** build a 2.1 smoke kit whose hands-on checks cover **only what changed** in 2.1. Follow the same runner rules as in section 6. Josh wants many parallel workers for 2.1. The v2.2.0 and v2.x-backlog milestones hold the later items.

## 6. Josh's standing rules (full, dated list in DECISIONS.md)

**Process**
- Tags and releases happen only on Josh's explicit yes.
- Reviewed, gate-passing merges to v2 are the lead's call.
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

## 7. Gates (before any push to v2)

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
