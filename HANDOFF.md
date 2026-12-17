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

**1.3.0 smoke is done; waiting only on Josh's yes to tag (Dec 16, 6:15 PM CT).** Mac: all hands-on items passed (radlib `testing/reports/mac-smoke-2026-12-16.md`). Windows and Fedora were not run: Josh said to assume them good and move on, so their items are closed and marked untested in the notes. Next is step 3 below. It is 1.3.0, not 1.2.1, because new API means a minor bump (Josh, Dec 15). It contains bug hunt 3 (radlib #229-#296, radui #137-#170), bug hunt 4 (radlib #299-#327, radui #168 #172-#178), radlib #328 (LZMA encoder could write corrupt or silently wrong streams at a buffer refill), and radui #115 (CodeEditor big files, plus new `CodeEditor.Find`, `CodeEditor.ReplaceAll` and `a11y.TextLine.XStart`).

- Release review done (Opus high, `reviews/release-review-1.3.0.md` in radlib). Verdict: ready. Its text fixes are merged. apicompat: radlib has no API changes; radui has the 3 additions above and no breaks. gofmt, vet, cross-builds (linux/windows/darwin amd64+arm64, linux/windows 386), `go test -short` and race tests are all green. Forgejo CI is green.
- Release notes: `release/v1.3.0-notes.md` and the `CHANGELOG.md` entry `v1.3.0 (unreleased)` in both repos. At tag time, fill in the final sha, gates and date.
- Open v1.3.0 issues, all real-machine checks covered by the smoke kit: radlib #185 #50 #49; radui #109 #94 #85 #81 #61.
- Josh decided on Dec 15: radlib #51 and #15 (DWG calibration and lineweights) are moved off v1.3.0 with no milestone. For radui #157 (Wayland object-id trust), the first half is in 1.3.0. The second half (libwayland-style `delete_id` handling) is fixed on radui v2 in abe129b and ships in 2.0. The issue is closed on the v2.0.0 milestone.

**Next steps, in order:**
1. **Josh runs the 1.3.0 smoke kit** on his 3 machines. Kit: radlib `testing/v1.3.0-smoke-tests.md` ("How to run it" at the top has the copy-paste blocks) and `testing/runners/run-smoke.sh` (Mac/Fedora) and `run-smoke.ps1` (Windows: `powershell -ExecutionPolicy Bypass -File .\run-smoke.ps1`). It is pinned to radlib 3832f2f1 / radui 46b8e594. Commits after those are docs only. Work dir `~/radtest-1.3.0`. He sends back `~/radtest-1.3.0/smoke-report-<os>-<date>.md`. Flags: `--auto-only`, `--manual-only`, `--only IDs`. If main moves before he runs it, re-pin the shas in the .md, `run-smoke.sh`, `run-smoke.ps1` and `runners/README.md`.
2. Fix what he finds: Opus medium, reviewed by someone other than the author, gates green, merge to main, close the issue with the sha. Re-pin the kit if he must rerun items.
3. **Tag only on Josh's explicit yes.** Tag radlib v1.3.0 first and create its release page through the API. Then in radui: `go get git.radon.win/radon/radlib-go@v1.3.0 && go mod tidy`, rerun the gates, update the pin line in the notes, tag radui v1.3.0 and create its release page. Close the v1.3.0 milestones and move leftovers. Merge main into v2 in both repos.
4. **Then 2.0 testing.** v2 has the locked API breaks (radlib #192 #195 #222, radui #97 #119 #120 #121; list in `reviews/archive-2026-12-14/v2.0.0-api-break-list.md`), fold-ins (socks, netrc, sasl, ftp, pty, terminfo, text/vt) and new packages (encoding/ics, sys/trash, font/color ClipBox, linux/arm64 FFI tested under qemu only). Notes are in `release/v2.0.0-notes.md` on v2. Before Josh uses `testing/v2.0.0-pre-merge-tests.md`, re-pin it to the v2 heads. Josh wants a thorough bug hunt before 2.0, with every bug it finds fixed into 2.0 before the tag. **Done so far (Dec 16):** a hunt of v2-only code (fold-ins, new packages, radui break-list and #157 changes; main's code had hunts 3 and 4) found 6 bugs, radlib #329-#334 (net/ftp 1xx desync, ics BEGIN/END, sixel MaxSide overflow, vt sixel and kitty work budgets). All fixed, reviewed and merged into radlib v2 at 2621e3e8, issues closed. Reports, review and repro tests: radlib `reviews/bughunt-v2b/`. radui v2 needed no re-pin (it imports none of those packages). Still to do before the 2.0 tag: add #329-#334 to `release/v2.0.0-notes.md`, and decide with Josh whether a wider hunt (all of v2, not only v2-only code) is wanted.

**Known loose ends:** `run-smoke.ps1` has never run on Windows PowerShell 5.1. On Dec 16 it ran under PowerShell 7.7 on Linux (items W7, W10, W17, with RADTEST_SRC/RADTEST_DIR): no script errors besides Windows-only cmdlets, and the Windows test code it calls vets clean for windows/arm64. Wording-review item 13 is not done (`reviews/smoke-1.2.1-wording-review.md`). The 2.0 docs issues radlib #224 and radui #122 are partly done and wait until later. Small follow-ups: radui #76 (low X11 items) and the `idea`-label issues.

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
