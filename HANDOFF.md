# Hand-off: radgo (RadLib and RadUI)

Written Dec 20, 2026 (US Central) at the radgo cutover; section 4 updated Dec 22, 3:45 PM CT. It replaces the two Dec 19 hand-offs of radlib-go and radui-go, which are kept verbatim in [archive/handoff/radlib/](archive/handoff/radlib/) and [archive/handoff/radui/](archive/handoff/radui/) (one file per old branch, `main` and `v2.1`). To start you need only this file, the radgo repo and the Forgejo tracker. Nothing depends on an earlier chat, project folder or memory.

Read in this order:
1. This file.
2. [DECISIONS.md](DECISIONS.md): Josh's standing rules first, then every decision, dated.
3. [PLAN.md](PLAN.md): the open work by version.
4. [TEAM.md](TEAM.md): roles.
5. The Forgejo issues and milestones of radon/radgo: the to-do tracker. [docs/issue-map.md](docs/issue-map.md) maps old issue numbers to radgo numbers for the 50 issues that were open at the cutover (migrated Dec 20, 2026); closed issues stay in the old trackers.
6. `archive/`, when you need history or the detail behind a fix.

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
- **Old repos:** radlib-go and radui-go stay on the server, untouched and readable. Never push, tag or write to them in any way (Josh). They get no archive flag or pointer commit until Josh says so. Their push mirrors to GitHub were removed on Dec 20 when radgo went live (Josh approved this one change).

## 3. Branches and versions

Versions restarted in v0 on Dec 20 (Josh). The old minor lines carry on:

| Old (radlib-go, radui-go) | radgo | Tag | Branch |
|---|---|---|---|
| 2.0.0 | 0.2.0 | none (old tags `legacy/radlib-go/v2.0.0`, `legacy/radui-go/v2.0.0`) | `main` |
| 2.0.1 | 0.2.1 | `v0.2.1`, the first radgo tag | `main` |
| 2.1.x | 0.3.x | `v0.3.0` on Josh's yes | `v0.3` |
| 2.2.x | 0.4.x | later | `v0.4`, cut from `v0.3` on Dec 22 |

- **`main` = the 0.2.x line: bug fixes only.** Fixes go on small `fix/...` branches off `main`, merged with `git merge --no-ff`, then `main` is merged forward into `v0.3` (`git merge --no-ff origin/main`).
- **`v0.3` = the 0.3.0 integration line** (the old `v2.1`). Work branches are `v0.3-<issue>-<slug>`, merged back with `--no-ff`.
- No other long-lived branches. Delete every short-lived branch on the server as soon as it is merged; storage is low.
- Old tags are kept as `legacy/radlib-go/vX` and `legacy/radui-go/vX`.
- The old GitHub mirror CI work (branches `v2.0.1-ci-tools` in radlib-go and `v2.0.1-ci-all-branches` in radui-go) is ported into radgo's `.github/` and `scripts/`. In radgo it is kept as tags `legacy/radlib-go/branch/v2.0.1-ci-tools` and `legacy/radui-go/branch/v2.0.1-ci-all-branches`; the old repos still have the branches.
- radgo is mirrored to the public GitHub repo radioactivepb/radgo by a Forgejo push mirror (on every commit), and `.github/workflows/ci-desktop.yml` runs there on every branch: Linux, macOS and Windows. The account is on the Free plan (20 jobs at once, 5 macOS), so pushes to work branches skip linux-arm64 and linux-386; `main` and `v0.3` run everything. Read results with `scripts/ci-status.sh <commit>` (needs RADON_GH_TOKEN).
- Tags and releases only on Josh's explicit yes. 1.x is over, with no support.
- Milestones map the same way: v2.0.1 = v0.2.1, v2.1.0 = v0.3.0, v2.2.0 = v0.4.0. radgo issue numbers are new; old references such as "radlib #570" or "radui #334" mean the old repos.
- The README promise text stays as written (Josh, Dec 20); radgo 1.0 will carry the same promise.

## 4. Where things stand

### 0.2.x (`main`)

