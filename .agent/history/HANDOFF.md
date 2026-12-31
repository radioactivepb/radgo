> Historical copy of the root `HANDOFF.md`, removed from main on 2026-12-30. Kept for
> background; the current records are one folder up. Links were repointed.

# Hand-off: radgo (RadLib and RadUI)

Written Dec 20, 2026 (US Central) at the radgo cutover; sections 3 and 4 updated Dec 22 for the 0.3.0 and 0.3.1 releases. It replaces the two Dec 19 hand-offs of radlib-go and radui-go, which are kept verbatim in [archive/handoff/radlib/](../../archive/handoff/radlib/) and [archive/handoff/radui/](../../archive/handoff/radui/) (one file per old branch, `main` and `v2.1`). To start you need only this file, the radgo repo and the Forgejo tracker. Nothing depends on an earlier chat, project folder or memory.

Read in this order:
1. This file.
2. [DECISIONS.md](DECISIONS.md): Josh's standing rules first, then every decision, dated.
3. [PLAN.md](PLAN.md): the open work by version.
4. [TEAM.md](TEAM.md): roles.
5. The Forgejo issues and milestones of radon/radgo: the to-do tracker. [docs/issue-map.md](../../docs/issue-map.md) maps old issue numbers to radgo numbers for the 50 issues that were open at the cutover (migrated Dec 20, 2026); closed issues stay in the old trackers.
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
| 2.0.1 | 0.2.1 | `v0.2.1`, the first radgo tag | none any more |
| 2.1.x | 0.3.x | `v0.3.2` | none any more |
| 2.2.x | 0.4.x | `v0.4.3` | none any more |
| none | 0.5.x | `v0.5.3` | none any more |
| none | 0.6.x | `v0.6.3` | none any more |
| none | 0.7.x | `v0.7.3` | none any more |
| none | 1.0.x | `v1.0.0` | none any more |
| none | 1.1.x | `v1.1.1` | none any more |
| none | 1.2.x | `v1.2.0` | `main` |

