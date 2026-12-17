# v1.3.0 smoke test runners (FAT style)

1. One script per machine. It checks Go, clones or updates radlib-go and radui-go into `~/radtest-1.3.0` (`$HOME\radtest-1.3.0` on Windows) at the pinned commits (radlib 3832f2f1, radui 46b8e594; set once at the top of each script) using your normal git login, builds the demo apps, then runs the list in `../v1.3.0-smoke-tests.md`.
2. Mac (M1-M15, MG2, MG3) and Fedora KDE Plasma Wayland (F1-F18, FG1-FG5): `bash run-smoke.sh` (the Mac's bash 3.2 is fine). The Fedora list refuses to run in an X11 session.
3. Windows 11 ARM (W1-W16, WG1-WG5): `powershell -ExecutionPolicy Bypass -File .\run-smoke.ps1`.
4. If Go is missing the script stops and prints the install command (`brew install go`, `winget install GoLang.Go Git.Git`, `sudo dnf install -y golang git gcc wl-clipboard orca python3-pyatspi libsecret glibc-devel.i686`).
5. Part 1 runs every AUTOMATIC item by itself; you can walk away. Part 2 runs the EYES items (you only look) and the HANDS items (a few clicks or keys the OS does not let a script do). For each it prints the instructions in cyan (nothing else is cyan), opens what is needed, then asks `Did everything match "You should see"? [y]es / [n]o / [s]kip`. PASS is green, FAIL red; `NO_COLOR=1` turns colours off (bash).
6. Options: `--auto-only` / `-AutoOnly`, `--manual-only` / `-ManualOnly`, `--only M3,M9` / `-Only W9,W13`. Ctrl-C writes a partial report. Re-running is safe.
7. Send back `~/radtest-1.3.0/smoke-report-<mac|fedora|windows>-<date>.md` (table plus the last 40 log lines of every FAIL). Full logs are in `~/radtest-1.3.0/logs/`.
8. The bash script carries two throwaway helper programs (`uicheck` for radui-go, `syscheck` for radlib-go). It writes each into the checkout as `zz_radtest121/`, builds it into `~/radtest-1.3.0/bin`, and deletes the source at once, so the checkouts stay clean. They use only the public API.
9. Not covered, and what could be automated later: the last two sections of `../v1.3.0-smoke-tests.md`.
10. Dev-only overrides for testing the scripts: `RADTEST_SRC=<dir>` (clone from a local dir), `RADTEST_DIR`, `RADTEST_GOTOOLCHAIN`.
11. The v1.2.0 runners are in git history: `git show 99260141:testing/runners/run-smoke.sh` (and `run-smoke.ps1`).
