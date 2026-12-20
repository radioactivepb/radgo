# Hand-off: radlib-go and radui-go

Both repos carry the same file. It holds a short "Start here", the work that stopped mid-way, and how to get access. Standing rules and decisions are in DECISIONS.md, roles in TEAM.md. To-do items live in Forgejo issues and milestones, not in markdown.

## STATE (Dec 15, 2026, ~12:30 PM CT) — read this first

**1.3.0 is ready for Josh's smoke run.** Release review done (Opus high, radlib `reviews/release-review-1.3.0.md`): **Ready**, after its text fixes were applied and merged today. apicompat: radlib 0 changes; radui 3 compatible additions (a11y.TextLine.XStart, CodeEditor.Find, CodeEditor.ReplaceAll). Gates green on both mains: gofmt, vet, builds for linux/windows/darwin amd64+arm64 and linux/windows 386, `go test -short`, -race on packages changed since v1.2.0. Forgejo CI green on radlib dfc1e41 / radui 353b755 (later commits are docs only).
- Smoke kit (`testing/v1.3.0-smoke-tests.md` + runners) re-pinned to radlib 3832f2f1 / radui 46b8e594; nothing in flight.
- Josh, Dec 15 ~11:20 AM CT: radlib #51 #15 off v1.3.0 (no milestone); radui #157 second half goes to 2.0: fixed on radui v2 abe129b (libwayland-style delete_id), issue closed on v2.0.0. Open v1.3.0 issues: radlib #185 #50 #49; radui #109 #94 #85 #81 #61 (all real-machine checks in the kit).

**Next:** Josh runs the kit on Mac, Windows 11 ARM, Fedora KDE → fix findings (Opus medium, reviewed) → tag on Josh's yes: radlib v1.3.0 (fill final sha + gates into release/v1.3.0-notes.md, date in CHANGELOG), release page via Forgejo API; then radui `go get git.radon.win/radon/radlib-go@v1.3.0 && go mod tidy`, gates, update notes line 3 (pin), tag radui v1.3.0 + release page → merge main into v2 both repos → 2.0 testing (re-pin `testing/v2.0.0-pre-merge-tests.md` to v2 heads first: radlib v2 4bf4b58, radui v2 abe129b at time of writing).

## STATE (Dec 15, 2026, ~10:20 AM CT) — superseded by the section above

**Where we are:** unchanged plan: the next step is **Josh runs the 1.3.0 smoke kit** (radlib `testing/v1.3.0-smoke-tests.md`; run blocks check out radlib origin/main). Nothing is in flight; no branch is half-done. Lead stopped on Josh's ~10:45 AM CT wind-down (tokens tight).

**Done this session (Dec 15 morning, lead on Opus):**
- radlib **#328** (high): LZMA encoder `btStep` had the zstd #299 tree-graft flaw (corrupt or silently wrong streams at a buffer refill, levels 2-9). Fixed 4247298, merged to main 0c7a294 (vet + `go test -short ./compress/... ./archive/...` green, 386 -short, -race on new tests), issue closed. LZMA2 with a small buffer not covered by the test (same match finder).
- 1.3.0 release notes + CHANGELOG `v1.3.0 (unreleased)` drafted and merged in both repos (radlib main dfc1e41, radui main eab4146). Drafted by Sonnet from commits/summaries, not a full review: the release review (Opus high) must check them, esp. radui #147/#148 wording and the TextLine.XStart "unkeyed literals" behavior note. radlib adds no exported API (apicompat clean); the minor bump comes from radui's new API. Fill in date, tag shas and gates at tag time.
- radlib `testing/v2.0.0-pre-merge-tests.md`: old "Optional, for 1.2.1" CodeEditor section removed, shas set to radlib v2 e6bcef7c / radui v2 610b7c6. **Re-pin again before Josh uses it** (radlib v2 is now 4bf4b58; radui v2 pins radlib v2 c0732a80).
- radlib main merged into v2 (4bf4b58, build + compress tests green). radui main not merged into v2 (docs-only change since the last merge).
- `testing/runners/run-smoke.ps1` parse-checked with PowerShell 7.5 on Linux: 0 parse errors, file is ASCII-only, no PS7-only operators (&&, ||, ??, ?.) found, so it should also parse in Windows PowerShell 5.1 (not run there).

**Josh, Dec 15 11:18 AM CT:** radlib #51 and #15 (DWG calibration, lineweights) moved off v1.3.0 (no milestone). radui #157 open question sent to Josh.

**Next (in order):** Josh's 1.3.0 smoke run → fix findings (Opus medium, reviewed) → release review (Opus high, include the notes) + QA/security sign-off → tag plan on Josh's yes (radlib v1.3.0, then radui re-pinned to it, then radui v1.3.0) → 2.0 testing (re-pin the pre-merge list first).