- **v0.2.1 released Dec 20, 2026** (first radgo tag), with no re-smoke (Josh, Dec 20: "we can do away with the resmokes. and release 0.2.1 right away"). Notes: [release/v0.2.1-notes.md](release/v0.2.1-notes.md). GitHub CI passes on Linux, macOS and Windows except radgo #27 on macOS.
- Fixes since 0.2.0 that are in it: radlib #538 #562 #563 #564; radui #288 #289 #320 #321 #322 #323 #324 (diagnostics) #325 #326 (containment) #330 #334 (a program Replace flipped ReadOnly while OnChange ran; unit tests only).
- **Untested on real machines, marked so in the notes, issues stay open:** radlib #563 #564, radui #322 #324 #326. The issue comments hold Josh's steps. When he runs them, help him and treat failures as test assumptions first.
- 0.2.0 smoke status: Windows 11 x86_64 and macOS arm64 passed (Dec 17). Not run: Windows 11 arm64, Fedora KDE Plasma Wayland (with XWayland items FX1-FX4), Raspberry Pi 5. The 0.2.0 kit and runners are history (in `testing/archive/`) and test the old repos. A future smoke run uses a copy of `testing/v0.2.1-smoke-tests.md` and its runners (`run-smoke-0.2.1.*`) renamed for the version under test; see `testing/runners/README.md` for flags. Work folder `~/Downloads/radtest-<version>`.
- Next for 0.2.x: fix what Josh finds on `fix/...` branches, gates in section 6, merge forward into `v0.3`, release as 0.2.x on his yes.

### 0.3 (`v0.3`, old 2.1)

**v0.3.0 is not tagged yet (Dec 22, 3:45 PM CT).** Work that needs no machine of Josh's goes on; tests on his Mac and PC stopped at 3:50 PM CT until he offers them again.

Josh approved the merge of `v0.3` into `main` and the tag v0.3.0 (Dec 22, 11:11 AM CT) once these are true:

1. The rest of #105 (copies of the prompt after a resize) is in: the terminal widget (`v0.3-105-termwidget`, then `-termwidget-cmd` and `-bash32` on top) and the live resize on macOS (`v0.3-105-live-resize`). Each needs its review and its test on Josh's machines. Josh wants the cause fixed, not the symptom.
2. `v0.3` is green on GitHub on the final commit, all 8 jobs. If a mac-arm64 job says "not acquired by Runner", re-run the failed jobs.

How to finish:

- `v0.3` is at 8ff4710d: #104, #106 to #109, #111 to #114 and the net/lsp fix for Go 1.27 are in. Its mac-amd64 job failed because one new test hangs on macOS before 27; edd4d447 fixes the test.
- `v0.3-integration-3` (6c182eb2) is the next batch: cron and time zones on older Go versions, that test fix, the macOS buffer crash (`v0.3-105-resize-buffer`) and the command-line half of #105 (`v0.3-105-resize`).
- `v0.3-release-notes` (this branch) holds that batch plus #110 (VoiceOver) and the release notes. The resize lines in [release/v0.3.0-notes.md](release/v0.3.0-notes.md) are drafts: check them against what lands.
- Merge the two open parts of #105 into it, push it to `v0.3` once, wait for green, set the release date in the notes and in CHANGELOG, merge `v0.3` into `main` with `--no-ff`, push, and tag `v0.3.0` (push that one tag, never `--tags`).
- Delete the merged `v0.3-*` branches. `v0.3-105-vt-prompt-test`, `v0.3-105-termwidget-prompt-test` and `v0.3-105-conpty-log` hold tests and logs only; do not merge them as they are.

