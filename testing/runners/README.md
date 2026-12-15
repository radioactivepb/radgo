# v1.2.0 smoke test runners (FAT style)

1. One script per machine; it checks Go, clones/updates radlib-go and radui-go into `~/radtest-1.2` (`$HOME\radtest-1.2` on Windows) at the pinned commits (8829a367, 09ba441) using your normal git login, runs every command-line item itself, then walks you through the visual items.
2. Mac (M1-M10, MG1-MG5) and Fedora (F1-F4, FG1-FG5): copy `run-smoke.sh` to the machine, then `bash run-smoke.sh` (Mac default bash 3.2 is fine).
3. Windows 11 ARM (W1-W8, WG1-WG5): copy `run-smoke.ps1`, then `powershell -ExecutionPolicy Bypass -File .\run-smoke.ps1`.
4. If Go is missing the script stops and prints the install command (`brew install go`, `winget install GoLang.Go Git.Git`, `sudo dnf install -y golang git gcc`).
5. Automatic items run unattended and say PASS/FAIL. Manual items print the instructions from the smoke list, start the example in the background (and close it afterwards), then ask `Result [p]ass / [f]ail / [s]kip` and `Notes`. For a fail, say what you saw against what was expected.
6. Options: `--auto-only` / `-AutoOnly` skips all manual prompts; `--manual-only` / `-ManualOnly` skips the automatic items and runs just the visual checks; `--only M3,M5` / `-Only W3,W5` runs just those IDs (use `MG1`, `WG1`, `FG1` for gallery rows). The manual instructions print in cyan (nothing else does); PASS is green and FAIL red. Set `NO_COLOR=1` to turn colours off (bash).
7. Ctrl-C writes a partial report. Re-running is safe (repos are updated, logs overwritten).
8. Send back: `~/radtest-1.2/smoke-report-<mac|fedora|windows>-<date>.md` (table plus the last 40 log lines of every FAIL). Full logs are in `~/radtest-1.2/logs/` if asked for.
9. Not covered by the scripts: serial hardware (#49), #50 real-desktop checks, IME/Orca/VoiceOver; see the "Left for the pre-2.0 list" section of the smoke file.
10. Dev-only overrides for testing the scripts: `RADTEST_SRC=<dir>` (clone from local dir), `RADTEST_DIR`, `RADTEST_GOTOOLCHAIN`.