## STATE (Dec 15, 2026, ~3:50 AM CT) — superseded by the section above

**Where we are:** v1.2.0 released in both repos. Bug hunts 3 and 4 are fully fixed on main. Next release is **1.3.0** (new API = minor bump; milestones are named v1.3.0). Everything below is merged and pushed; no branch is half-done.

**Heads:** radlib main 5c29be02+ (code = 0215e9f6; 5c29be02 adds the 1.3.0 smoke kit), v2 c0732a80. radui main 353b755b (pins radlib main 0215e9f6), v2 a6af3b93 (pins radlib/v2 c0732a80). main has been merged into v2 in both repos after hunt 4.

**Done Dec 15 (this lead):** radui hunt-4 #168 #172-#178 merged (bbdb3f5; reviewer restored an RTL wavy-mark order step, c18c7a0). radlib hunt-4 #299-#327 all fixed, reviewed (Opus) and merged (5a9fee8c, 0215e9f6); all 29 issues closed with the merge sha. Smoke kit renamed 1.3.0, wording review (reviews/smoke-1.2.1-wording-review.md) applied, re-pinned, merged to radlib main: `testing/v1.3.0-smoke-tests.md` + `testing/runners/`, work dir ~/radtest-1.3.0.

**Next (in order):**
1. **Josh runs the 1.3.0 smoke kit** on his three machines (Mac, Windows 11 ARM, Fedora KDE Wayland). Copy-paste blocks are in "How to run it" at the top of `testing/v1.3.0-smoke-tests.md` (they check out radlib origin/main). He sends back `~/radtest-1.3.0/smoke-report-<os>-<date>.md`.
2. Fix what he finds (Opus medium, reviewed before merge), re-pin the kit if he must rerun items.
3. Release review (Opus high) + QA/security sign-off, then a tag plan for **Josh's yes**: radlib v1.3.0 first, then radui go.mod re-pinned to radlib v1.3.0, then radui v1.3.0. Release pages via Forgejo API (POST .../releases). Release notes: `release/` + CHANGELOG.md (add 1.3.0 entries: hunt 3 + hunt 4 + #115 CodeEditor big files incl. CodeEditor.Find/ReplaceAll, a11y.TextLine.XStart).
4. Then 2.0 testing: radui `release/v2.0.0-notes.md` reviewed and merged on v2 (refresh its pin/sha before tagging); #298 v2 READMEs fixed (radlib v2 e6bcef7c, radui v2 610b7c6); `testing/v2.0.0-pre-merge-tests.md` (still uses ~/radtest-1.2.1 paths; rename and re-pin to v2 heads first).

**Known loose ends:** smoke kit's `run-smoke.ps1` has never been parse-checked (no pwsh in the cloud); wording-review item 13 (automate F2 dbus-monitor question, M9/W13 overlap) not done; F14 menu path "Startup and Shutdown > Autostart" is from KDE knowledge, not code; the Dec 14 -> new ID table in the kit is inferred. radui #157 partly fixed (delete_id design question). The LZMA `btStep` may share zstd #299's flaw (unchecked). v2 got the hunt-4 fixes only via the main merge. radui #178 test is Windows-only (W17 in the kit). Open branches (Dec 15 cleanup): only radui desk/* (unmerged Windows UIA/DnD/IME/popups work for #49-#52, ~340+ commits behind main, waits on Josh's Windows testing). Closed as done/duplicate: radlib #228 #96 #298, radui #54 #18 #47.

**Rules (all in DECISIONS.md):** tags only on Josh's yes; reviewed + gate-passing merges are the lead's call; Opus medium default, Sonnet clear tasks, Haiku simple docs, Opus high release reviews, NO Fable; tokens are tight, use the fewest workers; times in US Central; plain concrete test steps, instructions in cyan.

## STATE AT WIND-DOWN (Dec 15, 2026, ~2:30 AM CT) — superseded by the section above

**Step 0 on resume (Josh, Dec 15 2:31-2:33 AM CT):** (a) The 9 proposed DECISIONS lines are approved and now in DECISIONS.md ("Decisions of 2026-12-15": radlib lines here, radui lines in radui-go). (b) Releases that add new API are minor bumps: the next release is **1.3.0**, not 1.2.1 (also in DECISIONS.md). Relabel: milestones renamed v1.2.1 -> v1.3.0 (done Dec 15 2:35 AM CT); rename the smoke kit (v1.2.1-smoke-tests.md, ~/radtest-1.2.1, branch test/v1.2.1-smoke) and any notes to 1.3.0. Fixes already on main stay as they are. Read "1.2.1" below as "1.3.0".

