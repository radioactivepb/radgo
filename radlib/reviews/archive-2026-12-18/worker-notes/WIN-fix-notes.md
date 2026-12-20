# Windows W1 test fixes (radlib-go, branch fix/windows-tests)

Head 53d9264, off origin/v2 b19e9f8. Pushed, not merged. Engineer-senior, Opus 5.5.

| Item | Verdict | Change |
|---|---|---|
| 1 app/build TestArchiveModes | test-only | The program and "#!" scripts are already 0755 (the #185 promise, radlib-go #185, not radui). Only the extra file chmod'ed +x failed; Windows has no exec bit. The test expects 0644 when the chmod did not take. |
| 2 symlink privilege | test-only (+ clearer pack error) | internal/testutil/symlink.go: IsSymlinkPrivilege, SkipIfSymlinkPrivilege, SymlinkOrSkip, NeedSymlinks. Used in app/pack, app/update, archive/extract. pack.AppDir wraps the Windows privilege error with the reason. extract/update unchanged (os.LinkError is clear). |
| 3 compress/xz | test-only | xztool_test.go: xz --version read once; subtests skip when too old (ARM64 5.4, RISC-V 5.6, --block-size 5.2) or stderr says unknown option/filter. |
| 4 crypto/pkcs8 | test-only | Curve name prime256v1 first (old OpenSSL/LibreSSL reject "P-256"), skip if no curve works; unsupported cipher cases logged and skipped. |
| 5 testutil TestIsolateSession | test-only | Unescape the D-Bus address path (C%3a) before comparing. |
| 6 sys/dirs TestFindAndEnsure | test-only | Test used Linux rules on Windows paths (C:\ not absolute, colon splits XDG_CONFIG_DIRS). Uses Windows rules (ProgramData, AppData\Roaming) on Windows. |
| 7 sys/fileop TestMoveMergeRenames | test-only | Move did rename. os.Stat on Windows loads the file identity lazily from the path; after the move the old path is gone so SameFile is false. Test now uses File.Stat. Risk: fileop's ErrSourceChanged SameFile check has the same weakness on Windows (noted in DECISIONS.md). |

Runner (run-smoke-2.0.ps1): no clear cause found by reading. A script error would print and still write the report from finally; silence plus no report means the PowerShell process ended (Ctrl+C/console close event, or a crash). No radui/radlib code sends console ctrl events, frees/attaches consoles, kills parents or injects input (git grep at e4286475 / 744cd8f4). Made robust: Run-Item try/catch per item records FAIL and continues; report saved at every item/step/result with a "Run not finished, running: <cmd>" line; RunLog catches start failures and stale $LASTEXITCODE; $ErrorActionPreference=Continue and -NoProfile in the run line; summary in finally. Parse-checked with pwsh 7; Run-Item/RunLog exercised in pwsh 7 on Linux.

Verification: gofmt clean; go vet GOOS=windows amd64/arm64/386 and darwin on touched packages; go test -short -race and GOARCH=386 on touched packages pass on Linux; old-xz behaviour simulated with a fake xz. No Windows run (no Wine).

Ask Josh for: logs\W1.log tail from the silent run, whether the window/tab showed anything, and Event Viewer Application errors for powershell.exe at that time.
