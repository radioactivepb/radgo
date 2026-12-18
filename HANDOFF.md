# Hand-off: radlib-go and radui-go

Self-contained handoff (Dec 15, 2026, ~10 PM CT). A new team needs only this file, the two repos and the Forgejo tracker. Nothing depends on any earlier chat, project folder or memory. Both repos carry the same file. Older handoff text: `release/handoff/HANDOFF-history-2026-12-15.md`.

Read in this order: this file → `DECISIONS.md` (Josh's standing rules and every past decision, dated) → `TEAM.md` (roles) → the Forgejo issues and milestones (the to-do tracker) → `reviews/` when you need the detail behind a fix.

## 1. What these are

- **radlib-go** (`git.radon.win/radon/radlib-go`): a pure-Go general library (formats, compression, crypto, net, sys, fonts, text, FFI, and more). No CGO.
- **radui-go** (`git.radon.win/radon/radui-go`): a pure-Go desktop GUI library built on radlib (Wayland, X11, macOS Cocoa, Win32; widgets; accessibility).
- Owner: Josh (Forgejo user `radon`). Desktop only until 2.0. 32-bit builds must pass (FFI needs them).

## 2. Access

- Forgejo at https://git.radon.win. The token is in env var `RADON_GIT_TOKEN`. If it is missing, or the sandbox blocks host `git.radon.win`, tell Josh at once.
- Use it only through a credential helper. Never put it in a URL, file, commit, log or message:
  ```
  git config --global credential.https://git.radon.win.helper '!f() { echo username=x; echo "password=$RADON_GIT_TOKEN"; }; f'
  git clone --filter=blob:none https://git.radon.win/radon/radlib-go.git
  git clone --filter=blob:none https://git.radon.win/radon/radui-go.git
  ```
  A full clone is very slow from this server; `--filter=blob:none` takes about 3-4 minutes for both.
- API: `https://git.radon.win/api/v1/repos/radon/<repo>/...` with header `Authorization: token $RADON_GIT_TOKEN`. Issues, milestones, releases (POST `/releases`) and CI runs (`/actions/tasks`) all go through it. Cancel a CI run with POST `/actions/runs/{API run id}/cancel`. The API id is not the web run number.
- Go: go1.26.12, `GOPRIVATE=git.radon.win`, `GOPROXY=https://proxy.golang.org,direct`.

## 3. Branches and versions

- `main` ships 1.x. Released: **v1.2.0** in both (radlib da5a2069, radui db7714a6).
- `v2` is a long-lived branch for 2.0, with module paths `.../radlib-go/v2` and `.../radui-go/v2`. radui v2 requires radlib-go/v2. 2.0 work branches are named `v2-<n>-slug` and merge into v2 only.
- After each 1.x batch, merge main into v2, take main's side, and rewrite imports on the changed .go files: `perl -pi -e 's#git\.radon\.win/radon/radlib-go(?!/v2)(?=[/\]"` ]|$)#git.radon.win/radon/radlib-go/v2#g'` (same for radui-go). Keep radui v2's go.mod pin on radlib-go/v2. After a radlib v2 change, re-pin radui v2 with `go get git.radon.win/radon/radlib-go/v2@<sha> && go mod tidy`, then `go generate ./...` in radui `gfx/`, because a stale `gfx/alias.go` fails CI.
- **Heads now:** radlib main cc043be0 (docs commits since), v2 2621e3e8. radui main 109e6333 (go.mod pins radlib pseudo-version 0215e9f6, which has all the code radui needs), v2 abe129b7 (pins radlib/v2 c0732a80).
- Other open branches: only radui `desk/*` (unmerged Windows UIA, drag-and-drop, IME and popup work for radui #49-#52, far behind main, waiting on Josh's Windows tests). Delete every branch on the server as soon as it is merged, because server storage is low.

## 4. Where things stand (read this first)

**State 2026-12-17 (US Central).** v1.3.0 was tagged Dec 16 (radlib 28f41888, radui 5484b64e). 2.0 hardening is done: the Fable/Opus bug hunt passes 3-8 fixed radlib #329-#453 and radui #179-#213. #375 was resolved by Josh (the Hunspell and libhyphen ports are MPL-2.0 per file). #403 is kept by decision. Pass 8 on compress/archive found no high or medium issues. Reports are in the project files `reviews/fable-2.0/` (to be archived into `reviews/` on handoff). v2 heads: radlib 744cd8f4 (plus this commit), radui e4286475.

**Next:** Josh runs the 2.0 smoke kit (`testing/v2.0.0-smoke-tests.md`) on 5 machines: macOS arm64, Windows x86_64, Windows arm64, Fedora KDE Wayland x86_64 (plus an XWayland run), and Raspberry Pi 5 with Raspberry Pi OS Wayland. Results go in `~/Downloads/radtest-2.0`. Then fix what he finds, then tag v2.0.0 only on Josh's yes (radlib first, then radui re-pinned).

**Policies:** the X11 backend is best-effort, tested under XWayland and Xvfb CI, not on native X11. No Intel Macs. Test files only under `~/Downloads/radtest-<version>`. Nightly fuzz and bench jobs run on v2.

**Open:** The bench job needs token write access for the bench-data branch. (Decided Dec 17: no 1.x support after 2.0.0; final fuzz sweep of 109 parser targets on 744cd8f4 was clean.)

**2.0 smoke results:** Windows x86_64 PASS (Dec 17, after Windows test fixes; radlib 8bf555ec, radui d3b1d94c). macOS arm64 PASS (Dec 17, after Mac test fixes; radlib 77a383d6, radui aad9a8a6; MZ failed only on a kit .DS_Store bug, fixed). Still to run: Windows arm64, Fedora (+XWayland), Pi 5. Open: #454 (verify fileop link checks on real Windows).

**2.1 branches (Dec 17, all reviewed and approved, NOT merged until v2.0.0 is tagged):** details and merge notes in project files reviews/v2.1/REVIEW-3-confirm.md.
- radlib, merge in this order: v2-341-argon2-bcrypt, v2-343-semver-lru-glob, v2-342-bmp-ico-tiff, v2-346-ffi-callbacks (run TestLiveCallback* on a real Mac first), v2-340-windows-tray-notify, v2-189-radlib-support, v2-347-fontconfig-settings (lead decision: desktop font settings are read by default, with a documented opt-out).
- radui, after re-pinning go.mod to the merged radlib: v2-192-text-gamma, v2-187-window-size-icon-monitors, v2-186-rich-clipboard, v2-49-windows-popups, v2-52-windows-dnd, v2-51-windows-uia, v2-188-touch-pen-gestures, v2-189-variable-fonts (set NoGamma/NoStemDarkening in drawVF after 192; fix TestVariableWeightGolden).
- Known merge breaks: duplicate procGetDpiForMonitor (49 vs 187) and procRegisterClipboardFormatW (52 vs 186); DECISIONS/README conflicts keep both sides.
- Real-machine checks are in comments on each issue; the 2.1 smoke kit covers only what changed (Josh's rule).


**2.1 branches** are pushed but not merged until after the 2.0 tag: `v2-341-argon2-bcrypt` (needs a password-DB example) and `v2-343-semver-lru-glob`.

## 5. Josh's standing rules (full, dated list in DECISIONS.md)

- **Process:** tags and releases only on Josh's explicit yes. Reviewed, gate-passing merges to main are the lead's call. Forgejo issues and milestones are THE tracker, so keep them current: issues = bugs and fixes (other app teams file theirs there too, so check for new ones), milestones = releases. Ideas go only under the `idea` label. Before fixing a bug-hunt issue, check whether another branch already fixed it.
- **Scope:** feature freeze. Only bug fixes, 1.3.0 and 2.0. The 2.0 break list is LOCKED, and new 2.0 API must be additive. App projects (RadTerm, gurl, radlux, radlink) contribute only by opening PRs. We rework each fold-in on a `v2-<pr>-<slug>` side branch and merge it into v2 only.
- **Models and tokens:** Opus at medium effort by default, Sonnet for clear tasks, Haiku for simple docs, Opus at high effort for release reviews. **Never Fable.** Tokens are tight: fewest workers, no optional review passes, small outputs, no polling loops. Run independent work in parallel. Keep HANDOFF.md pushed as you go so work can stop at any time.
- **Testing:** smoke tests only for 1.x. Josh tests only on his own machines: MacBook Air (Apple silicon, zsh), Windows 11 ARM (PowerShell), Fedora 45 KDE Plasma Wayland x86-64. Don't ask for other platforms. X11 is permanently untested on real machines (Xvfb only). Behaviour not run on a real machine is marked "untested" in release notes. Manual steps are plain and concrete: exact clicks, then "You should see", then "It's a FAIL if". The runner prints instructions in cyan. Tests must never leave files behind.
- **Communication:** all times in US Central. Lead with what needs Josh, keep it short, no praise.
- **Halt and prepare for handoff** (Josh, verbatim): "if I say to halt and prepare for handoff, that will always mean to stop ASAP when a stopping point can be reached, and write to all the .md files necessary to brief the other team." Push work in progress, update this file, DECISIONS.md and the tracker, and sweep stale .md files.

## 6. Gates (before any push to main or v2)

- `gofmt -l .` prints nothing. `CGO_ENABLED=0 go build ./...` and `go vet ./...` pass.
- `go test -short ./...` passes. `CGO_ENABLED=1 go test -race` passes on touched packages (race needs cgo). `GOARCH=386 go test -short` passes on touched packages.
- apicompat: radlib `go run ./internal/apicompat -old <last tag> -new HEAD`, 0 failing. For radui, run the same tool from a radlib checkout with `-dir <radui>`.
- Always test the COMBINED merge before pushing. CI is in `.forgejo/workflows/ci.yml`. The runner is root without CAP_SYS_ADMIN, so tests that need mount namespaces skip on EPERM. The radui widget race run takes about 7 minutes, so use `-timeout 30m`.
- Worker hygiene: each worker uses its own `git worktree` and never `git stash`. Use a unique `mktemp -d` as GOTMPDIR and no broad `pkill`. Watch disk space, because the go-build cache grows large. Force-push and history rewrites are not allowed: push a new branch name instead.

## 7. Where things live

- `reviews/`: `bughunt3/` and `bughunt4/` (area reports, SUMMARY.md, FIX-BRIEF.md = the worker brief for fixing hunt issues, repro tests renamed `*.go.txt`), `release-review-1.3.0.md`, `smoke-1.2.1-wording-review.md`, and `archive-2026-12-14/` (earlier bug hunts, big reviews, the 2.0 break list). radui-go has its own `reviews/bughunt3/` and `bughunt4/`.
- `testing/` (radlib only): the smoke kits, runners, `reports/` (Josh's past results).
- `release/`: release notes per version, CHANGELOG.md at the root, old handoffs in `release/handoff/`.
