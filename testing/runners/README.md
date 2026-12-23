# Smoke test runners

RadLib and RadUI live in one repo, `radon/radgo` (one Go module `git.radon.win/radon/radgo`; RadLib in `radlib/`, RadUI in `radui/`). The live runners are `run-smoke-0.4.sh` / `.ps1`, for the kit in [../v0.4-smoke-tests.md](../v0.4-smoke-tests.md). The 0.3 kit and its runners stay for reference. The 0.4 runners test `origin/v0.4` by default (change that to `main` at the release), pick the Windows list by processor, and skip an item whose fix is still on its own branch.

- The kit file is the only list. Each `### name: Title (kind, time)` under a machine's `##` heading is an item, run by the function `do_name` (bash) or `Do-name` (PowerShell). The runners print the item's text as it is, so edit texts there. `--dry-run` / `-DryRun` prints every item and fails if one has no function.
- The 0.3 runners test `origin/main`, or `RADTEST_REF` (a branch, tag or commit), in one checkout inside the work folder. `RADTEST_SRC` clones from a local repo and `RADTEST_DIR` moves the work folder.
- They read the `qa2sys` lines `RESULT ...`, `image`, `monitor`, `activate`, `checked:`, `closed:`, `pressed`, `online:`, `on battery:`, and from `elevate` `refused:`, `canceled`, `not supported`, `uid`, `elevated:`, `asked by:`, `waiting` and `the helper has ended`. Keep those when you change the helper.
- The `.ps1` stays ASCII and works in Windows PowerShell 5.1.
- For the next release, copy the kit file and both runners under a new name.

The 0.2.1 kit and its runners stay for reference; the notes below are about them.

The runners of the older kits (the 0.2.0 kit and the RadLib/RadUI 1.x kits) are history, in [../archive/runners/](../archive/runners/README.md). They name the old repos radlib-go and radui-go and point at commits there, so they do not run against radgo.

# v0.2.1 smoke test runners (radgo 0.2.1)

1. Three machines, two scripts. `run-smoke-0.2.1.sh` (Mac on Apple silicon: M1 M2 M6 MC1 MC2 MP1 MP2 MP3 MD1, then M7 M10 MD2 MN1 MR1 MG1, then MZ; Fedora KDE Plasma Wayland x86_64: F1 F2 F4 F8 F8B FX1 FC5 FP1-FP4, then F3 F5 F6 F7 F9 F10 F10B F10C F11 FN1 FR1 FG1 FX2-FX4 F12 F13 FC1-FC4, then FZ) and `run-smoke-0.2.1.ps1` (Windows 11 arm64; still runs on x86_64). The lists, item texts and start blocks are in `../v0.2.1-smoke-tests.md`; the scripts print its "Items that need your eyes or hands" text as it is.
2. Work folder `~/Downloads/radtest-0.2.1` (`$HOME\Downloads\radtest-0.2.1`), report `smoke-report-<mac|fedora>-<date>.md` (Windows: `smoke-report-windows-<amd64|arm64>-<date>.md`). Helper copies go into `radlib/` and `radui/` of the checkout as `zz_radtest021/` for a moment.
3. Differences from the 0.2.0 runners (`../archive/runners/run-smoke-2.0.*`):
   - No pinned commits. radgo is checked out at `origin/main` after a fetch, or at `RADTEST_REF` (a branch, tag or commit). The full commit is printed at the start and written in the report header. The checkout is `<work folder>/radgo`; the scripts run `go test` and `go build` in its `radlib/` and `radui/` folders.
   - No Raspberry Pi path (no Pi detection, no FP5/FP6, no apt help). Another Linux than Fedora gets a note ("not a target of this kit") and the Fedora list; an Intel Mac and an X11 session still stop the script.
   - The Mac list is cut to what changed since the Dec 17 pass; MC1 and MC2 are no longer optional. F13 is optional now.
   - New items: MD1 (`go test -count=1 ./sys/fswatch ./app/build` in radlib, no `-short`); MD2 (Notes file panel click and drag-out; drops on the Desktop with the kit's own names are removed afterwards); MN1/FN1 (Notes conflict toast: isolated `settings.toml` with `autosave_ms = 600000`, the script appends "theirs" and "theirs 2" to the note's file at each Return and then checks the file holds "mine again" and not "theirs 2"); MR1/FR1 (right click on List and Table rows in the qa2 window; the script also checks the `status: context: list beta` and `status: context: table 2` lines); MG1/FG1 gut checks (FG1 sets 125% then 150% on the primary output with kscreen-doctor and restores the old scale, also on Ctrl-C).
   - Gut checks ask `Gut check: [y] looks good / [n] something's off / [s]kip`; the report's Kind column says GUT.
   - MZ ignores `.DS_Store` files anywhere (`git status --porcelain --ignored -uall`). A Ctrl-C records the running item as NOT RUN (interrupted) in the partial report.
4. qa2ui (`../helpers/qa2ui`) has, at the right of the qa2 window, a List (alpha, beta, gamma) and a Table (Name, Size; 3 rows), each with a ContextMenu "Row action" that sets the status line to `context: list <row>` / `context: table <n>` (n from 1). Both scripts rely on those strings. Its go.mod points at the radgo checkout above it (`replace ... => ../../..`), for vetting in place only: the scripts build it inside `radui/` of the checkout under test. Same for qa2sys.
5. Same as the 0.2.0 runners otherwise: cyan instructions, every failure line whole in bright red, PASS green, `NO_COLOR=1`, `--auto-only`, `--manual-only`, `--only`, `--start-at`, `--with-optional`, partial report on Ctrl-C, nothing left behind. Dev overrides: `RADTEST_SRC` (clone from this local radgo repo instead of the server), `RADTEST_REF`, `RADTEST_DIR`, `RADTEST_GOTOOLCHAIN` (bash and PowerShell, as environment variables).