**Remaining plan (in order):** rename smoke kit to 1.3.0 → review + merge radui `fix/b4-radui` → radlib hunt-4 fixes #299-#327 (split by area, review, merge, merge main into v2) → finish the smoke kit (apply reviews/smoke-1.2.1-wording-review.md, add #178 and hunt-4 real-machine items, re-pin, second plain-wording read, merge) → full HANDOFF.md rewrite for a fresh team → internal handoff → idle until Josh says go. Then: Josh runs the 1.3.0 smoke tests → fix findings → release review (Opus high) + QA/security sign-off → 1.3.0 tag on Josh's yes (radlib first, radui re-pinned) → 2.0 testing.

**Where things live (new folders, Dec 15):** `reviews/` in each repo holds what used to be only in the project's shared files. radlib-go: `reviews/bughunt3/` and `reviews/bughunt4/` (per-area reports NN-*.md, SUMMARY.md, FIX-BRIEF.md = the worker brief for fixing hunt issues, repro-tests/ and findings/), `reviews/smoke-1.2.1-wording-review.md` (fixes to apply to the smoke kit), `reviews/decisions-proposals-2026-12-15.md` (the approved lines, now in DECISIONS.md). radui-go: `reviews/bughunt3/` (radui-*.md area reports, radui-repro-tests/) and `reviews/bughunt4/`. Repro tests are renamed `*.go.txt` so they don't build; to run one, copy it into the matching package directory and drop the `.txt`. Testing kit: radlib-go `testing/` (1.2.0 list and runners on main; 1.3.0 kit on branch test/v1.2.1-smoke). Release notes: `release/` and CHANGELOG.md in each repo.

Lead stopped on Josh's "almost out of tokens". Nothing is half-merged; every in-flight item is on a pushed branch.