Real machines: Josh ran the kit on a Mac (macOS 27.3) and a Windows 11 x64 PC on Dec 22, before these fixes. Fedora and Windows arm64 have not run; that moved to 0.4 (Josh). Josh likes the 0.3 s wait before a command-line prompt is drawn again; redrawing during the drag is only an idea (#118).

`main` still has one old bug that goes away with the merge: `storage/kv` `Close` can hang on Windows (Go 1.26, seen once on GitHub's win-386). `v0.3` has the fix.

### 0.4 (`v0.4`)

- `v0.4` is at 8d37dff0 with all of phase 1 (see PLAN.md on that branch). Its GitHub run was cancelled to leave the Mac runners to 0.3: start it again. A bug hunt on phase 1 comes next, then phase 2.
- After the tag, merge `v0.3` forward into `v0.4`.
- Open branches: `v0.4-65-browser-pictures`, `v0.4-appdir-symlink-skip`, `v0.4-mac-widget-e2e`, `v0.4-105-cli-live-redraw` (a probe only, #118).
- The 0.4 smoke kit needs: the whole Fedora run, Windows arm64 (#47), a re-check of the fixed Mac items, answering No to the Windows administrator prompt, VoiceOver, and paste from the real Word and Google Docs.

### Other open items

- The bench job (`.forgejo/workflows/bench.yml`) keeps one baseline per branch (`bench-<branch>-linux-amd64.txt`) on a `bench-data` branch and needs the workflow token to have write access to push it. On the old repos Josh had not granted that yet; check it on radgo. If `bench-data` is gone, the next weekly run starts a new baseline.
- Known gaps noted on the 0.3 issues: DocView pinch, X11 touch.
- Reports still only in the project folder `/mnt/project-files/reviews/` and not in the repo: `deep-hunt-2026-12-18/`, `bug-dive-2026-12-18/`, `bughunt2-2.1-2026-12-19/`, `bughunt3-2.1-2026-12-19/`, `feature-dive-2026-12-18/`, `feature-runthrough-2026-12-18/`, `triage-2.1-2026-12-18/`, `secret-scan-2026-12-20/`. Archive them into `archive/reviews/` at the next handoff.

## 5. Josh's standing rules (full, dated list in DECISIONS.md)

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
- Test the combined merge before pushing.
- **CI has two sides.** Forgejo (`.forgejo/workflows/`, runs as root without CAP_SYS_ADMIN) runs the quick Linux gates on every push: gofmt, build, vet, 386 `-short`, ffi-live, desktop builds, X11, apicompat, govulncheck. Its `-race` jobs run only on a manual dispatch. Forgejo push-mirrors radgo to the public `github.com/radioactivepb/radgo`, where `.github/workflows/ci-desktop.yml` runs on every branch: Linux amd64/arm64 (`-race`) and 386, macOS arm64/Intel, Windows amd64/386/arm64, with the interop tools from `scripts/ci-install-tools.sh`. Read both with `scripts/ci-status.sh <commit>` (needs `RADON_GIT_TOKEN`, and `RADON_GH_TOKEN` or a signed-in `gh`). Never push to GitHub by hand; fix on Forgejo.
- **Every real bug the GitHub CI finds gets a Forgejo issue** (Josh, Dec 20), on a milestone like any other bug. A runner-only test problem gets a test fix or a clearly explained skip.
- **Worker hygiene:** each worker gets its own `git worktree` and its own GOTMPDIR. **Never `git stash`** (a shared stash once broke a branch). Never force-push or rewrite history; push a new branch name instead. Never use a broad `pkill`. Watch disk space.

## 7. Where things live

| Path | What |
|---|---|
| `radlib/`, `radui/` | The code. Their README.md files are the package catalogues ([radlib/README.md](radlib/README.md), [radui/README.md](radui/README.md)). |
| [README.md](README.md), [MIGRATING.md](MIGRATING.md) | What radgo is; how apps move from radlib-go/radui-go v2. |
| [API.md](API.md), `api-breaks.txt` | API style and stability policy; the apicompat allowlist. |
| [CHANGELOG.md](CHANGELOG.md), `release/` | Changes by version; release notes for radgo versions. Old notes are in `release/archive/radlib/` and `release/archive/radui/`. |
| [TASKS.md](TASKS.md), [TEAM.md](TEAM.md), [PROJECT.md](PROJECT.md), [SECURITY.md](SECURITY.md), [SUPPORT.md](SUPPORT.md) | Process and policy files, one set for the module. `team/` has the role skill texts. |
| `LICENSE`, `NOTICE`, `LICENSES/` | MIT; the Hunspell and libhyphen ports are MPL-2.0 per file. |
| `testing/` | The live smoke kit, runners (`testing/runners/README.md`), helpers and `reports/`; older kits and runners in `testing/archive/`. Moved from radlib-go `testing/`. |
| `scripts/`, `.forgejo/`, `.github/` | Repo scripts (`scripts/radgo-rewrite.sh` rewrites old import paths, `scripts/ci-status.sh` reads CI) and CI: Forgejo gates and the GitHub mirror workflow. |
| [docs/issue-map.md](docs/issue-map.md) | Old issue number to radgo issue number, for the issues open at the cutover. |
| `archive/` | Old plans and decision logs (`PLAN-*`, `DECISIONS-*`), old hand-offs (`handoff/radlib/`, `handoff/radui/`) and old reviews (`reviews/radlib/`, `reviews/radui/`). `reviews/radlib/archive-2026-12-18/` holds the 0.2.0 Fable and Opus hunt reports, the 0.3 reviews, worker notes and Josh's 1.3 and 0.2.0 smoke reports; its README.md lists the contents. On `v0.3` there is also the Dec 19 archive (0.3 feature review, Opus bug hunt, parked list), at `archive/reviews/radlib/archive-2026-12-19/`. |

## 8. RadLib and RadUI differences

- **RadLib** has the FFI (`radlib/sys/ffi`), whose 32-bit backends are why 386 must pass, and `radlib/internal/apicompat`, which checks the whole module.
- **RadUI** is still marked experimental on macOS and Windows (see [radui/README.md](radui/README.md)). Its `radui/apps/notes` app and `radui/examples/` are commands, not API. The macOS and Windows backends get the least coverage from bug hunts, so real-machine checks matter most there.