- **`main` = the 1.2.x line: fixes only.** Fixes go on small `fix/...` branches off `main`, merged with `git merge --no-ff`.
- The integration branches `v0.3` to `v0.7` and `v1.0` ended with their releases. New API for the next minor release comes together on a branch named after it, such as `v1.3`: each piece is made and tested on a branch of its own and merged with `--no-ff`, and `main` is merged into it after each release. Every change keeps the promise in [API.md](../../API.md#compatibility-and-deprecation); `internal/apicompat` checks it against the last tag.
- No long-lived branches but `main` and the one for the next minor release. Delete every short-lived branch on the server as soon as it is merged; storage is low.
- Old tags are kept as `legacy/radlib-go/vX` and `legacy/radui-go/vX`.
- The old GitHub mirror CI work (branches `v2.0.1-ci-tools` in radlib-go and `v2.0.1-ci-all-branches` in radui-go) is ported into radgo's `.github/` and `scripts/`. In radgo it is kept as tags `legacy/radlib-go/branch/v2.0.1-ci-tools` and `legacy/radui-go/branch/v2.0.1-ci-all-branches`; the old repos still have the branches.
- A cleaned copy of radgo is pushed to the public GitHub repo radioactivepb/radgo by `.forgejo/workflows/mirror.yml` (every push, and hourly; by hand with `scripts/mirror-github.sh` when the Forgejo queue is long). Private details and one author address are replaced in the whole history, so hashes there differ; `scripts/ci-status.sh` matches runs by the `Mirrored-from:` line. Never turn Forgejo's own push mirror on again: it sends the original history. `.github/workflows/ci-desktop.yml` runs there on every branch: Linux, macOS and Windows. The account is on the Free plan (20 jobs at once, 5 macOS), so pushes to work branches skip linux-arm64 and linux-386; `main` and `v0.5` run everything. Read results with `scripts/ci-status.sh <commit>` (needs RADON_GH_TOKEN).
- Tags and releases only on Josh's explicit yes. The old libraries' 1.x is over, with no support.
- Milestones map the same way: v2.0.1 = v0.2.1, v2.1.0 = v0.3.0, v2.2.0 = v0.4.0. radgo issue numbers are new; old references such as "radlib #570" or "radui #334" mean the old repos.
- The README promise text stays as written (Josh, Dec 20); radgo 1.0 will carry the same promise.

## 4. Where things stand

### 0.2.x (ended)

- v0.2.1 was released Dec 20, 2026, the first radgo tag. Fixes made after it are in 0.3.0; there is no 0.2.2.
- Never confirmed on real machines, so their issues stay open in the old trackers: radlib #563 #564, radui #322 #324 #326. The issue comments hold Josh's steps.

### 0.3.x (ended)

- **v0.3.0 released Dec 22, 2026** with Josh's yes (Dec 22, 11:11 AM CT). Notes: [release/v0.3.0-notes.md](../../release/v0.3.0-notes.md).
- Josh ran the smoke kit on a Mac (macOS 27.3) and a Windows 11 x64 PC on Dec 22, before the last fixes. Fedora, Windows arm64 and a second look at the fixed Mac items moved to 0.4 (Josh). Terminal and dock drags passed on the final code on Fedora, the Mac and the Windows PC; #151 lists what the resize work leaves.
- Josh likes the 0.3 s wait before a command-line prompt is drawn again. Redrawing during the drag is only an idea (#118).
- **v0.3.1 released Dec 23, 2026** with Josh's yes (Dec 22, 9:17 PM and 9:46 PM CT). Notes: [release/v0.3.1-notes.md](../../release/v0.3.1-notes.md). Josh approved the text on all three systems beside native text; the final code was checked on the same machines by script.
- **v0.3.2 released Dec 23, 2026** with Josh's yes (Dec 23, 7:58 AM CT). Notes: [release/v0.3.2-notes.md](../../release/v0.3.2-notes.md). The rest of #158 (a tall line typed key by key in bash 5.3 leaves no copies; what stays open is in #151) and #186 (Windows: a running program follows a change of dark mode, accent colour or text size).

### 0.4.x (ended)

- **v0.4.0 released Dec 23, 2026** with Josh's yes (Dec 23, 10:34 AM CT).
- **v0.4.3 released Dec 24, 2026** with Josh's yes. Notes: [release/v0.4.3-notes.md](../../release/v0.4.3-notes.md). Windows shown again on Wayland (#319), and fonts that stayed in memory after a change of theme (#329).
- **v0.4.2 released Dec 24, 2026** with Josh's yes (Dec 23, 9:42 PM CT). Notes: [release/v0.4.2-notes.md](../../release/v0.4.2-notes.md). A terminal fix that RadTerm needs (#274), the tray click in Plasma 5 for the account switcher (#297), a Windows security fix (#291).
- **v0.4.1 released Dec 23, 2026** with Josh's yes (Dec 23, 1:54 PM CT; at 3:56 PM he added the RadTerm issues #250 to #255, and at 8:30 PM #258). Notes: [release/v0.4.1-notes.md](../../release/v0.4.1-notes.md). Fixes from trying 0.4.0 on a real Mac and a Windows PC, fixes that RadTerm needs, and white text on deeper colours for coloured labels, which Josh saw before the merge.

- Release notes: [release/v0.4.0-notes.md](../../release/v0.4.0-notes.md); their "Untested on real machines" lists what nobody has tried by hand. Josh approved the text on Linux and Windows and the colours on macOS by eye. A Mac and a Windows 11 x64 laptop ran the tests of the 0.4 features.
- The release review (Dec 23) found no blockers; its small leftovers are #222, #223 and #224.
- Moved to 0.5: #37, #160, #185, #209, #212, #214, #216, #217, #218, #222 to #224, #227 (San Francisco as the UI font on macOS), #230 to #233.
- Not merged on purpose: `v0.4-160-prompt-lt`, `v0.4-7-win-diag` (diagnosis only), `v0.4-105-cli-live-redraw` (a probe, #118).

### 0.5.x (ended with 0.6.0)

- **v0.5.1 released Dec 24, 2026** with Josh's yes (9:41 AM CT: "Yes, release it when it's green"). Notes: [release/v0.5.1-notes.md](../../release/v0.5.1-notes.md).
- **v0.5.2 released Dec 24, 2026** with Josh's yes (7:44 PM CT: "go ahead with release when green"). Notes: [release/v0.5.2-notes.md](../../release/v0.5.2-notes.md).
- **v0.5.3 released Dec 25, 2026** with Josh's yes (Dec 24, 10:33 PM CT: "release 0.5.3 when green"). Notes: [release/v0.5.3-notes.md](../../release/v0.5.3-notes.md).
- **v0.5.0 released Dec 24, 2026** with Josh's yes (Dec 23, 11:34 PM CT; Dec 24, 8:12 AM CT: "prioritize 0.5 release asap"). Notes: [release/v0.5.0-notes.md](../../release/v0.5.0-notes.md); their "Untested on real machines" lists what nobody has tried by hand.
- The GPU renderer is on Linux only and an app turns it on. Josh saw the samples with it on his desktop: no difference. How it works: `radui/gfx/gpu/DESIGN.md`.
- The release review found nothing that blocks; its small leftovers are #344.

### 0.6.x (`main`)

- **v0.6.0 released Dec 25, 2026** with Josh's yes (Dec 24, 10:34 PM CT: "same with 0.6.0", after "release 0.5.3 when green"). Notes: [release/v0.6.0-notes.md](../../release/v0.6.0-notes.md); they list what was tried on real machines and the known limits.
- **v0.6.1 released Dec 25, 2026** with Josh's yes (Dec 24, 11:49 PM CT: "0.6.0 can be released when ci is green. same goes for 0.6.1"). Fixes only: [release/v0.6.1-notes.md](../../release/v0.6.1-notes.md).
- **v0.6.2 released Dec 25, 2026** with Josh's yes (Dec 25, 1:28 AM CT: "express permission to do releases if ci is green"). Fixes only: [release/v0.6.2-notes.md](../../release/v0.6.2-notes.md).
- **v0.6.3 released Dec 25, 2026** with the same yes. A security audit's fixes and others, no new API: [release/v0.6.3-notes.md](../../release/v0.6.3-notes.md).
- **v0.7.0 released Dec 25, 2026** with Josh's yes of 1:28 AM CT for releases with a green CI. The last breaking changes before 1.0: [release/v0.7.0-notes.md](../../release/v0.7.0-notes.md), and what to write instead in the [upgrade guide](../../docs/upgrading-from-0.2.1.md#07).
- **v0.7.1 released Dec 25, 2026** with the same yes. Fixes only: [release/v0.7.1-notes.md](../../release/v0.7.1-notes.md). Josh, Dec 25: 0.7.x is in effect the prerelease of 1.0 until he says so; changes of the API go to the branch `v1.0`.
- **v0.7.2 and v0.7.3 released Dec 25, 2026** with Josh's yes (Dec 25, 7:05 PM CT: "Release everything and anything when you're satisfied and they pass ci"). Fixes only: [release/v0.7.2-notes.md](../../release/v0.7.2-notes.md), [release/v0.7.3-notes.md](../../release/v0.7.3-notes.md).
- **v1.0.0 released Dec 26, 2026** with the same yes: [release/v1.0.0-notes.md](../../release/v1.0.0-notes.md).
- **v1.1.0 released Dec 26, 2026** with the same yes. Josh, Dec 26, 2:31 PM CT: "just make this one big 1.1 release", so 1.0.1 and 1.0.2 were never tagged; their fixes are in it. [release/v1.1.0-notes.md](../../release/v1.1.0-notes.md).
- **v1.1.1 released Dec 26, 2026** with the same yes. Fixes only: [release/v1.1.1-notes.md](../../release/v1.1.1-notes.md).
- **v1.2.0** has Josh's yes of Dec 26, 6:41 PM CT: "ci green, release, let em know". What it takes: "all fixes, bugs, and smaller features, everything needed by imminent releases of our projects"; the rest is for 1.3. Bugs reported after it go into 1.2.x. [release/v1.2.0-notes.md](../../release/v1.2.0-notes.md).
- The release review (Fable 5.2) found small things only, all settled before the tag; what waits is in issues #501, #503, #504, #507, #523 and #529.
- Nothing that changes how text or controls look merges before Josh has seen it.

### Other open items

- The bench job (`.forgejo/workflows/bench.yml`) keeps one baseline per branch (`bench-<branch>-linux-amd64.txt`) on a `bench-data` branch and needs the workflow token to have write access to push it. On the old repos Josh had not granted that yet; check it on radgo. If `bench-data` is gone, the next weekly run starts a new baseline.
- Known gaps noted on the 0.3 issues: DocView pinch, X11 touch.
- Reports still only in the project folder `/mnt/project-files/reviews/` and not in the repo: `deep-hunt-2026-12-18/`, `bug-dive-2026-12-18/`, `bughunt2-2.1-2026-12-19/`, `bughunt3-2.1-2026-12-19/`, `feature-dive-2026-12-18/`, `feature-runthrough-2026-12-18/`, `triage-2.1-2026-12-18/`, `secret-scan-2026-12-20/`. Archive them into `archive/reviews/` at the next handoff.

## 5. Josh's standing rules (full, dated list in DECISIONS.md)

**Process**
- Tags and releases only on Josh's explicit yes.
- Reviewed, gate-passing merges to `main` (fixes) and the next minor release's branch are the lead's call.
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

## 6. Gates (before any push to `main` or the next minor release's branch)

Run from the repo root; everything is one module.
- `gofmt -l .` prints nothing. `CGO_ENABLED=0 go build ./...` and `go vet ./...` pass.
- `go test -short ./...` passes. `CGO_ENABLED=1 go test -race` passes on touched packages. `GOARCH=386 go test -short` passes on touched packages. The RadUI widget race run takes about 7 minutes, so use `-timeout 30m`.
- **apicompat:** `go run ./radlib/internal/apicompat -only-breaks` from the root covers RadLib and RadUI together. The allowlist is the root `api-breaks.txt`. A new name of a Stable package needs an `Experimental:` mark or a line in the root `api-new.txt`. At each release tag, delete the lines of both files that the tag ships.
- After a change to `radlib/image/gfx`, run `go generate ./radui/gfx/`: a stale `radui/gfx/alias.go` fails CI. There is no re-pin step any more: RadUI always builds against the RadLib in the same tree.
- Test the combined merge before pushing.
- **CI has two sides.** Forgejo (`.forgejo/workflows/`, runs as root without CAP_SYS_ADMIN) runs the quick Linux gates on every push: gofmt, build, vet, 386 `-short`, ffi-live, desktop builds, X11, apicompat, govulncheck. Its `-race` jobs run only on a manual dispatch. `mirror.yml` pushes a cleaned copy of radgo to the public `github.com/radioactivepb/radgo`, where `.github/workflows/ci-desktop.yml` runs on every branch: Linux amd64/arm64 (`-race`) and 386, macOS arm64 (Intel Macs are only compiled, by Forgejo), Windows amd64/386/arm64, with the interop tools from `scripts/ci-install-tools.sh`. Read both with `scripts/ci-status.sh <commit>` (needs `RADON_GIT_TOKEN`, and `RADON_GH_TOKEN` or a signed-in `gh`). Never push to GitHub by hand; fix on Forgejo.
- **Every real bug the GitHub CI finds gets a Forgejo issue** (Josh, Dec 20), on a milestone like any other bug. A runner-only test problem gets a test fix or a clearly explained skip.
- **Worker hygiene:** each worker gets its own `git worktree` and its own GOTMPDIR. **Never `git stash`** (a shared stash once broke a branch). Never force-push or rewrite history; push a new branch name instead. Never use a broad `pkill`. Watch disk space.

## 7. Where things live

| Path | What |
|---|---|
| `radlib/`, `radui/` | The code. Their README.md files are the package catalogues ([radlib/README.md](../../radlib/README.md), [radui/README.md](../../radui/README.md)). |
| [README.md](../../README.md), [MIGRATING.md](../../MIGRATING.md) | What radgo is; how apps move from radlib-go/radui-go v2. |
| [API.md](../../API.md), `api-breaks.txt`, `api-new.txt` | API style and stability policy; the apicompat allowlist and accepted new names. |
| [CHANGELOG.md](../../CHANGELOG.md), `release/` | Changes by version; release notes for radgo versions. Old notes are in `release/archive/radlib/` and `release/archive/radui/`. |
| [TASKS.md](https://git.radon.win/radon/radgo/src/commit/178184cbaa3cf941f4b0b0d2173509863230eebd/TASKS.md), [TEAM.md](TEAM.md), [PROJECT.md](../../PROJECT.md), [SECURITY.md](../../SECURITY.md), [SUPPORT.md](../../SUPPORT.md) | Process and policy files, one set for the module. `team/` has the role skill texts. |
| `LICENSE`, `NOTICE`, `LICENSES/` | MIT; the Hunspell and libhyphen ports are MPL-2.0 per file. |
| `testing/` | The live smoke kit, runners (`testing/runners/README.md`), helpers and `reports/`; older kits and runners in `testing/archive/`. Moved from radlib-go `testing/`. |
| `scripts/`, `.forgejo/`, `.github/` | Repo scripts (`scripts/radgo-rewrite.sh` rewrites old import paths, `scripts/ci-status.sh` reads CI) and CI: Forgejo gates and the GitHub mirror workflow. |
| [docs/issue-map.md](../../docs/issue-map.md) | Old issue number to radgo issue number, for the issues open at the cutover. |
| `archive/` | Old plans and decision logs (`PLAN-*`, `DECISIONS-*`), old hand-offs (`handoff/radlib/`, `handoff/radui/`) and old reviews (`reviews/radlib/`, `reviews/radui/`). `reviews/radlib/archive-2026-12-18/` holds the 0.2.0 Fable and Opus hunt reports, the 0.3 reviews, worker notes and Josh's 1.3 and 0.2.0 smoke reports; its README.md lists the contents. On `v0.3` there is also the Dec 19 archive (0.3 feature review, Opus bug hunt, parked list), at `archive/reviews/radlib/archive-2026-12-19/`. |

## 8. RadLib and RadUI differences

- **RadLib** has the FFI (`radlib/sys/ffi`), whose 32-bit backends are why 386 must pass, and `radlib/internal/apicompat`, which checks the whole module.
- **RadUI** is still marked experimental on macOS and Windows (see [radui/README.md](../../radui/README.md)). Its `radui/apps/notes` app and `radui/examples/` are commands, not API. The macOS and Windows backends get the least coverage from bug hunts, so real-machine checks matter most there.