**Released:** v1.2.0 in both repos (Josh's yes, Dec 14 11:45 PM CT; a rollback point, shipped without the smoke rerun). radlib v1.2.0 = da5a2069, radui v1.2.0 = db7714a6 (go.mod pins radlib v1.2.0). Release pages and CHANGELOG.md exist. v1.2.0 milestones closed; open real-machine items moved to v1.2.1.

**Heads now:** radlib main 99260141, radui main 812973c (pins radlib main 99260141 pseudo-version until radlib v1.2.1 is tagged). v2: radlib ccbe51ad, radui 0ac630c1 (main merged in; radui v2 pins radlib v2 ccbe51ad).

**Done since v1.2.0 (on main, reviewed, gates green on the combined tree):** bug hunt 3 (radlib #229-#296 all closed; radui #137-#170 closed except #157 partly fixed, design question on delete_id), #115 CodeEditor big files (both branches + radlib fix/115-buffer), #152, #168 fix pending (see below). Merged branches deleted.

**In flight (pushed, NOT merged):**
1. radui `fix/b4-radui` @ 0db0ab1: hunt-4 #172-#178 plus #168. Gates passed by the author (Opus). Next: engineer-reviewer (Opus medium), then merge with gates on the combined tree, close issues. #178's test only compiles for Windows: add to the Windows smoke list (`go test -count=1 -run "CreatingPerWindow|TwoAppsCreate" ./window`, expect ok, no skip).
2. radlib hunt 4: #299-#327 (29 issues, on v1.2.1) NOT started. Summary: project file reviews/bughunt4-radlib/SUMMARY.md (repro tests there). Split by area like hunt 3 (brief: reviews/bughunt3-radlib/FIX-BRIEF.md: own worktree, never git stash, check v2/other branches first, one commit per issue, gates, comment sha). Then review, merge, close, merge main into v2.
3. radlib `test/v1.2.1-smoke` @ 5fa6bfe1: the 1.2.1 smoke kit (testing/v1.2.1-smoke-tests.md, runners updated in place for 1.2.1, work dir ~/radtest-1.2.1). Covers every open needs-josh item plus fixes verified only by reading. A plain-wording review found ~60 problems: project file reviews/smoke-1.2.1-wording-review.md. Next: apply those fixes, add hunt-4 items that need a real machine (#178 above), re-pin to final mains, separate non-developer read again, then merge (test kit, review first). Then give Josh one copy-paste command per machine.

**Waiting on Josh:** (a) 9 proposed DECISIONS.md lines (project file reviews/decisions-proposals-2026-12-15.md) plus hunt-4 ones in the fix/b4-radui handoff (#173, #175, #177); (b) 1.2.1 adds new API (CodeEditor.Find/ReplaceAll, a11y.TextLine.XStart): ship as 1.2.1 (exception) or 1.3.0? Keep 1.2.1 until he answers; don't tag.

**Josh's rules added Dec 14-15 (CT):** fixes merge to main once they pass review and gates (11:36 PM, "if they pass review, then merge to main"; reviews stay). Before fixing a bug-hunt issue, check whether it's already fixed on another branch (11:33 PM). Models (11:43 PM): Opus medium for most work, Sonnet for clear well-defined tasks, Haiku for simple docs, Opus high for release reviews, NO Fable at all. Smoke kit must cover everything that needs his attention, automate as much as possible so he only looks, and have its wording reviewed (11:41 PM). End state he wants: he runs the 1.2.1 smoke tests, the team fixes what they find, 1.2.1 is ready to release on his yes, then 2.0 testing starts. Planned after that: an internal handoff, then idle until he says go.

**Remaining order:** finish 1-3 above → Josh runs 1.2.1 smoke → fix findings → release review (Opus high) + QA/security sign-off → 1.2.1 tag plan for Josh's yes (radlib first, then radui re-pinned to radlib v1.2.1) → 2.0 (radui release/v2.0.0-notes.md draft is on branch docs/v2-notes, unreviewed; issue #298 v2 READMEs show v1 paths; then testing/v2.0.0-pre-merge-tests.md).

**Other open branches:** radui desk/* (Windows work waiting on Josh's Windows tests), docs/122-*, docs/v2-notes; radlib docs/224-*. Git: force-push and branch rewrites are blocked by auto mode; push new branch names instead.

## FULL HANDOFF TO NEW TEAM (Dec 14, 2026, ~10:30 PM CT; partly superseded by the section above)

This section is complete on its own. The new team cannot see the old project's shared files or memory, so everything needed is here and in `testing/` (radlib-go repo).

### Repos, access, branches
- Repos: https://git.radon.win/radon/radlib-go and https://git.radon.win/radon/radui-go (Forgejo). Owner: Josh (`radon`).
- Access: Josh provides a token in env var `RADON_GIT_TOKEN`. Use a git credential helper that reads it. Never put the token in a URL, a log or a commit. Forgejo API base: `https://git.radon.win/api/v1/repos/radon/<repo>`, header `Authorization: token $RADON_GIT_TOKEN`.
- Cloud sandboxes must allow host git.radon.win. Go modules come through `GOPROXY=https://proxy.golang.org,direct` with `GOPRIVATE=git.radon.win`. The toolchain is go1.26.12.
- Heads at handoff:
  - radlib: main 8829a367, v2 22029d60.
  - radui: main 09ba441 (go.mod pins radlib 3bca2a7), v2 77ea005 (pins radlib/v2 22029d6).
- `main` ships 1.x. `v2` is a long-lived branch with module paths `.../radlib-go/v2` and `.../radui-go/v2`. After each 1.x batch, merge main into v2, then rewrite imports with:
  - `perl -pi -e 's#git\.radon\.win/radon/radlib-go(?!/v2)(?=[/\]"` ]|$)#git.radon.win/radon/radlib-go/v2#g'` on the changed .go files.
  - Do the same for radui-go.
- After any radlib v2 change, re-pin radui v2: `GOPRIVATE=git.radon.win GOFLAGS=-mod=mod go get git.radon.win/radon/radlib-go/v2@<sha> && go mod tidy`, then `go generate ./...` in `gfx/`, because `gfx/alias.go` is generated and a stale one fails CI.
- Branches still open:
  - radlib: `fix/115-buffer` (approved, for 1.2.1), and the `docs/224-*` branches.
  - radui:
    - `feat/115-editor-big-files` (approved, for 1.2.1) and `feat/115-big-files-2` (CHANGES REQUESTED, see below).
    - `desk/*` (Windows work waiting on Josh's Windows tests).
    - `docs/122-*`.
    - `v2-104-coinit`, which has no commits and can be deleted.

### Gates (run before any push to main or v2)
- `CGO_ENABLED=0 go build ./...` and `go vet ./...`.
- `go test -short ./...`.
- `CGO_ENABLED=1 go test -race` on touched packages (race needs cgo).
- `GOARCH=386 go test -short` on touched packages.
- apicompat:
  - radlib: `go run ./internal/apicompat -only-breaks` must show 0 failing.
  - radui: run it from a radlib checkout of the matching branch with `-dir <radui>`.
- Always run the suite on the COMBINED merge before pushing.
- CI is in `.forgejo/workflows/ci.yml`.
  - The runner is root without CAP_SYS_ADMIN, so tests needing mount namespaces must skip.
  - Cancel a run with POST `.../actions/runs/{API run id}/cancel`. Use the API id, not the web run number.
- Docs-only changes don't need CI reruns.
- The radui widget race run takes about 6-7 minutes. Use `-timeout 30m`.

### Josh's standing rules (all leads, all workers)
- **Process**
  - Tags and releases happen only on Josh's explicit yes. Reviewed, gate-passing merges are the lead's call.
  - Forgejo issues and milestones are THE tracker. Keep them current so Josh can check without asking. Issues are bugs and fixes; other teams file theirs there too. Milestones are releases.
  - Ideas go only under the `idea` label, never on a release milestone.
  - Delete every branch on git.radon.win as soon as it is merged, because server storage is low.
- **Scope**
  - FEATURE FREEZE: finish 1.2, 1.2.1 and 2.0 only, plus bug fixes.
  - The 2.0 API break list is LOCKED (see v2 `api-breaks.txt` and the radlib v2 `release/v2.0.0-notes.md`). No new breaking changes; new 2.0 API must be additive.
  - App projects (RadTerm, gurl, radlux, radlink) contribute library code only by opening PRs. We never pull code from app repos. For a fold-in PR, we rework it on a `v2-<pr>-<slug>` side branch and merge it into v2 only.
  - Desktop only until 2.0. 32-bit builds must pass, because FFI needs them.
- **Models and efficiency**
  - Efficiency first. Run independent work in parallel.
  - Use the cheapest model that fits: Haiku or Sonnet for mechanical work, docs and small reviews; Opus for hard work.
  - No Fable unless you are about to release AND it is absolutely needed.
  - Hand off at about 350K tokens of context.
- **Testing**
  - Smoke tests only for 1.x. A thorough bug hunt comes before 2.0.
  - Josh tests only on his own machines: a MacBook Air (Apple silicon, zsh), Windows 11 ARM (PowerShell) and Fedora 45 KDE Plasma Wayland x86-64. Don't ask him to test others.
  - X11 is permanently untested on real machines (Xvfb only).
  - Behaviour not run on a real machine is marked "untested" in release notes.
  - **Manual test steps must be plain and concrete:** exact clicks, then "You should see", then "It's a FAIL if". No jargon, no vague words. Josh pushed back hard on vague steps on Dec 14. The runner prints instructions in cyan.
- **Communication:** show all times in US Central. Lead with what needs Josh, keep it short, and don't praise.

### Where things stand
- **1.2.0:** content is complete on both mains and the release notes are in `release/v1.2.0-notes.md`. It is waiting on Josh's smoke tests.
  - Mac run on Dec 14 (`testing/reports/mac-smoke-2026-12-14.md`). Fixes merged since then:
    - M1: test used the wrong redo key on Mac.
    - M9: the test wrote case variants into a case-insensitive temp dir. This was not a library bug.
    - M5 (#61): Japanese input source not restored after the password field. Restore order fixed, but untested on a Mac.
  - M7 (#81): no password leak was found. The emoji picker is blocked in password fields by macOS design. Why the picker is unreliable in normal fields is unknown, so a `RADUI_COCOA_DEBUG` "dropped N calls" log line was added.
  - **To do before Josh reruns:** the M7 step in `testing/v1.2.0-smoke-tests.md` and in `run-smoke.sh` (about line 324) is still the impossible "picker in password field shows chars hidden" check. Replace it with:
    1. `RADUI_E2E=1 RADUI_COCOA_DEBUG=1 go test -count=1 -v -run TestCocoaPasswordE2E ./window 2>&1 | grep 'radui ime'`. Expect a line ending in `<1 chars hidden in password field>`.
    2. A manual check: the picker types nothing in the password field, and puts an emoji in a normal field 5 out of 5 times. If it fails, send the `dropped` log lines.
  - **Then:** Josh reruns M1, M5, M6, M7, M9 and the gallery items G2 and G3 on the Mac, with `bash run-smoke.sh --only M1,M5,M6,M7,M9,MG2,MG3`. He runs the Windows and Fedora lists too.
- **Next:** fix what he finds, then present a tag plan to Josh: radlib v1.2.0 first, then re-pin radui go.mod to radlib v1.2.0 and tag radui v1.2.0. Create release pages with the Forgejo API (POST `.../releases`).
- **Open on the v1.2.0 milestones, all waiting on Josh's machines:**
  - radlib #185 #50 #49 #51 #15; #51 and #15 can move off.
  - radui #94 #61 #81 #109 #85.
- **1.2.1 (after the 1.2.0 tag):** #115 is CodeEditor big files.
  - Merge order: radlib `fix/115-buffer`, then radui `feat/115-editor-big-files`, then `feat/115-big-files-2`.
  - `feat/115-big-files-2` needs fixes first (review: `reviews` notes in its PLAN entry):
    - A long-line a11y clip that breaks AT-SPI line reading. Proposed fix: an additive `a11y.TextLine.XStart`.
    - A decision on the cost of ReplaceAll with a huge number of matches.
    - Nil-pattern handling in Find and ReplaceAll.
    - Re-pin radlib to the merged `fix/115-buffer`.
- **2.0:** everything on v2 has passed two bug hunts and a big review.
  - What it contains:
    - The locked breaks.
    - Fold-ins: socks, netrc, sasl, ftp, pty, terminfo, text/vt.
    - New packages: encoding/ics, sys/trash, font/color ClipBox, linux/arm64 ffi (tested under qemu only).
    - radui: CommandPalette, TabBar drag reorder, SpinBox locale.
  - Still to do: radui `release/v2.0.0-notes.md` doesn't exist yet. Josh then runs `testing/v2.0.0-pre-merge-tests.md`, followed by fixes, a release review and the tag (Josh's yes).
- **Docs:** issues #224 (radlib) and #122 (radui) are partly done by docs PRs. Josh said docs wait until later.
- **Small follow-ups:**
  - radui #76 (3 low X11 items).
  - Switch radui v2 `window/com_windows.go` to radlib `win32.CoInitializeEx`.
  - asm_test coverage for the fakecgo .s files.
  - A CI qemu arm64 job.
  - `Command.Checked` in CommandPalette.

### Testing kit (in radlib-go `testing/`)
- `v1.2.0-smoke-tests.md`: per-machine items M/W/F plus gallery G1-G5, with copy-paste commands.
- `v2.0.0-pre-merge-tests.md`: the list for 2.0.
- `runners/run-smoke.sh` (Mac and Fedora, bash 3.2 safe) and `runners/run-smoke.ps1` (Windows; run with `powershell -ExecutionPolicy Bypass -File .\run-smoke.ps1`).
  - They work FAT-style: run the automatic items, prompt for manual ones, and write `~/radtest-1.2/smoke-report-<os>-<date>.md` for Josh to send back.
  - Flags: `--auto-only`, `--manual-only`, `--only IDs`.
  - Pinned commits: radlib 8829a367 and radui 09ba441. Update the pins whenever main moves before Josh runs them.
- `reports/`: Josh's results.

## Start here

### State at Dec 14, 2026, 8:45 AM CT (lead going idle on Josh's word)

- **Heads.** radlib main 78de2ace, v2 22029d60. radui main f490ae3, v2 77ea005, which pins radlib v2 22029d6. All four have passed the gates: build, vet, short tests, 386 short, and apicompat with 0 failing.
- **Done today.**
  - Bug hunt 2 is done. Reports are in /mnt/project-files/reviews/bughunt2-*.md: 35 findings, all fixed with regression tests, reviewed, and merged to main and v2.
  - The big review is done (reviews/bigreview-*.md). The v1.2.0 and v2.0.0 notes were rewritten.
  - The unfreeze items are merged to v2: radlib #178, #213 encoding/ics, #214 sys/trash with Move(ctx, path), and #120 linux/arm64 ffi (qemu only). radui #117, #118 and #123.
  - Also merged: radlib #54 tests (main), review lows, sys/win32 CoInitializeEx export (v2), and radui #104 docs.
- **Held for v1.2.1 (do not merge before the v1.2.0 tag).**
  - radui `feat/115-editor-big-files` is approved.
  - radui `feat/115-big-files-2` needs changes:
    - an a11y design fix: long-line clipped TextLine.Start breaks AT-SPI line reading. The proposal is an additive `a11y.TextLine.XStart`.
    - a ReplaceAll cost decision.
    - the nil-pattern fix from reviewer commit 2445cca in the reviewer worktree, which auto mode blocked from being pushed.
  - radlib `fix/115-buffer` (76425366) is approved and must merge first; then re-pin radui.
  - Reviews: reviews/radui-go-feat-115-*.md, reviews/radlib-go-fix-115-buffer.md.
- **Follow-ups not done.**
  - radui v2 `window/com_windows.go` can switch to radlib `win32.CoInitializeEx`.
  - `asm_test` should cover the fakecgo .s files.
  - TestStaticWithoutDynlink should skip under PIE.
  - CI has no arm64 qemu job.
  - CommandPalette has no `Command.Checked` or live Disabled (needs API).
  - radui 2.0 release notes do not exist yet.
  - radui #76 is retitled to 3 low X11 items.
- **Next.** Josh's smoke tests (testing/v1.2.0-smoke-tests.md, needs refreshing with today's manual steps) → v1.2.0 tag plan (radlib v1.2.0, radui re-pin + v1.2.0) → pre-2.0 testing list → 2.0.

**Lead state (2026-12-14 ~1:30 AM CT; next lead starts here).**
- **State:** radlib main 4ede687, radui main 15feb36 (checked 2026-12-14 by the v1.2 readiness review): v1.2.0 content complete (includes the former v1.1.1 fixes; no v1.1.1 release or tag), waiting on Josh's smoke tests, then release gates and tags. radlib v2 d645313, radui v2 2f4126a: the 2.0 locked breaks are all done; fold-ins net/socks, net/netrc, auth/sasl, net/ftp, sys/pty, encoding/terminfo and text/vt are merged into v2. radui v2 requires radlib-go/v2 and its CI apicompat clones radlib v2. Branch setup (DECISIONS 2026-12-13 3:40 PM CT): long-lived `v2` in each repo, module path `/v2`, 2.0 branches `v2-<issue>-<slug>`; merge main into v2 after each 1.x batch (main's side of conflicts, then re-run the `/v2` import rewrite).
- **Standing rules from Josh, Dec 13-14** (full text in DECISIONS.md; the older rules below still hold except where noted):
  - **FEATURE FREEZE** in both repos: only finish v1.2.0 and 2.0, plus bug-hunting reviews and fixes. Tags only on Josh's yes.
  - **Smoke tests only for 1.x releases** (one list: project file `testing/v1.2.0-smoke-tests.md`). Before 2.0: a thorough bug hunt, every bug it finds fixed and merged into 2.0 before the tag.
  - **The `idea` label is the single place for feature ideas.** Nothing new goes on a release milestone during the freeze.
  - **2.0 API breaks are LOCKED** (project file `reviews/v2.0.0-api-break-list.md`; radlib #192 #195 #222, radui #97 #119 #120 #121). No other breaking change goes into 2.0.
  - **Fold-in PRs from other projects (RadTerm, gurl, ...):** contributors only hand code over. The team pulls each into a side branch `v2-<pr>-<slug>` off v2, reworks it to our API itself, keeps it rebased on v2 regularly until the freeze lifts, and merges into v2 only.
  - **EFFICIENCY is top priority:** run independent work in parallel; use the cheapest model that fits (Sonnet or Haiku for mechanical work, nits, docs and small reviews; Opus only for genuinely hard work); NO Fable unless a release is about to ship and it is absolutely needed (Josh, Dec 13 11:24 PM CT; this replaces the older Fable rule); don't redo work or re-read what this file covers; keep review and CI loops tight.
- **Open:** Josh's smoke tests (v1.2.0, including the former v1.1.1 items radlib #185 #50 and radui #61 #81 #109 #85); follow-up branches fix/fileop-fold-nits, v2-219-vt-followup, v2-218-ftp-nits and radui fix/repin-radlib-main may be in flight. The CI runner is root without CAP_SYS_ADMIN (tests needing mount namespaces must skip on EPERM). `-race` needs CGO_ENABLED=1.
- **Next:** after Josh's smoke results, fix what he finds; release gates; tag plan (radlib v1.2.0, then radui re-pin to it + v1.2.0; radui go.mod pins a radlib main pseudo-version until then); then the pre-2.0 bug hunt. Draft notes: `release/v1.2.0-notes.md`.
- **Lead workflow:** one branch per slice; full `go test -short ./...`, `-race` + `GOARCH=386 -short` on touched packages and apicompat before each push; `.git/info/attributes` has `DECISIONS.md merge=union` and `PLAN.md merge=union`. Reviews and reports are in project files `reviews/`.

**Released (2026-12-13, Josh's yes): radlib v1.1.0 (460f64b) and radui v1.1.0 (8d8d2b4); v1.0.1 tags: radlib 98e23be, radui 7f61578.** Josh folded v1.1.1 into v1.2.0 (2026-12-14, 1:05 AM CT): the v1.1.1 milestones (radlib 48, radui 49) are closed and their items moved to v1.2.0; there is no v1.1.1 tag. Last tags: radlib v1.1.0, radui v1.1.0 (and v1.0.1).

**Tracking work (Josh, 2026-12-10; every lead, now and later; full text in DECISIONS.md "Tracking work"):**
1. **Issues are for bugs and fixes.** File every known bug as an issue. Teams on other repos open issues here when they hit bugs in radlib or radui. Check for new issues at session start and regularly, investigate, fix, and put each one on a milestone.
2. **Milestones are for future work.** Each release or goal is a milestone, with its features and goals listed under it. Milestones are how progress is measured.
3. **Issues and milestones are how Josh directs the work.** The project lead triages, prioritizes and assigns them. Keep them current as work moves: add items when found, comment with the branch while in flight, close with the commit when merged.
4. **Labels:** bug, security, feature, needs-josh, blocked.
5. **Security:** both repos are private, so security bugs are ordinary issues with the security label. If a repo goes public, keep unshipped security issues private until the fix ships, then disclose.
6. **Docs:** this file is for halted work plus this short section. TASKS.md is retired.
7. **Lead handoff at about 350K tokens of context** (Josh, 2026-12-10). Keep this file current during a sprint, not only at handoff.

Milestones: [radlib-go](https://git.radon.win/radon/radlib-go/milestones) (v0.5.1, v1.0.0, v1.1.0 done; v1.2.0 and 2.0 open), [radui-go](https://git.radon.win/radon/radui-go/milestones) (same). Every tag needs Josh's explicit yes. The 1.0 plan is in `release/v1.0.0-plan.md` (historical; same file in both repos).

**CI notes (2026-12-12):** keep `-race` jobs to one or two per runner host and batch merges into one push. Cancel a run: `POST /api/v1/repos/radon/<repo>/actions/runs/{id}/cancel` with header `Authorization: token $RADON_GIT_TOKEN` returns 204; `{id}` is the run's `id` from `GET /actions/runs`, not its web number. Job logs: `GET /actions/runs/{id}/jobs`, then `GET /actions/jobs/{job_id}/logs`. CI jobs have a 25 min limit, `go test -race -timeout 20m`; the heaviest tests use smaller inputs under `testutil.RaceEnabled`. Docs-only changes are skipped by `paths-ignore`.
**No leftover test files (#172, Josh, standing, all repos):** tests use `t.TempDir()`/cleanup that runs on failure, write nothing outside their temp dir, and redirect HOME/XDG_* for tools they start.
**No fixed wall-clock bounds in tests** (#143).

**Long-term direction (Josh, 2026-12-11):** desktop only until 2.0. A far-off stretch goal is a Go application framework built on radlib + radui, in the spirit of Laravel. Don't build toward it now. Where it costs nothing, prefer API choices that keep that option open (DECISIONS.md, 2026-12-11).

**32-bit is required (Josh, 2026-12-11 5:43 PM CT):** this reverses the 64-bit-only rule from earlier that day. `GOARCH=386` build, vet and `go test -short` are in CI and the release gate, and must pass for 1.0. sys/ffi has a linux/386 backend since #161 (v1.2); CI installs libc6:i386.

**Doc-only changes need no CI (Josh, 2026-12-11 ~8:22 PM CT).** Code changes still go through CI.

**Delete merged branches (Josh, 2026-12-11 about 6 PM CT):** server storage is low. Delete each branch on the server right after it merges, app-team PR branches included.

**Issues and milestones are the tracker (Josh, 2026-12-11 about 6:10 PM CT, firmly):** every piece of work, by every lead and worker, has an issue or a milestone item that is kept current, so Josh can check progress there without asking. Reviews set the labels "review: ready to merge" or "review: changes requested" on PRs.

**App projects contribute by PR (Josh, 2026-12-11 5:20 PM CT; fold-in process since Dec 13-14 above):** RadTerm and other app projects (gurl, radlux, radlink, icloud-mount, RadMusic) send library pieces as PRs to radlib/radui. Never copy code from app repos; wait for the PR and review it. Work closely with the RadTerm lead through PRs and issues in each other's repos. #52 is a candidate list only.

## Halted work

None. See "Open" under the lead state above for branches that may be in flight.

## Git access (read first)

The token for git.radon.win is in the environment variable `RADON_GIT_TOKEN`. Use it through a git credential helper that reads the variable when git needs it:

```
git config --global credential.https://git.radon.win.helper '!f() { echo username=x; echo "password=$RADON_GIT_TOKEN"; }; f'
git ls-remote https://git.radon.win/radon/<repo>.git main   # check access
```

- Clone with the plain URL `https://git.radon.win/radon/<repo>.git`. Never put the token in a remote URL, a file, a commit or a message, and never print it or a remote URL.
- For Go module fetches, also set `GOPRIVATE=git.radon.win GOPROXY=direct`.
- If access fails, check that `RADON_GIT_TOKEN` is set (`[ -n "$RADON_GIT_TOKEN" ] && echo set`), clear any stored credentials for git.radon.win, and try again. If it still fails, tell the PM.

## Token rules (Josh; every team and project)

1. Fresh context: hand off at about 350K tokens of context (Josh, 2026-12-10; was 150K). At a clean point, update this file and the issues, push, and start a fresh lead from this file.
2. Short-lived workers: one worker per task. End it when done; don't keep idle workers.
3. Model fit: Sonnet or Haiku for docs and mechanical work; Opus only for genuinely hard work and review; no Fable unless a release is about to ship and it is absolutely needed (Josh, Dec 13).
4. Small output: tests show failures only. Don't dump full logs or diffs into context.
5. No polling or sleep loops; wait for notifications.

## Halt and prepare for handoff (Josh's standing rule)

Josh (2026-12-09, verbatim): "if I say to halt and prepare for handoff, that will always mean to stop ASAP when a stopping point can be reached, and write to all the .md files necessary to brief the other team. You will also use this time to clean up stale .md files. Make sure this is known by the other team as well."

When Josh says "halt and prepare for handoff":
1. Every role stops at the nearest clean point.
2. Every role pushes its work in progress to its branch.
3. The lead updates HANDOFF.md ("Start here" and "Halted work"), DECISIONS.md and TEAM.md, and brings the issues and milestones up to date.
4. The lead sweeps stale .md files (deleted branches, closed tasks, gone sessions, old versions).
5. The lead runs `git push` and checks that each .md file is on origin/main.
6. The lead tells the PM (or Josh, if it reports to Josh directly) that it is done.
